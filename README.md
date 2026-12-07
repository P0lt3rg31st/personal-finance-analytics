# personal-finance-analytics

Микросервисная система аналитики личных трат. Gateway обслуживает HTTP, Auth и Ledger предоставляют внутренние gRPC-контракты.

## Локальный запуск

Для запуска нужны Docker Engine с плагином Docker Compose, `curl` и `openssl`. Для запуска приложений и тестов без Docker нужен Go 1.27.3 или новее.

При первом запуске создайте локальный `.env` с отдельным ключом для этого окружения. Если файл уже существует, сохраните настройки и задайте в нём `JWT_SECRET`, сгенерированный командой `openssl rand -hex 32`.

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
```

`GET /ping` возвращает `200 OK` и тело `pong`. В Compose Gateway доступен на `127.0.0.1`. Если в `.env` задан другой `GATEWAY_PORT`, используйте его в URL проверки. Auth, Ledger, PostgreSQL и Redis доступны внутри сети Compose. Состояние сервисов, включая завершившийся `migrate`, показывает `docker compose ps -a`.

Настройки `POSTGRES_DB`, `POSTGRES_USER` и `POSTGRES_PASSWORD` используются при первичной инициализации PostgreSQL. Значения из примера предназначены для локальной разработки. Команда `docker compose down` останавливает окружение с сохранением тома `postgres_data`.

После проверки доступности PostgreSQL сервис `migrate` применяет SQL-миграции Goose из `migrations/` и завершается. Auth и Ledger запускаются после его успешного завершения и проверяют подключение к БД при старте. Повторный запуск применяет только новые версии. Результат миграций можно посмотреть через `docker compose logs migrate`.

## Регистрация, вход и защищённый запрос

Gateway вызывает Auth по gRPC. Auth обрезает пробелы по краям email, приводит его к нижнему регистру и принимает ASCII-адреса длиной до 254 байт. Пароль обрабатывается без изменения пробелов. Допустимая длина от 8 до 72 байт UTF-8. Auth хранит только bcrypt-хеш с индивидуальной солью.

Auth и Gateway используют один `JWT_SECRET` из как минимум 32 случайных байт в hex. Auth задаёт срок действия через `JWT_TTL` от `1s` до `24h`, по умолчанию `1h`. Gateway проверяет подпись HS256, издателя `personal-finance-analytics/auth`, срок действия и UUID в `sub`. Защищённый `GET /api/auth/me` возвращает UUID из контекста, заполненного middleware по проверенному токену. После истечения срока выполните вход заново. Внешний доступ к Gateway должен идти через HTTPS. Полный контракт доступных маршрутов описан в [OpenAPI](api/openapi.yaml).

Пример для локального окружения. Нужен `jq` для извлечения токена. Адреса генерируются для каждого запуска.

```sh
base=http://127.0.0.1:8080
email="auth-demo-$(openssl rand -hex 6)@example.com"
other_email="auth-demo-$(openssl rand -hex 6)@example.com"
password='local-demo-password'

register() {
  curl -fsS "$base/api/auth/register" -H 'Content-Type: application/json' \
    --data "$(jq -n --arg email "$1" --arg password "$password" '{email:$email,password:$password}')"
}
login() {
  curl -fsS "$base/api/auth/login" -H 'Content-Type: application/json' \
    --data "$(jq -n --arg email "$1" --arg password "$password" '{email:$email,password:$password}')" |
    jq -er '.access_token'
}

alice_id=$(register "$email" | jq -er '.user_id')
bob_id=$(register "$other_email" | jq -er '.user_id')
alice_token=$(login "$email")
bob_token=$(login "$other_email")

# Два токена возвращают два разных UUID. Параметр и заголовок не меняют UUID.
curl -fsS "$base/api/auth/me?user_id=$bob_id" -H "X-User-ID: $bob_id" \
  -H "Authorization: Bearer $alice_token" | jq -e --arg id "$alice_id" '.user_id == $id'
curl -fsS "$base/api/auth/me" -H "Authorization: Bearer $bob_token" |
  jq -e --arg id "$bob_id" '.user_id == $id'
test "$alice_id" != "$bob_id"

