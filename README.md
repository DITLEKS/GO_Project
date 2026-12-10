# GO_Project

Учебный проект по дисциплине «Язык Go»: бюджеты, транзакции и отчёты.

Тема 12 (продакшен-вид): два сервиса общаются по gRPC, вся конфигурация идёт через переменные окружения, стенд управляется через Makefile и поднимается одной командой.

```
curl ──HTTP──▶ gateway :8080 ──gRPC──▶ ledger :50051 ──▶ PostgreSQL (db)
                                                    └──▶ Redis (кеш отчётов)
```

- **Gateway** — HTTP-API. Бизнес-логики и доступа к БД нет: каждый эндпоинт вызывает Ledger через gRPC-клиент (`LEDGER_ADDR`).
- **Ledger** — отдельный процесс с gRPC-сервером (`LedgerService`), слоем сервиса, PostgreSQL и Redis.
- **Contract** — [proto/ledger/v1/ledger.proto](proto/ledger/v1/ledger.proto); код из него сгенерирован в оба модуля.

Подробности: [архитектура](ARCHITECTURE.md), [Gateway](gateway/README.md), [Ledger](ledger/README.md), [пакетный импорт](docs/bulk-import.md), [деплой на виртуальную машину](gateway/README_DEPLOY.md).

## Быстрый старт

Нужны Docker Compose 2.20+ и `make`. Для миграций нужен Goose **или** Go 1.24+ (Makefile сам запустит Goose через `go run`).

```bash
cp .env.example .env     # заполнить значения
make migrate-up          # поднимет db и применит миграции Goose
make compose-up          # соберёт образы, поднимет db + redis + ledger + gateway
```

Проверка:

```bash
curl http://localhost:8080/ping
curl http://localhost:8080/ready
curl http://localhost:8080/api/transactions
make logs                # логи gateway, ledger и db; в логе ledger видны gRPC-вызовы
make compose-down        # остановить (данные сохраняются в томе postgres-data)
```

`make help` показывает все цели.

## Makefile

| Цель | Что делает |
|---|---|
| `make build` | собирает `bin/ledger` и `bin/gateway` |
| `make test` | `go test ./...` в обоих модулях (интеграционные тесты Ledger требуют `TEST_DATABASE_URL`) |
| `make vet` | `go vet ./...` в обоих модулях |
| `make proto` | генерирует gRPC-код в `ledger/` и `gateway/` |
| `make proto-tools` | ставит `protoc-gen-go` и `protoc-gen-go-grpc` |
| `make migrate-up` / `make migrate-down` | применяет / откатывает миграции Goose; DSN берётся из `DATABASE_URL` в `.env` |
| `make migrate-status` | показывает применённые миграции |
| `make compose-up` / `make compose-down` | поднимает / останавливает стенд |
| `make logs` | поток логов gateway, ledger и db |
| `make run-ledger`, `make run-gateway` | запуск сервисов на хосте без Docker (нужны db, redis, миграции) |

`make migrate-up` сам запускает контейнер `db` и ждёт его готовности. `make migrate-down` откатывает одну миграцию и удаляет её таблицу.

## Переменные окружения

Все цели Makefile и `docker-compose.yml` читают `.env` (шаблон — [.env.example](.env.example)). У каждой переменной есть значение по умолчанию.

