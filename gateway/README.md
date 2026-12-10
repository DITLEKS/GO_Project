# Gateway: HTTP поверх Ledger по gRPC

Gateway — отдельный Go-модуль без доступа к базе данных. Все HTTP-эндпоинты формируют gRPC-запросы из своих DTO и вызывают Ledger через сгенерированный клиент `gateway/ledger/v1` (`LedgerServiceClient`). Модуль `ledger` не импортируется.

Запуск стенда, переменные окружения, Makefile и проверки — в [корневом README](../README.md). Развёртывание на виртуальной машине — в [README_DEPLOY.md](README_DEPLOY.md).

## Конфигурация

| Переменная | По умолчанию | Назначение |
|---|---|---|
| `LEDGER_ADDR` | `localhost:50051` | адрес gRPC-сервера Ledger (в Compose `ledger:50051`) |
| `GATEWAY_PORT` | `8080` | порт HTTP |
| `GATEWAY_REQUEST_TIMEOUT` | `2s` | таймаут `/api/*`; контекст middleware передаётся в gRPC-вызов как дедлайн |
| `SHUTDOWN_TIMEOUT` | `10s` | время на завершение запросов после SIGTERM |

Клиент создаётся при старте и подключается лениво: Gateway может стартовать раньше Ledger. В логе видно либо `connected to Ledger at LEDGER_ADDR=...`, либо предупреждение, что Ledger пока недоступен.

## HTTP

| Метод | Путь | gRPC-метод |
|---|---|---|
| GET | /ping | — (процесс жив) |
| GET | /ready | gRPC health-check Ledger |
| POST, GET | /api/budgets | SetBudget, ListBudgets |
| POST, GET | /api/transactions | AddTransaction, ListTransactions |
| POST | /api/transactions/bulk?workers=4 | ImportTransactions |
| GET | /api/reports/summary?from=2026-12-01&to=2026-12-31 | GetReportSummary |

HTTP-контракт не менялся. Коды: `InvalidArgument` → 400, `FailedPrecondition`/`Aborted` → 409 (`budget exceeded`), `DeadlineExceeded`/`Canceled` → 504, остальное → 500. Отчёт: `totals` приходит как map, Gateway сортирует категории по имени. Bulk не атомарен и может вернуть 200 с частично отклонёнными элементами ([пакетный импорт](../docs/bulk-import.md)).

`/ready` отвечает 200 `{"status":"ready"}`, если Ledger здоров, иначе 503; после SIGTERM сразу 503.

## Сборка и тесты

```bash
docker build -t cashapp-gateway:local ./gateway   # из корня репозитория, контекст — только ./gateway
cd gateway && go vet ./... && go test -count=1 -race ./...
```

Тесты не требуют БД и сети: `internal/api/fake_ledger_test.go` — фейковый `LedgerServiceClient` с теми же статус-кодами, что у настоящего сервера.
