# Personal Finance Analytics

Микросервисное приложение для учёта личных расходов в рублях. Оно хранит расходы и месячные бюджеты по категориям, блокирует превышение лимита и формирует отчёты за выбранный период. Пользователь работает через Google Таблицы или HTTP API, а данные можно переносить в CSV.

## Архитектура

```text
Google Sheets / curl → HTTPS → Gateway (HTTP и проверка JWT)
                                 ├─ gRPC → Auth ──── PostgreSQL
                                 └─ gRPC → Ledger ── PostgreSQL + Redis
```

| Компонент | Назначение |
|---|---|
| Gateway | Go `net/http`, проверка Bearer JWT, перевод JSON и CSV в gRPC, единый формат ошибок. Таймаут исходящего RPC — 3 секунды. |
| Auth | Регистрация и вход, bcrypt-хеши паролей, выдача JWT HS256. |
| Ledger | Бюджеты, расходы, отчёты и CSV. Сценарии в `usecase` используют типы `domain` и порты, которые реализуют адаптеры PostgreSQL и Redis. Проверка лимита и запись расхода атомарны. |
| PostgreSQL | Постоянные данные. Подключение через pgx, версионирование схемы через Goose. |
| Redis | Кеш отчётов с TTL. Ключ включает пользователя, период и версию данных. При отказе Redis отчёт рассчитывается из PostgreSQL. |
| Apps Script | Меню и устанавливаемый триггер, запросы через `UrlFetchApp`, вывод отчёта в Google Таблицу. |

Все Go-сервисы находятся в одном модуле и собираются в отдельные бинарники. В учебной конфигурации внутренний gRPC использует доверенную сеть Compose без TLS. Ledger получает идентификатор из проверенного Gateway токена. Для внешнего доступа публикуйте только Gateway через HTTPS.

## Структура репозитория

| Путь | Содержимое |
|---|---|
| `services/{gateway,auth,ledger}/` | Точки входа в `cmd/`, реализация и тесты в `internal/` |
| `internal/` | Общие настройки и инфраструктура HTTP, gRPC, JWT, PostgreSQL и лимитов CSV |
| `api/proto/`, `api/gen/`, `api/openapi.yaml` | Контракты Protobuf, сгенерированные Go-пакеты и спецификация HTTP API |
| `migrations/` | SQL-миграции Goose и отдельный мигратор |
| `google-sheets/`, `examples/` | Apps Script со встроенным шаблоном листов и тестами, примеры CSV |
| `scripts/e2e.py`, `.github/workflows/ci.yml`, `docs/` | E2E, GitHub Actions, документация по проверкам и сдаче |

## Быстрый запуск

Нужны Docker Engine с плагином Compose (`up --wait`), `openssl` и `curl`. Примеры API также используют `jq`. Для самостоятельной сборки и тестов нужен Go 1.27.3 из `go.mod`.

```sh
if [ ! -f .env ]; then
  (
    umask 077
    sed '/^JWT_SECRET=/d' .env.example > .env
    printf 'JWT_SECRET=%s\n' "$(openssl rand -hex 32)" >> .env
  )
fi
docker compose config --quiet
docker compose up -d --build --wait
curl -fsS http://127.0.0.1:8080/ping
```

При существующем `.env` проверьте, что в нём задан `JWT_SECRET`. При изменённом `GATEWAY_PORT` подставьте свой порт в URL. Ожидаемый ответ — `pong`. Сервис `migrate` применяет миграции перед запуском Auth и Ledger. Состояние смотрите через `docker compose ps -a`, журнал миграций — через `docker compose logs migrate`. Для остановки с сохранением тома PostgreSQL выполните `docker compose down`. Повторный запуск применит новые миграции при их наличии.

### Конфигурация окружения