| Переменная | По умолчанию | Кто использует | Назначение |
|---|---|---|---|
| `DATABASE_URL` | `postgres://postgres:postgres@localhost:5432/cashapp?sslmode=disable` | Makefile, Go на хосте | DSN для хоста: миграции, `go run`, тесты. Приоритетнее `DB_HOST/DB_PORT/DB_USER/DB_PASS/DB_NAME` |
| `POSTGRES_USER`, `POSTGRES_PASSWORD`, `POSTGRES_DB` | `postgres`, `postgres`, `cashapp` | Compose | учётные данные контейнера db; из них Compose собирает DSN для Ledger (хост `db`) |
| `POSTGRES_PORT` | `5432` | Compose | порт db на хосте (только 127.0.0.1) |
| `REDIS_ADDR`, `REDIS_DB`, `REDIS_PASSWORD` | `localhost:6379`, `0`, пусто | Ledger на хосте | кеш отчётов; в Compose Ledger всегда ходит на `redis:6379` |
| `LEDGER_GRPC_PORT` | `50051` | Ledger | порт gRPC-сервера (слушает `0.0.0.0`); наружу в Compose не публикуется |
| `LEDGER_ADDR` | `localhost:50051` (в `.env.example`: `ledger:50051`) | Gateway | адрес Ledger для gRPC-клиента; в Compose — `ledger:50051` |
| `GATEWAY_PORT` | `8080` | Compose, Gateway | порт Gateway на хосте (в контейнере всегда 8080) |
| `GATEWAY_BIND` | `127.0.0.1` | Compose | интерфейс опубликованного порта; для публичной ВМ — `0.0.0.0` |
| `GATEWAY_REQUEST_TIMEOUT` | `2s` | Gateway | таймаут каждого `/api/*`-запроса; он же дедлайн gRPC-вызова в Ledger |
| `SHUTDOWN_TIMEOUT` | `10s` | оба сервиса | сколько ждать завершения запросов после SIGTERM |

Go `.env` сам не читает: файл загружают Makefile и Compose. Для запуска вне Make выполните `set -a; . ./.env; set +a`.

## gRPC-контракт и генерация кода

Файл `proto/ledger/v1/ledger.proto` описывает `LedgerService`:

```
AddTransaction(CreateTransactionRequest) returns (Transaction)
ListTransactions(Empty) returns (ListTransactionsResponse)
SetBudget(CreateBudgetRequest) returns (Budget)
ListBudgets(Empty) returns (ListBudgetsResponse)
GetReportSummary(ReportSummaryRequest) returns (ReportSummaryResponse)
ImportTransactions(ImportTransactionsRequest) returns (ImportTransactionsResponse)
```

Последний метод добавлен сверх задания: `POST /api/transactions/bulk` тоже должен идти через gRPC. В `ReportSummaryResponse` поле `totals` (`map<string,double>`) — итоги по категориям, остальные поля (`from`, `to`, `income`, `expenses`, `balance`) сохраняют прежний JSON-контракт отчёта.

Генерация (нужны `protoc` и плагины, `make proto-tools`):

```bash
make proto-tools   # protoc-gen-go v1.36.6, protoc-gen-go-grpc v1.5.1
make proto
```

`make proto` выполняет две команды, по одной на каждый сервис, чтобы модули не зависели друг от друга:

```bash
protoc -I ./proto --go_out=./ledger  --go_opt=paths=source_relative \
  --go-grpc_out=./ledger  --go-grpc_opt=paths=source_relative proto/ledger/v1/ledger.proto
protoc -I ./proto --go_out=./gateway --go_opt=paths=source_relative \
  --go-grpc_out=./gateway --go-grpc_opt=paths=source_relative proto/ledger/v1/ledger.proto
```

Результат: `ledger/ledger/v1/*.pb.go` и `gateway/ledger/v1/*.pb.go`. Версии плагинов зафиксированы: `@latest` у `protoc-gen-go-grpc` требует Go 1.25+, а Docker-образы используют Go 1.24.

## Коды ошибок

| Ошибка домена | gRPC (Ledger) | HTTP (Gateway) |
|---|---|---|
| невалидные данные | `InvalidArgument` | 400 с текстом ошибки |
| превышен бюджет | `FailedPrecondition` | 409 `budget exceeded` (`Aborted` тоже даёт 409) |
| таймаут / отмена | `DeadlineExceeded` / `Canceled` | 504 `request timeout` |
| остальное (в том числе Ledger недоступен) | `Internal` | 500 `internal server error` |

## Корректное завершение и /ready