# Ожидается 409 EMAIL_TAKEN.
curl -i "$base/api/auth/register" -H 'Content-Type: application/json' \
  --data "$(jq -n --arg email "$email" '{email:$email,password:"local-demo-password"}')"
# Ожидается 401 INVALID_CREDENTIALS.
curl -i "$base/api/auth/login" -H 'Content-Type: application/json' \
  --data "$(jq -n --arg email "$email" '{email:$email,password:"wrong-password"}')"
# Оба запроса возвращают 401 UNAUTHENTICATED.
curl -i "$base/api/auth/me"
curl -i "$base/api/auth/me" -H "Authorization: Bearer ${alice_token%.*}.AAAA"
```

## Управление бюджетами

`POST /api/budgets` принимает JSON с `category` и `limit_minor` размером до 4096 байт. Ledger обрезает пробелы по краям категории, приводит её к нижнему регистру и проверяет длину от 1 до 100 символов после нормализации. Лимит задаётся целым числом копеек от 1 до `9223372036854775807`. Для каждой категории у пользователя хранится один текущий месячный лимит в RUB. Первое сохранение возвращает `201`, повторное для той же нормализованной категории обновляет лимит и возвращает `200` с сохранённым бюджетом. `created_at` сохраняется при обновлении.

`GET /api/budgets` возвращает `200` и объект `{"budgets":[...]}` с бюджетами пользователя по категориям. При отсутствии бюджетов массив пустой. Оба маршрута требуют JWT. Gateway берёт UUID из `sub` проверенного токена. Неизвестные поля JSON, включая `user_id`, дают `400 INVALID_JSON`. Пустая категория даёт `400 INVALID_CATEGORY`, неположительный лимит — `400 INVALID_LIMIT_MINOR`, отсутствующий или неверный JWT — `401 UNAUTHENTICATED`.

Пример запросов с токеном из раздела регистрации.

```sh
curl -i "$base/api/budgets" -H "Authorization: Bearer $alice_token" \
  -H 'Content-Type: application/json' --data '{"category":" Food ","limit_minor":100000}'
curl -i "$base/api/budgets" -H "Authorization: Bearer $alice_token" \
  -H 'Content-Type: application/json' --data '{"category":"food","limit_minor":125000}'
curl -fsS "$base/api/budgets" -H "Authorization: Bearer $alice_token"
```

## Управление транзакциями

`POST /api/transactions` принимает `amount_minor`, `category`, `date` и опциональное `description`. Сумма — целое число копеек от 1 до `9223372036854775807`. Категория нормализуется по тем же правилам, что и у бюджета. Дата — календарный день в формате `YYYY-MM-DD` с годом от 0001 до 9999. Описание занимает до 1000 символов и по умолчанию пустое. Категория и описание не допускают NUL. JSON ограничен 4096 байтами. При успехе API возвращает `201` и сохранённую транзакцию с UUID и `created_at`.

`GET /api/transactions` возвращает `200` и объект `{"transactions":[...]}`. Можно указать обе границы `from` и `to`, одну или ни одной. Границы включительны, `from <= to`. Результат отсортирован по дате расхода, времени создания и UUID. При отсутствии совпадений массив пустой. Оба маршрута определяют пользователя по JWT. Неизвестные поля JSON, включая `user_id`, дают `400 INVALID_JSON`. Некорректные, повторные или неизвестные параметры списка дают `400 INVALID_PERIOD`.

При наличии бюджета Ledger учитывает текущий лимит категории за календарный месяц даты расхода. Можно потратить ровно остаток. Превышение возвращает `409 BUDGET_EXCEEDED` без сохранения расхода. Снижение лимита сохраняет уже записанные расходы. Для категории без бюджета расход разрешён. PostgreSQL использует общую блокировку пары пользователь–категория при обновлении лимита и добавлении расхода.

```sh
curl -i "$base/api/transactions" -H "Authorization: Bearer $alice_token" \
  -H 'Content-Type: application/json' \
  --data '{"amount_minor":35000,"category":"Food","date":"2024-02-29","description":"Продукты"}'
curl -fsS "$base/api/transactions?from=2024-02-01&to=2024-02-29" \
  -H "Authorization: Bearer $alice_token"