| Переменная | По умолчанию в Compose | Назначение |
|---|---|---|
| `GATEWAY_PORT` | `8080` | Порт Gateway на `127.0.0.1` |
| `POSTGRES_DB`, `POSTGRES_USER`, `POSTGRES_PASSWORD` | `finance`, `finance`, `finance_local` | Первичная инициализация тома и подключение сервисов. Для публичной демонстрации задайте отдельный пароль до первого старта. |
| `JWT_SECRET` | Обязательное значение | Общий ключ Auth и Gateway, не менее 32 случайных байт в hex. Создаётся через `openssl rand -hex 32`. |
| `JWT_TTL` | `1h` | Срок действия access token, от `1s` до `24h` |
| `REDIS_ADDR` | `redis:6379` | Адрес Redis для Ledger в формате `host:port` |
| `REPORT_CACHE_TTL` | `60s` | TTL отчёта в формате длительности Go, от `1ms` |

При запуске Go-процессов вне Compose задайте `PGHOST`, `PGDATABASE`, `PGUSER` и при необходимости `PGPORT`, `PGPASSWORD`, `PGSSLMODE` для мигратора, Auth и Ledger. Gateway использует `AUTH_GRPC_ADDR` и `LEDGER_GRPC_ADDR` с локальными значениями `127.0.0.1:50051` и `127.0.0.1:50052`. `GRPC_ADDR` задаёт адрес прослушивания Auth и Ledger, `HTTP_ADDR` — Gateway. При отдельном запуске Ledger по умолчанию обращается к `127.0.0.1:6379`.

```sh
go run ./migrations/cmd
# Следующие три команды запустите в отдельных терминалах с нужным окружением.
GRPC_ADDR=127.0.0.1:50051 go run ./services/auth/cmd
GRPC_ADDR=127.0.0.1:50052 go run ./services/ledger/cmd
HTTP_ADDR=127.0.0.1:8080 go run ./services/gateway/cmd
```

## API

Откройте [api/openapi.yaml](api/openapi.yaml) в Swagger Editor или другом просмотрщике OpenAPI 3.0. Спецификация описывает схемы, успешные ответы, ошибки, Bearer JWT и multipart. `/ping`, регистрация и вход общедоступны. Остальные маршруты требуют заголовок `Authorization: Bearer <token>`. Auth нормализует email и принимает пароли от 8 до 72 байт UTF-8. Gateway проверяет подпись, алгоритм HS256, издателя, срок действия и UUID в `sub`. После истечения JWT выполните вход заново.

| Метод и путь | Назначение | Успех |
|---|---|---|
| `GET /ping`, `HEAD /ping` | Доступность Gateway | `200` |
| `POST /api/auth/register`, `POST /api/auth/login` | Создание аккаунта, выдача JWT | `201`, `200` |
| `GET /api/auth/me` | UUID текущего пользователя | `200` |
| `POST /api/budgets`, `GET /api/budgets` | Создание или обновление бюджета, список бюджетов | `201` / `200`, `200` |
| `POST /api/transactions`, `GET /api/transactions` | Запись расхода и список с необязательными границами `from`, `to` | `201`, `200` |
| `GET /api/reports/summary?from=…&to=…` | Сводный отчёт за обязательный период | `200` |
| `GET /api/transactions/export.csv`, `POST /api/transactions/import.csv` | Скачать CSV, загрузить CSV и получить итог по записям | `200` |

`amount_minor` и `limit_minor` — положительные целые копейки в диапазоне `int64`. Категории нормализуются в нижний регистр с обрезкой пробелов. Периоды принимают даты `YYYY-MM-DD`, обе границы включительны. Текущий бюджет применяется к календарному месяцу расхода, равенство лимиту допустимо. `409 BUDGET_EXCEEDED` означает, что расход не сохранён. Формат ошибки — `{"error":{"code":"BUDGET_EXCEEDED","message":"Budget limit exceeded"}}`.

Отчёт включает категории с расходами или бюджетом. Применимый лимит равен месячному бюджету, умноженному на число затронутых месяцев, включая неполные. Показатель `usage_percent` равен расходу, делённому на применимый лимит и умноженному на 100. При отсутствии бюджета лимит и процент равны `null`. После снижения бюджета процент может превышать 100. Переполнение суммы или применимого лимита даёт `500 INTERNAL`.

Запись бюджета или расхода увеличивает версию отчётов пользователя в той же транзакции PostgreSQL. Следующий запрос использует новый ключ Redis, а старые записи истекают по TTL. События `report cache miss`, `report cache hit` и `report cache unavailable` доступны в логах Ledger.

