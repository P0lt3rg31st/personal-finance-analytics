# personal-finance-analytics

Микросервисная система аналитики личных трат. Gateway обслуживает HTTP, Auth и Ledger предоставляют внутренние gRPC-контракты.

## Локальный запуск

Для запуска нужны Docker Engine с плагином Docker Compose и `curl`. Для запуска приложений и тестов без Docker нужен Go 1.27.3 или новее.

```sh
cp .env.example .env
docker compose config
docker compose up -d --build --wait
curl -i http://localhost:8080/ping
```

`GET /ping` возвращает `200 OK` и тело `pong`. В Compose Gateway доступен на `127.0.0.1`. Если в `.env` задан другой `GATEWAY_PORT`, используйте его в URL проверки. Auth, Ledger, PostgreSQL и Redis доступны внутри сети Compose. Состояние сервисов, включая завершившийся `migrate`, показывает `docker compose ps -a`.

Настройки `POSTGRES_DB`, `POSTGRES_USER` и `POSTGRES_PASSWORD` используются при первичной инициализации PostgreSQL. Значения из примера предназначены для локальной разработки. Команда `docker compose down` останавливает окружение с сохранением тома `postgres_data`.

После проверки доступности PostgreSQL сервис `migrate` применяет SQL-миграции Goose из `migrations/` и завершается. Auth и Ledger запускаются после его успешного завершения и проверяют подключение к БД при старте. Повторный запуск применяет только новые версии. Результат миграций можно посмотреть через `docker compose logs migrate`.

## Приложения и тесты

Точки входа находятся в `services/gateway/cmd`, `services/auth/cmd` и `services/ledger/cmd`. Gateway при запуске проверяет состояние обоих gRPC-сервисов. Каждый вызов из Gateway ограничен тремя секундами и учитывает более ранний дедлайн вызывающего кода. После запуска `/ping` проверяет доступность самого Gateway.

Прикладные RPC возвращают `Unimplemented`. Из HTTP-маршрутов доступен `GET /ping`. PostgreSQL и Redis запускаются как самостоятельные компоненты окружения. Compose публикует только HTTP-порт Gateway. В учебном окружении сервисы используют gRPC без TLS внутри сети Compose, а контракт Ledger предполагает, что Gateway передаёт идентификатор аутентифицированного пользователя.

Для запуска Go-процессов вне Compose используйте подготовленную локальную базу. В терминалах для миграций, Auth и Ledger задайте `PGHOST`, `PGDATABASE`, `PGUSER` и при необходимости `PGPORT`, `PGPASSWORD`, `PGSSLMODE`. Сначала выполните `go run ./migrations/cmd`, затем запустите процессы в трёх терминалах.

```sh
GRPC_ADDR=127.0.0.1:50051 go run ./services/auth/cmd
GRPC_ADDR=127.0.0.1:50052 go run ./services/ledger/cmd
HTTP_ADDR=127.0.0.1:8080 go run ./services/gateway/cmd
```

При отдельном запуске Gateway подключается к `127.0.0.1:50051` и `127.0.0.1:50052` по умолчанию. Адреса можно переопределить через `AUTH_GRPC_ADDR` и `LEDGER_GRPC_ADDR`.

## Интеграционные тесты PostgreSQL

Тесты проверяют применение, повторный запуск и откат миграций, запись пользователя, upsert бюджета, изоляцию данных по пользователям и откат транзакции. Они создают временные схемы в PostgreSQL из Compose. Для запуска с настройками из `.env.example` выполните следующие команды. Если у базы другие имя, пользователь или пароль, передайте соответствующие значения `PGDATABASE`, `PGUSER` и `PGPASSWORD`.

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