```

## Отчёт о расходах

`GET /api/reports/summary` требует Bearer JWT и два параметра `from` и `to` в формате `YYYY-MM-DD`. Обе даты включаются в период. Отсутствующие, повторные, неизвестные или некорректные параметры и `from > to` дают `400 INVALID_PERIOD`.

`total_minor` показывает общий расход в копейках. Массив `categories` отсортирован по имени категории и содержит расходы и действующие бюджеты пользователя. Применимый `limit_minor` равен текущему месячному лимиту, умноженному на число календарных месяцев периода. Каждый затронутый месяц учитывается целиком. `usage_percent` равен расходу, делённому на применимый лимит и умноженному на 100. После снижения бюджета процент может превышать 100.

У категории с бюджетом без расходов сумма и процент равны нулю. У категории без бюджета поля `limit_minor` и `usage_percent` равны `null`. Если у пользователя нет бюджетов и расходов в заданном периоде, ответ имеет вид `{"total_minor":0,"categories":[]}`. Если сумма или применимый лимит превышает диапазон `int64`, API возвращает `500 INTERNAL`.

```sh
curl -fsS "$base/api/reports/summary?from=2024-02-01&to=2024-02-29" \
  -H "Authorization: Bearer $alice_token"
```

Ответ после примеров создания бюджета и транзакции выше.

```json
{
  "total_minor": 35000,
  "categories": [
    {"category": "food", "spent_minor": 35000, "limit_minor": 125000, "usage_percent": 28}
  ]
}
```

### Redis-кеш отчётов

Ledger хранит готовый отчёт в Redis по UUID пользователя, датам `from` и `to` и версии отчётов. Переменная `REPORT_CACHE_TTL` задаёт время жизни записи в формате длительности Go, например `60s`, `2m` или `500ms`. По умолчанию используется `60s`, минимальное значение — `1ms`. `REDIS_ADDR` задаёт адрес в формате `host:port`. В Compose по умолчанию это `redis:6379`, при отдельном запуске Ledger — `127.0.0.1:6379`.

Ledger читает текущую версию отчёта из PostgreSQL. Она равна базовой версии пользователя плюс сумма счётчиков его категорий, прочитанных одним SQL-запросом. Upsert бюджета или создание расхода повышает счётчик соответствующей пары пользователь–категория в той же транзакции. Операции в разных категориях могут коммититься независимо. После каждого коммита запросы всех периодов пользователя используют новую версию. Запоздавший запрос записывает результат под версией, прочитанной в начале. Записи старых версий удаляются по TTL. При сбое Redis Ledger рассчитывает отчёт из PostgreSQL. Операции кеша ограничены 150 мс каждая, а доступность Redis не требуется для запуска Ledger и записи финансовых данных.

Для демонстрации сначала выполните примеры создания бюджета и расхода выше. На свежем тестовом пользователе сразу запросите февральский отчёт дважды и проверьте события в логах Ledger.

```sh
for attempt in 1 2; do
  curl -fsS "$base/api/reports/summary?from=2024-02-02&to=2024-02-29" \
    -H "Authorization: Bearer $alice_token"
  printf '\n'
