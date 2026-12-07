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
curl -i http://localhost:8080/ping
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
unset alice_token bob_token
```

Для проверки истечения в локальном Compose выполните `JWT_TTL=5s docker compose up -d --wait auth gateway`, получите токен через `token=$(login "$email")`, подождите 6 секунд и вызовите `curl -i "$base/api/auth/me" -H "Authorization: Bearer $token"`. Ожидается `401 UNAUTHENTICATED`. Команда `docker compose up -d --wait auth gateway` восстановит TTL из обычной конфигурации при отсутствии экспортированной переменной `JWT_TTL`.

## Приложения и тесты

Точки входа находятся в `services/gateway/cmd`, `services/auth/cmd` и `services/ledger/cmd`. Gateway при запуске проверяет состояние обоих gRPC-сервисов. Каждый вызов из Gateway ограничен тремя секундами и учитывает более ранний дедлайн вызывающего кода. После запуска `/ping` проверяет доступность самого Gateway.

Ledger RPC возвращают `Unimplemented`. Compose публикует только HTTP-порт Gateway. В учебном окружении сервисы используют gRPC без TLS внутри сети Compose, а контракт Ledger предполагает, что Gateway передаёт идентификатор аутентифицированного пользователя.

Для запуска Go-процессов вне Compose используйте подготовленную локальную базу. В терминалах для миграций, Auth и Ledger задайте `PGHOST`, `PGDATABASE`, `PGUSER` и при необходимости `PGPORT`, `PGPASSWORD`, `PGSSLMODE`. В терминалах Auth и Gateway экспортируйте одинаковый `JWT_SECRET`. В терминале Auth можно также задать `JWT_TTL`. Сначала выполните `go run ./migrations/cmd`, затем запустите процессы в трёх терминалах.

```sh
GRPC_ADDR=127.0.0.1:50051 go run ./services/auth/cmd
GRPC_ADDR=127.0.0.1:50052 go run ./services/ledger/cmd
HTTP_ADDR=127.0.0.1:8080 go run ./services/gateway/cmd
```

При отдельном запуске Gateway подключается к `127.0.0.1:50051` и `127.0.0.1:50052` по умолчанию. Адреса можно переопределить через `AUTH_GRPC_ADDR` и `LEDGER_GRPC_ADDR`.

## Интеграционные тесты PostgreSQL

Тесты проверяют применение, повторный запуск и откат миграций, регистрацию и вход через PostgreSQL, хранение хеша, upsert бюджета, изоляцию данных по пользователям и откат транзакции. Они создают временные схемы в PostgreSQL из Compose. Для запуска с настройками PostgreSQL из `.env.example` выполните следующие команды. Если у базы другие имя, пользователь или пароль, передайте соответствующие значения `PGDATABASE`, `PGUSER` и `PGPASSWORD`.

```sh
docker info
docker compose up -d --build --wait
docker compose logs migrate
curl -fsS http://127.0.0.1:8080/ping

docker build --target build --build-arg PACKAGE=./migrations/cmd -t finance-db-tests .
network=$(docker inspect --format '{{range $name, $net := .NetworkSettings.Networks}}{{$name}}{{end}}' "$(docker compose ps -q postgres)")
docker run --rm --network "$network" \
  -e PGHOST=postgres -e PGDATABASE=finance -e PGUSER=finance \
  -e PGPASSWORD=finance_local -e PGSSLMODE=disable -e CGO_ENABLED=0 \
  finance-db-tests go test -tags integration -count=1 -timeout=2m -v ./...
```

Чтобы проверить сохранение бюджета после перезапуска PostgreSQL, создайте тестового пользователя и бюджет. Команда `up --wait` дождётся готовности PostgreSQL после `restart`. Ожидаемый сохранённый лимит — `1000`.

```sh
db() {
  docker compose exec -T postgres sh -c 'psql -X -v ON_ERROR_STOP=1 -At -U "$POSTGRES_USER" -d "$POSTGRES_DB" "$@"' sh "$@"
}
test_user=$(db <<'SQL'
WITH new_user AS (
  INSERT INTO users (email, password_hash)
  VALUES ('stage03-' || gen_random_uuid() || '@example.com', 'test-hash')
  RETURNING id
), new_budget AS (
  INSERT INTO budgets (user_id, category, limit_minor)
  SELECT id, 'stage03', 1000 FROM new_user RETURNING user_id
)
SELECT user_id FROM new_budget;
SQL
)
docker compose restart postgres
docker compose up -d --no-deps --wait postgres
db -v test_user="$test_user" <<'SQL'
SELECT limit_minor FROM budgets WHERE user_id = :'test_user' AND category = 'stage03';
SQL
```

## Protobuf

Исходные контракты находятся в `api/proto`, сгенерированные файлы Go — в `api/gen`. Для повторной генерации нужны `make`, Go и `protoc` версии 36.1 со стандартными include-файлами. Команда устанавливает закреплённые версии плагинов во временный каталог.

```sh
make generate-proto
go test ./...
```

`go test ./services/gateway/internal/grpcclient -run TestGRPCSmoke -v` проверяет обращение к Auth и Ledger через реальные локальные TCP-соединения. При запуске Compose состояние gRPC-серверов проверяют healthchecks, а Gateway выполняет собственную проверку через свои gRPC-подключения.

## Continuous Integration

GitHub Actions запускает CI при pull request в `main` и при push в `main`. Workflow устанавливает версию Go из `go.mod`, кеширует зависимости и результаты сборки, проверяет форматирование через `gofmt`, запускает `go vet ./...`, `go build ./...` и `go test -race -coverprofile=cover.out ./...`.

После успешных тестов `cover.out` доступен в артефакте `go-coverage` на странице запуска. CI проверяет конфигурацию Docker Compose с переменными из `.env.example` без запуска контейнеров.
