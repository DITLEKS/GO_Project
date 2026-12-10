# Ledger: PostgreSQL + Redis

Хранение бюджетов/транзакций — только PostgreSQL, отчёты — Redis TTL 30 секунд. Ledger — отдельный процесс с gRPC-сервером `LedgerService` (`cmd/server`, порт `LEDGER_GRPC_PORT`, по умолчанию 50051); Gateway вызывает его только по gRPC. Контракт — `proto/ledger/v1/ledger.proto`, сгенерированный код — `ledger/v1`. Данные не очищаются при старте/закрытии.

## Слои

| Пакет | Назначение |
|---|---|
| `internal/domain` | Сущности (`Transaction`, `Budget`, отчёт), `Validate`, контракты хранения. Без SQL и HTTP |
| `internal/repository/pg` | Реализация контрактов на PostgreSQL, весь SQL |
| `internal/service` | Интерфейс `Service` и бизнес-логика: валидация, правило бюджета, отчёт и его кеш |
| `internal/app` | Фабрика: env → `sql.Open` → `Ping` → репозитории → сервис |
| `internal/grpcserver` | gRPC-обработчики: сообщения ↔ домен, ошибки домена → коды gRPC. Логики нет |
| `internal/cache` | Клиент Redis для кеша отчётов |
| `ledger` (корень) | Публичный фасад: псевдонимы типов, `Service`, `NewService`. Логики нет |
| `ledger/v1` | Код, сгенерированный из `ledger.proto` (`make proto`) |

Зависимости направлены внутрь, к домену. Подробности — в `ARCHITECTURE.md` в корне репозитория.

## Использование

```go
svc, closeFn, err := ledger.NewService(ctx) // миграции не запускает
if err != nil {
    return err
}
defer closeFn()
```

Методы `Service`: `SetBudget` (UPSERT, возвращает нормализованный бюджет), `ListBudgets`, `AddTransaction` (возвращает запись с SQL ID), `ListTransactions`, `ReportSummary`. Все принимают `context.Context`. Ошибки валидации — `ledger.ValidationError`, превышение лимита — `ledger.ErrBudgetExceeded`. `ledger.LoadBudgets(ctx, svc, io.Reader)` загружает бюджеты из JSON.

Отрицательные суммы — расходы, положительные — доходы; доход не уменьшает расходы. Категория без бюджета не ограничивается. Правило «потрачено + новая сумма ≤ лимит» проверяет сервис; проверка и INSERT атомарны (одна SQL-транзакция с advisory lock категории). Суммы — NUMERIC(14,2), даты — DATE; пустая дата становится сегодняшней UTC-датой.

## Запуск

Из корня:

```bash
docker compose up -d --wait
cp .env.example .env
set -a; . ./.env; set +a
go install -tags='no_clickhouse no_libsql no_mssql no_mysql no_sqlite3 no_vertica no_ydb' github.com/pressly/goose/v3/cmd/goose@v3.24.1
export PATH="$(go env GOPATH)/bin:$PATH"
goose -dir ledger/migrations postgres "$DATABASE_URL" up
(cd ledger && go run ./cmd/server)
# Откат последней миграции (удаляет таблицу):
# goose -dir ledger/migrations postgres "$DATABASE_URL" down
```

Без Docker: `createdb -h localhost -U postgres cashapp`, запустите Redis локально. `DATABASE_URL` приоритетна; fallback: DB_HOST=localhost, DB_PORT=5432, DB_USER=postgres, DB_PASS=postgres, DB_NAME=cashapp. REDIS_ADDR=localhost:6379, REDIS_DB=0, REDIS_PASSWORD опциональна. `.env` автоматически не загружается. Пул SQL 10/5, Ping при старте; ошибки подключения завершают процесс.

Для HTTP запустите в другом терминале Gateway (он находит Ledger по `LEDGER_ADDR`, по умолчанию `localhost:50051`):

```bash
(cd gateway && go run .)
curl -i -X POST localhost:8080/api/budgets -H 'Content-Type: application/json' -d '{"category":"еда","limit":5000}'
curl -i -X POST localhost:8080/api/transactions -H 'Content-Type: application/json' -d '{"amount":-3000,"category":"еда","date":"2026-11-01"}'
curl -i localhost:8080/api/transactions
curl -i localhost:8080/api/budgets
curl -i 'localhost:8080/api/reports/summary?from=2026-11-01&to=2026-11-30'
curl -i 'localhost:8080/api/reports/summary?from=2026-11-01&to=2026-11-30'
```

Повторный отчёт логирует cache hit. Запись меняет поколение кеша, TTL 30 секунд; сбой Redis после старта → чтение SQL. Используйте отдельный REDIS_DB для тестов/разных БД. Перезапуск сохраняет данные; `docker compose down -v` удаляет том.

## gRPC-сервер

Запуск: `make run-ledger` или `(cd ledger && go run ./cmd/server)`. Переменные: `LEDGER_GRPC_PORT` (50051), `SHUTDOWN_TIMEOUT` (10s), `DATABASE_URL`, `REDIS_*`. Сервер слушает `0.0.0.0:$LEDGER_GRPC_PORT`, логирует каждый вызов с кодом ответа и регистрирует стандартный gRPC health-сервис: статус зависит от `Ping` PostgreSQL (проверка раз в 2 секунды). `ledger healthcheck` — та же проверка для Docker.

| Ошибка сервиса | Код gRPC |
|---|---|
| `ValidationError` | `InvalidArgument` (текст ошибки сохраняется) |
| `ErrBudgetExceeded` | `FailedPrecondition` (`budget exceeded`) |
| `context.DeadlineExceeded` / `context.Canceled` | `DeadlineExceeded` / `Canceled` |
| остальное | `Internal` (детали только в логе сервера) |

На SIGTERM сервер перестаёт принимать новые вызовы, дожидается текущих (`GracefulStop`, не дольше `SHUTDOWN_TIMEOUT`) и закрывает PostgreSQL и Redis.

## Тесты

Тесты сервиса (`internal/service`) работают на фейковых репозиториях, без PostgreSQL и Redis. Интеграционные тесты требуют отдельную TEST_DATABASE_URL, применённые миграции и REDIS_DB=15; без TEST_DATABASE_URL они пропускаются. `Reset` удаляет ВСЕ строки; он не входит в `Service` и доступен тестам через `ledger.Resetter`. Полные сценарии и порядок запуска — в корневом README.