done
docker compose logs --since 1m ledger | grep -E 'report cache (miss|hit)'
unset alice_token bob_token
```

Первый запрос к этому периоду даёт `report cache miss`, повторный до истечения TTL — `report cache hit`. Если отчёт уже запрашивали, дождитесь истечения TTL или выберите новый период. После успешной записи следующий запрос снова даёт `miss`. При отказе Redis Ledger пишет `report cache unavailable`. Эти события не содержат UUID, токенов, дат, категорий или сумм.

## Приложения

Точки входа находятся в `services/gateway/cmd`, `services/auth/cmd` и `services/ledger/cmd`. Gateway при запуске проверяет состояние обоих gRPC-сервисов. Каждый вызов из Gateway ограничен тремя секундами и учитывает более ранний дедлайн вызывающего кода. После запуска `/ping` проверяет доступность самого Gateway.

Ledger обслуживает `UpsertBudget`, `ListBudgets`, `CreateTransaction`, `ListTransactions` и `GetSummary`. Остальные RPC Ledger пока возвращают `Unimplemented`. Compose публикует только HTTP-порт Gateway. В учебном окружении сервисы используют gRPC без TLS внутри сети Compose, а контракт Ledger предполагает, что Gateway передаёт идентификатор аутентифицированного пользователя.

Для запуска Go-процессов вне Compose используйте подготовленную локальную базу. В терминалах для миграций, Auth и Ledger задайте `PGHOST`, `PGDATABASE`, `PGUSER` и при необходимости `PGPORT`, `PGPASSWORD`, `PGSSLMODE`. В терминалах Auth и Gateway экспортируйте одинаковый `JWT_SECRET`. В терминале Auth можно также задать `JWT_TTL`. Сначала выполните `go run ./migrations/cmd`, затем запустите процессы в трёх терминалах.

```sh
GRPC_ADDR=127.0.0.1:50051 go run ./services/auth/cmd
GRPC_ADDR=127.0.0.1:50052 go run ./services/ledger/cmd
HTTP_ADDR=127.0.0.1:8080 go run ./services/gateway/cmd
```

При отдельном запуске Gateway подключается к `127.0.0.1:50051` и `127.0.0.1:50052` по умолчанию. Адреса можно переопределить через `AUTH_GRPC_ADDR` и `LEDGER_GRPC_ADDR`.

## Protobuf

Исходные контракты находятся в `api/proto`, сгенерированные файлы Go — в `api/gen`. Для повторной генерации нужны `make`, Go и `protoc` версии 36.1 со стандартными include-файлами. Команда устанавливает закреплённые версии плагинов во временный каталог.

```sh
make generate-proto
go test ./...
```

`go test ./services/gateway/internal/grpcclient -run TestGRPCSmoke -v` проверяет обращение к Auth и Ledger через реальные локальные TCP-соединения. При запуске Compose состояние gRPC-серверов проверяют healthchecks, а Gateway выполняет собственную проверку через свои gRPC-подключения.

## Automated Testing

Команды для локального запуска совпадают с командами CI. Для Go-тестов с race detector нужны Go из `go.mod`, поддерживаемая платформа, C-компилятор и доступ к loopback TCP для gRPC smoke-теста.

| Команда | Что проверяет | Требования |
|---|---|---|
| `make test` | Unit, HTTP, gRPC smoke, race detector, запись `cover.out` | Go и C-компилятор |
| `make test-integration` | Все тесты с `integration` и race detector, включая Goose, репозитории, конкурентный upsert, месячные лимиты, откат, агрегацию, TTL и конкурентное заполнение кеша | Go, C-компилятор, тестовые PostgreSQL и Redis |
| `make test-e2e` | Полный Compose, HTTP-контракты Auth, Budget, Transactions и Reports, истечение JWT, конкурентные расходы, сохранность после перезапуска PostgreSQL, hit/miss, TTL, инвалидация и восстановление после остановки Redis | Python 3.11+, Docker Engine и Docker Compose с `up --wait` |

Для `make test-integration` задайте `PGHOST`, `PGPORT`, `PGDATABASE`, `PGUSER`, `PGPASSWORD` и `PGSSLMODE` для выделенной тестовой PostgreSQL, а также `REDIS_ADDR` для тестового Redis. Учётной записи PostgreSQL нужно право создавать схемы. Тесты применяют миграции во временных схемах и удаляют эти схемы при завершении. Ключи Redis используют новые UUID и истекают по TTL. CI автоматически запускает оба сервиса и передаёт адреса.

E2E создаёт случайный Compose project, закрытый временный файл конфигурации с новым JWT-секретом и отдельный том PostgreSQL. Docker назначает свободный порт на `127.0.0.1`. После проверки проект и его том удаляются. Обычные `.env`, контейнеры и тома разработчика остаются сохранены. Примеры `curl` выше показывают формат API. Для регрессионной проверки достаточно запуска автотестов.

GitHub Actions выполняет `unit`, `integration` и `e2e` при pull request в `main` и при push в `main`. `unit` также проверяет `gofmt`, `go vet` и сборку, после успешного запуска публикует артефакт `go-coverage` с `cover.out`. При ошибке E2E публикуется `e2e-diagnostics` со статусами и логами тестовых контейнеров. Значения секретов и JWT скрываются.

[Матрица приёмки](docs/testing.md) связывает тесты с десятью критериями оценивания. Тесты новых этапов добавляются вместе с бизнес-логикой и включаются в обязательный CI.
