# personal-finance-analytics

Микросервисная система аналитики личных трат. Этап 01 включает три Go-приложения и окружение для локальной разработки.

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

Точки входа находятся в `services/gateway/cmd`, `services/auth/cmd` и `services/ledger/cmd`. Общий HTTP-сервер с маршрутом `/ping` находится в `internal/httpserver`. На этом этапе Auth и Ledger предоставляют проверку доступности. PostgreSQL и Redis запускаются как самостоятельные компоненты окружения.

```sh
go test ./...
HTTP_ADDR=127.0.0.1:8080 go run ./services/gateway/cmd
```

При отдельном запуске адрес HTTP-сервера задаётся переменной `HTTP_ADDR`. Порты по умолчанию для Gateway, Auth и Ledger составляют 8080, 8081 и 8082 соответственно.