### Примеры запросов

Выполните блок в одной оболочке, используя тестовый аккаунт. После двух расходов декабрьский отчёт покажет 500 ₽ и использование 50%.

```sh
base=http://127.0.0.1:8080
email="demo-$(openssl rand -hex 6)@example.test"
credentials=$(jq -nc --arg email "$email" --arg password "$(openssl rand -hex 16)" \
  '{email:$email,password:$password}')
curl -fsS "$base/api/auth/register" --json "$credentials"
token=$(curl -fsS "$base/api/auth/login" --json "$credentials" | jq -er .access_token)
unset credentials
curl -fsS "$base/api/auth/me" -H "Authorization: Bearer $token"
curl -fsS "$base/api/budgets" -H "Authorization: Bearer $token" \
  --json '{"category":"еда","limit_minor":100000}'
curl -fsS "$base/api/budgets" -H "Authorization: Bearer $token"
curl -fsS "$base/api/transactions" -H "Authorization: Bearer $token" \
  --json '{"amount_minor":30000,"category":"еда","date":"2026-12-02","description":"Продукты"}'
curl -fsS "$base/api/transactions" -H "Authorization: Bearer $token" \
  --json '{"amount_minor":20000,"category":"еда","date":"2026-12-03"}'
curl -fsS "$base/api/transactions?from=2026-12-01&to=2026-12-31" -H "Authorization: Bearer $token"
curl -fsS "$base/api/reports/summary?from=2026-12-01&to=2026-12-31" -H "Authorization: Bearer $token"
```

### CSV

```sh
curl -fsS "$base/api/transactions/import.csv" -H "Authorization: Bearer $token" \
  -F 'file=@examples/transactions-with-errors.csv;type=text/csv'
curl -fsS "$base/api/transactions/export.csv?from=2024-02-01&to=2024-02-29" \
  -H "Authorization: Bearer $token" -o transactions.csv
unset token
```

Формат — UTF-8, разделитель-запятая, заголовок `amount_minor,category,description,date`. Поля с запятыми, кавычками или переносами заключаются в двойные кавычки, кавычки внутри поля удваиваются. Импорт принимает до 1 MiB и 1000 записей данных в одном multipart-поле `file`. Превышение лимитов даёт `413` или `429`, некорректная структура файла даёт `400` без вставок. Четыре worker-горутины проверяют записи, а Ledger применяет их в порядке файла с обычной проверкой бюджета. Ответ содержит `total`, `imported`, `rejected` и `errors` с номером записи, кодом и сообщением. Заголовок — запись 1. Уже подтверждённые вставки сохраняются при отмене или сбое. Повторный импорт может создать дубликаты.

Экспорт формирует вложение `transactions.csv`. Для защиты при открытии в таблицах он добавляет апостроф перед текстом, похожим на формулу, и перед буквальным начальным апострофом в категории или описании. Импорт снимает этот префикс, восстанавливая исходный текст из неизменённого CSV. Для буквального апострофа перед формулой или другим апострофом в стороннем файле добавьте ещё один апостроф. [Корректный CSV](examples/transactions-valid.csv), [CSV с ошибками](examples/transactions-with-errors.csv).

## Google Sheets

