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

`GET /ping` возвращает `200 OK` и тело `pong`. В Compose Gateway доступен на `127.0.0.1`. Если в `.env` задан другой `GATEWAY_PORT`, используйте его в URL проверки. Auth, Ledger, PostgreSQL и Redis доступны внутри сети Compose. Проверки доступности всех пяти контейнеров видны в `docker compose ps`.

Настройки `POSTGRES_DB`, `POSTGRES_USER` и `POSTGRES_PASSWORD` используются при первичной инициализации PostgreSQL. Значения из примера предназначены для локальной разработки. Команда `docker compose down` останавливает окружение с сохранением тома `postgres_data`.

## Приложения и тесты

Точки входа находятся в `services/gateway/cmd`, `services/auth/cmd` и `services/ledger/cmd`. Gateway при запуске проверяет состояние обоих gRPC-сервисов. Каждый вызов из Gateway ограничен тремя секундами и учитывает более ранний дедлайн вызывающего кода. После запуска `/ping` проверяет доступность самого Gateway.

Прикладные RPC возвращают `Unimplemented`. Из HTTP-маршрутов доступен `GET /ping`. PostgreSQL и Redis запускаются как самостоятельные компоненты окружения. Compose публикует только HTTP-порт Gateway. В учебном окружении сервисы используют gRPC без TLS внутри сети Compose, а контракт Ledger предполагает, что Gateway передаёт идентификатор аутентифицированного пользователя.

Для запуска без Docker выполните команды в трёх терминалах.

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

## Continuous Integration

GitHub Actions запускает CI при pull request в `main` и при push в `main`. Workflow устанавливает версию Go из `go.mod`, кеширует зависимости и результаты сборки, проверяет форматирование через `gofmt`, запускает `go vet ./...`, `go build ./...` и `go test -race -coverprofile=cover.out ./...`.

После успешных тестов `cover.out` доступен в артефакте `go-coverage` на странице запуска. CI проверяет конфигурацию Docker Compose с переменными из `.env.example` без запуска контейнеров.
