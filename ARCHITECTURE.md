# Архитектура (темы 8–12)

С темы 12 Ledger — отдельный процесс, а Gateway — его gRPC-клиент. Контракт лежит в `proto/ledger/v1/ledger.proto`; сгенерированный код есть в обоих модулях (`ledger/ledger/v1`, `gateway/ledger/v1`), поэтому модули не зависят друг от друга. Дерево ниже описывает внутренности Ledger; Gateway теперь знает только gRPC-клиент, HTTP-контракт и маппинг кодов gRPC → HTTP.

Ledger разделён на слои; зависимости направлены внутрь, к домену.

```
gateway/
  main.go                    создаёт gRPC-клиент по LEDGER_ADDR, передаёт его в api.NewRouter, корректно завершается
  ledger/v1/                 сгенерированный клиент и сообщения (make proto)
  internal/api/              HTTP: DTO, обработчики, middleware; знает только LedgerServiceClient
ledger/
  service.go, budget.go ...  публичный фасад: псевдонимы типов, интерфейс Service, фабрика NewService
  internal/domain/           сущности (Transaction, Budget, отчёт), Validate, контракты хранения
  internal/repository/pg/    реализация контрактов на PostgreSQL (весь SQL здесь)
  internal/service/          бизнес-логика: валидация, правило бюджета, отчёт и его кеш
  internal/app/              сборка: env → sql.Open → Ping → репозитории → сервис
  internal/grpcserver/       gRPC-сервер: сообщения ↔ домен, ошибки домена → коды gRPC
  ledger/v1/                 сгенерированный сервер и сообщения (make proto)
  cmd/server/                запуск gRPC-сервера, health, graceful shutdown
  internal/cache/            клиент Redis для кеша отчётов
  migrations/                миграции Goose (фабрика их не запускает)
```

## Кто от кого зависит

| Пакет | Импортирует | Не импортирует |
|---|---|---|
| internal/domain | только стандартную библиотеку | database/sql, net/http, остальные пакеты проекта |
| internal/repository/pg | domain, database/sql | service, app, Gateway, net/http |
| internal/service | domain | repository/pg, database/sql, net/http |
| internal/app | repository/pg, service, cache, драйвер pgx | Gateway |
| ledger (фасад) | domain, service, app | — |
| gateway | gateway/ledger/v1 (сгенерированный клиент), gRPC | модуль ledger, database/sql, pgx |
| ledger/internal/grpcserver | service, domain, ledger/v1 | repository/pg, database/sql |

Корневой пакет `ledger` остаётся публичным фасадом для тестов и утилит модуля; Gateway его больше не импортирует. Логики в фасаде нет.

## Контракты домена

- `BudgetRepository`: `Upsert`, `GetByCategory`, `List`.
- `ExpenseRepository`: `Add`, `List`, `SumByCategory`, `TotalsByCategory` (для отчёта).
- `CategoryLocker`: `WithCategoryLock` — выполняет функцию атомарно под блокировкой категории. В PostgreSQL это одна SQL-транзакция с advisory lock; транзакция передаётся репозиториям через `context`.
- `ReportCache`: кеш отчётов (Redis), `Purger`: очистка данных для тестов.

## Сервис

`service.Service` — интерфейс для Gateway: `SetBudget`, `ListBudgets`, `AddTransaction`, `ListTransactions`, `ReportSummary`.

`AddTransaction`: валидация сущности → нормализация (trim категории, округление до копейки, дата по умолчанию) → под блокировкой категории: для расхода с бюджетом проверка «потрачено + новая сумма ≤ лимит» (в целых копейках) → вставка → инвалидация кеша отчётов. Ошибки валидации сервис возвращает как `ValidationError`, превышение — как `ErrBudgetExceeded`.

## Gateway как gRPC-клиент

```go
conn, err := grpc.NewClient(os.Getenv("LEDGER_ADDR"), grpc.WithTransportCredentials(insecure.NewCredentials()))
client := ledgerv1.NewLedgerServiceClient(conn)
srv := &http.Server{Handler: api.NewRouter(client, api.WithReadiness(ready))}
```

Обработчик формирует gRPC-запрос из DTO и вызывает Ledger с контекстом запроса (в нём дедлайн из middleware `Timeout`). Ошибки: `InvalidArgument` → 400, `FailedPrecondition`/`Aborted` → 409 `budget exceeded`, `DeadlineExceeded`/`Canceled` → 504, остальное → 500. Пути, DTO и формат `{"error":"…"}` не менялись.

## Тесты

- `ledger/internal/service/service_test.go` — правило бюджета и валидация на фейковых репозиториях, без PostgreSQL и Redis.
- Тесты пакета `ledger` из прошлых тем не переписаны: `testmain_test.go` сопоставляет прежние функции (`SetBudget`, `AddTransaction`, ...) с сервисом из фабрики.
- `gateway/internal/api` — тесты на фейковом `LedgerServiceClient`, включая таблицу «код gRPC → статус HTTP».
- `ledger/internal/grpcserver` — тесты gRPC-сервера через `bufconn`.