1. Опубликуйте только Gateway через HTTPS, используя обратный прокси с действительным сертификатом или временный доверенный HTTPS-туннель на `http://127.0.0.1:8080`. Сохраните путь и заголовок `Authorization` при проксировании. Проверьте `curl -fsS https://ваш-домен/ping`. Compose обеспечивает локальный запуск, Apps Script обращается к публичному адресу.
2. Создайте личную Google Таблицу и оставьте право редактирования только владельцу. Для преподавателя используйте роль «Читатель». При желании переименуйте первый пустой лист в `Transactions`. Задайте часовой пояс файла.
3. Откройте **Расширения → Apps Script**, вставьте [Code.gs](google-sheets/Code.gs) в проект с V8 и сохраните. Обновите таблицу и выполните **Личные расходы → Подготовить листы**. Эта команда создаёт шаблон с тремя листами, заголовками и флажками. Подтвердите запрашиваемые Google разрешения.
4. Выберите **Настроить HTTPS API** и укажите базовый URL без пути. Для тестового аккаунта выполните **Зарегистрироваться** и **Войти**. URL и JWT хранятся в `UserProperties`, пароль используется только для запроса. Для отправки по флажку выполните **Включить отправку по отметке** после входа. Триггер выполняется от имени создателя. [Документация Google о триггерах](https://developers.google.com/apps-script/guides/triggers/installable).

| Лист | Что заполнить |
|---|---|
| `Budgets` | A — категория, B — лимит в рублях, C — флажок |
| `Transactions` | A — дата, B — категория, C — сумма в рублях, D — описание, E — флажок |
| `Report` | B1 и B2 — начало и конец периода. Команда **Обновить отчёт** заполняет B3, B4 и строки с A7. |

Даты вводите как значения таблицы или `YYYY-MM-DD`. Суммы принимают точку или запятую и до двух десятичных знаков. Для сумм свыше 15 значащих цифр используйте текстовый формат до ввода. Для ручной отправки и массовой отметки выберите **Отправить бюджеты** или **Отправить расходы**. Если Google не передаёт подтверждённого автора правки, пользуйтесь меню. При `401` войдите заново и отправьте оставшиеся отмеченные строки. При статусе «Результат неизвестен» или зависшем «Отправляется» сначала проверьте через API, сохранилась ли запись. Повторно отмечайте строку только после проверки и очистки статуса. Сохранённый ID и статус «Отправлено» защищают успешный расход от повтора.

## Protobuf

Для генерации нужны `make`, Go и `protoc` 36.1 со стандартными include-файлами. `make generate-proto` устанавливает закреплённые версии плагинов во временный каталог. В CI повторная генерация проверяет diff в `api/gen`.

## Automated Testing

| Команда | Проверки и требования |
|---|---|
| `make test` | Go unit и HTTP, gRPC smoke через loopback TCP, race detector и `cover.out`. Нужны Go и C-компилятор. |
| `go vet ./...`, `go build ./...`, `go tool cover -func=cover.out` | Статическая проверка, сборка и сводка профиля |
| `node google-sheets/Code.test.cjs` | Google Apps Script с имитацией сервисов. Нужен Node.js 24+, npm-зависимостей нет. |
| `make test-integration` | Реальные PostgreSQL и Redis, тег `integration` и race detector. |
| `make test-e2e` | Полный изолированный Compose, HTTP и реальные gRPC-сервисы, сохранность после перезапуска, JWT, кеш, CSV и демонстрационные данные. Нужны Python 3.11+ и Docker Compose. |

Для интеграционных тестов экспортируйте `PGHOST`, `PGPORT`, `PGDATABASE`, `PGUSER`, `PGPASSWORD`, `PGSSLMODE` и `REDIS_ADDR` для выделенных тестовых сервисов. Тестовая роль PostgreSQL должна иметь право создавать схемы. E2E создаёт отдельный Compose project, временную конфигурацию, свободный loopback-порт и собственный том, который удаляет после прогона.

В GitHub Actions задания `unit`, `integration`, `e2e` запускаются для pull request в `main` и push в `main`. `unit` проверяет форматирование, Go и контрольные суммы модулей, Protobuf, OpenAPI и Apps Script, затем публикует `go-coverage`. При сбое E2E сохраняется диагностический артефакт `e2e-diagnostics` с замаскированными секретами. Репозиторный профиль покрытия и границы локального прогона описаны в итоговом аудите. [Матрица тестов](docs/testing.md), [итоговый аудит](docs/acceptance.md).

## Демонстрация

Запустите `make demo` для короткой демонстрации API на отдельном стенде. Команда проверит бюджет 1000 ₽, расходы 300 и 200 ₽, отчёт 500 ₽ / 50%, попадание в кеш, отказ расхода 600 ₽, CSV и сохранность данных. Для защиты также выполните сценарий в настоящей Google Таблице. [Сценарий демонстрации](docs/demo.md).