- `GET /ping` — процесс Gateway жив.
- `GET /ready` — 200, если Ledger отвечает на gRPC health-check со статусом SERVING (Ledger в свою очередь проверяет PostgreSQL каждые 2 секунды); иначе 503. После SIGTERM Gateway сразу отвечает 503.
- На SIGTERM/SIGINT Gateway перестаёт принимать запросы и дожидается текущих (`http.Server.Shutdown`), Ledger делает `GracefulStop` gRPC-сервера, затем закрывает БД и Redis. По истечении `SHUTDOWN_TIMEOUT` соединения закрываются принудительно. Compose даёт контейнерам 20 секунд (`stop_grace_period`).
- Compose-healthcheck Gateway использует `/ready`, healthcheck Ledger — команду `ledger healthcheck` (gRPC health на localhost).

## Пошаговый запуск, как в задании

```bash
docker compose up -d db                  # 1. БД
make migrate-up                          # 2. миграции Goose
docker compose up -d ledger              # 3. лог: "Ledger gRPC server listening on 0.0.0.0:50051"
docker compose logs ledger
docker compose up -d gateway             # 4. лог: "Gateway: connected to Ledger at LEDGER_ADDR=ledger:50051"
docker compose logs gateway
```

Если Ledger запустить до миграций, он завершится с ошибкой схемы; `restart: on-failure` перезапускает его, пока вы не выполните `make migrate-up`.

### Проверка эндпоинтов

```bash
curl -i -X POST http://localhost:8080/api/budgets -H 'Content-Type: application/json' -d '{"category":"еда","limit":5000}'
curl -i http://localhost:8080/api/budgets
curl -i -X POST http://localhost:8080/api/transactions -H 'Content-Type: application/json' -d '{"amount":-3000,"category":"еда","date":"2026-12-01"}'
curl -i http://localhost:8080/api/transactions
curl -i -X POST http://localhost:8080/api/transactions/bulk -H 'Content-Type: application/json' -d '[{"amount":-100,"category":"еда","date":"2026-12-02"}]'
curl -i 'http://localhost:8080/api/reports/summary?from=2026-12-01&to=2026-12-31'
```

Проверка кодов ошибок:

```bash
# 409: сумма больше остатка бюджета
curl -i -X POST http://localhost:8080/api/transactions -H 'Content-Type: application/json' -d '{"amount":-9000,"category":"еда","date":"2026-12-03"}'
# 400: нулевая сумма
curl -i -X POST http://localhost:8080/api/transactions -H 'Content-Type: application/json' -d '{"amount":0,"category":"еда"}'
# 504: запустите Gateway с GATEWAY_REQUEST_TIMEOUT=1ms
# 500: остановите Ledger (docker compose stop ledger) и вызовите любой /api/*
```

В логе Ledger (`make logs`) каждый вызов виден строкой вида `grpc /ledger.v1.LedgerService/AddTransaction code=FailedPrecondition`, то есть логика действительно выполняется за gRPC.

Автоматическая проверка всех эндпоинтов: `python3 scripts/docker-smoke.py`. Она создаёт запись в БД; не запускайте её на рабочей базе.

## Тесты и CI

```bash
make test        # unit-тесты без БД
make vet
```

Интеграционные тесты Ledger работают с отдельной БД: `Reset` удаляет все строки.

```bash
docker compose exec -T db createdb -U postgres cashapp_test
export TEST_DATABASE_URL='postgres://postgres:postgres@localhost:5432/cashapp_test?sslmode=disable' REDIS_DB=15
goose -dir ledger/migrations postgres "$TEST_DATABASE_URL" up
make test
```

Тесты Gateway не требуют БД: они работают через фейковый gRPC-клиент и проверяют маппинг кодов. Тесты gRPC-сервера Ledger поднимают настоящий сервер через `bufconn` на заглушке сервиса. GitHub Actions: `test.yml` (vet, build, тесты с `-race`) и `docker.yml` (сборка образов, миграции, smoke-проверка через Compose).
