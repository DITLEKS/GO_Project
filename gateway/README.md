# Gateway

HTTP-вход в систему. Gateway — отдельный Go-модуль, к базе он не подключается. Он проверяет JWT, собирает gRPC-запросы из DTO и вызывает Ledger (`gateway/ledger/v1`) и Auth (`gateway/auth/v1`) через сгенерированные клиенты. Модули `ledger` и `auth` он не импортирует.

Запуск стенда, переменные окружения, Makefile и проверки — в [корневом README](../README.md). Развёртывание на виртуальной машине — в [README_DEPLOY.md](README_DEPLOY.md).

## Конфигурация

| Переменная | По умолчанию | Назначение |
|---|---|---|
| `LEDGER_ADDR` | `localhost:50051` | адрес gRPC-сервера Ledger (в Compose `ledger:50051`) |
| `AUTH_ADDR` | `localhost:50052` | адрес gRPC-сервера Auth (в Compose `auth:50052`) |
| `JWT_SECRET` | нет | ключ проверки JWT, минимум 32 символа. Без него Gateway не запустится |
| `GATEWAY_PORT` | `8080` | порт HTTP |
| `GATEWAY_IMPORT_TIMEOUT` | `30s` | таймаут `POST /api/transactions/import` |
| `GATEWAY_REQUEST_TIMEOUT` | `2s` | таймаут `/api/*`; контекст middleware передаётся в gRPC-вызов как дедлайн |
| `SHUTDOWN_TIMEOUT` | `10s` | время на завершение запросов после SIGTERM |

Клиент создаётся при старте и подключается лениво: Gateway может стартовать раньше Ledger. В логе видно либо `connected to Ledger at LEDGER_ADDR=...`, либо предупреждение, что Ledger пока недоступен.

## HTTP

Без токена открыты `/ping`, `/ready`, `/docs`, `/openapi.yaml`, `/api/auth/register` и `/api/auth/login`. Остальным путям нужен заголовок `Authorization: Bearer <JWT>`, иначе Gateway вернёт 401 `{"error":"..."}` с заголовком `WWW-Authenticate`.

| Метод | Путь | gRPC-метод |
|---|---|---|
| GET | /ping | — (процесс жив) |
| GET | /ready | gRPC health-check Ledger и Auth |
| GET | /docs, /openapi.yaml | — (Swagger UI и спецификация лежат внутри бинарника) |
| POST | /api/auth/register, /api/auth/login | Auth: Register, Login |
| POST, GET | /api/budgets | SetBudget, ListBudgets |
| POST, GET | /api/transactions | AddTransaction, ListTransactions |
| POST | /api/transactions/bulk?workers=4 | ImportTransactions |
| GET | /api/transactions/export.csv?from&to | ExportTransactionsCSV |
| POST | /api/transactions/import?workers=4 | ImportTransactionsCSV (тело `text/csv` или multipart-поле `file`, до 1 МиБ) |
| GET | /api/reports/summary?from&to | GetReportSummary |

gRPC-коды переводятся в HTTP так: `InvalidArgument` в 400, `FailedPrecondition` и `Aborted` в 409 (`budget exceeded`), `Unauthenticated` в 401, `AlreadyExists` в 409, `DeadlineExceeded` и `Canceled` в 504, всё остальное в 500. Ошибка всегда выглядит как `{"error":"..."}`. В отчёте Ledger отдаёт `totals` картой, а Gateway сортирует категории по имени и добавляет `expenses`, `budget_limit` и `budget_used_percent`. Bulk и импорт CSV не атомарны: если часть строк отклонена, ответ всё равно 200 ([пакетный импорт](../docs/bulk-import.md)).

`/ready` отвечает 200 `{"status":"ready"}`, если Ledger и Auth здоровы, иначе 503. После SIGTERM он сразу отвечает 503.

## JWT

Код в `internal/api/auth.go`. `Verifier` принимает только HS256, проверяет издателя `cashapp-auth`, срок (поле `exp` обязательно, допуск 5 секунд) и `sub`. `Authenticate` кладёт id пользователя в контекст запроса. `UserMetadataInterceptor` добавляет его в каждый вызов Ledger (`x-user-id`). Токены выдаёт Auth ([auth/README.md](../auth/README.md)).

## Сборка и тесты

```bash
docker build -t cashapp-gateway:local ./gateway   # из корня репозитория, контекст — только ./gateway
cd gateway && go vet ./... && go test -count=1 -race ./...
```

Тесты не требуют БД и сети: `internal/api/fake_ledger_test.go` — фейковый `LedgerServiceClient` с теми же статус-кодами, что у настоящего сервера.
