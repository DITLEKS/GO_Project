# Ledger: PostgreSQL + Redis

Бюджеты и транзакции лежат только в PostgreSQL, отчёты и список бюджетов кешируются в Redis на 30 секунд. Все данные привязаны к пользователю. Его id Ledger берёт из метаданных gRPC `x-user-id` (их ставит Gateway после проверки JWT). Без этого заголовка сервер отвечает `Unauthenticated`. Ledger — отдельный процесс с gRPC-сервером `LedgerService` (`cmd/server`, порт `LEDGER_GRPC_PORT`, по умолчанию 50051); Gateway вызывает его только по gRPC. Контракт — `proto/ledger/v1/ledger.proto`, сгенерированный код — `ledger/v1`. Данные не очищаются при старте/закрытии.

## Слои

| Пакет | Назначение |
|---|---|
| `internal/domain` | Сущности (`Transaction`, `Budget`, отчёт), `Validate`, контракты хранения. Без SQL и HTTP |
| `internal/repository/pg` | Реализация контрактов на PostgreSQL, весь SQL |
| `internal/service` | Интерфейс `Service` и бизнес-логика: валидация, правило бюджета, отчёт, использование кеша |
| `internal/app` | Фабрика: env → `sql.Open` → `Ping` → репозитории → сервис |
| `internal/grpcserver` | gRPC-обработчики: сообщения ↔ домен, ошибки домена → коды gRPC. Логики нет |
| `internal/cache` | Кеш отчётов и бюджетов в Redis, счётчики для `/metrics` |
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

Методы `Service`: `SetBudget` (upsert по паре «пользователь, категория»), `ListBudgets`, `AddTransaction` (возвращает запись с id из базы), `ListTransactions`, `ImportTransactions`, `ReportSummary` (по категориям считает расходы, лимит и процент его использования), `ExportCSV`, `ImportCSV`. Пользователя методы берут из контекста: `domain.WithUser(ctx, id)`. Все принимают `context.Context`. Ошибки валидации — `ledger.ValidationError`, превышение лимита — `ledger.ErrBudgetExceeded`. `ledger.LoadBudgets(ctx, svc, io.Reader)` загружает бюджеты из JSON.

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
goose -table auth_goose_db_version -dir auth/migrations postgres "$DATABASE_URL" up   # для Auth
(cd ledger && go run ./cmd/server)
# Откат последней миграции (удаляет таблицу):
# goose -dir ledger/migrations postgres "$DATABASE_URL" down
```

Без Docker: `createdb -h localhost -U postgres cashapp`, запустите Redis локально. `DATABASE_URL` приоритетна; fallback: DB_HOST=localhost, DB_PORT=5432, DB_USER=postgres, DB_PASS=postgres, DB_NAME=cashapp. REDIS_ADDR=localhost:6379, REDIS_DB=0, REDIS_PASSWORD опциональна. `.env` автоматически не загружается. Пул SQL 10/5, Ping при старте. Без PostgreSQL процесс не запустится, без Redis запустится и будет читать базу; неверный `REDIS_DB` — ошибка.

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

Повторный отчёт пишет в лог `report cache hit`.

| Что | Ключ в Redis | Когда перестаёт использоваться |
|---|---|---|
| отчёт | `report:summary:v2:u<user>:v<версия>:<from>:<to>` | после любой записи пользователя: меняется версия в `report_versions` |
| список бюджетов | `budgets:u<user>:g<поколение>` | после сохранения бюджета: растёт `budgets:u<user>:generation` |

Оба значения живут 30 секунд. Если поколение бюджетов не удалось увеличить (Redis не ответил), старый список может прожить до конца TTL. На отчёты это не влияет: их версию меняют триггеры PostgreSQL. `GET http://localhost:9091/metrics` отдаёт счётчики `hit`, `miss`, `error`, `write_errors` и `budget_invalidation_errors`. Используйте отдельный REDIS_DB для тестов/разных БД. Перезапуск сохраняет данные; `docker compose down -v` удаляет том.

## CSV

`ExportCSV(from, to)` пишет `date,amount,category,description` от старых записей к новым. Значения, которые начинаются с `=`, `+`, `@`, табуляции или возврата каретки, получают апостроф в начале.

`ImportCSV` понимает BOM, разделители `,` и `;`, русские и английские заголовки в любом порядке, даты `ГГГГ-ММ-ДД` и `ДД.ММ.ГГГГ`, десятичную запятую. В файле не больше 5000 строк. Верные строки сохраняет пул воркеров (тот же, что в `ImportTransactions`). Ошибки возвращаются с номером строки файла, заголовок считается строкой 1.

## Пользователи

Миграция `00003_user_id.sql` добавляет `user_id` в бюджеты и транзакции, ограничение `UNIQUE (user_id, category)` и индекс `(user_id, category, date)`. Advisory-блокировка категории и ключи кеша тоже учитывают пользователя. `user_id = 0` — данные, созданные до появления авторизации.

Миграция `00004_report_versions.sql` добавляет таблицу `report_versions` и триггеры на `budgets` и `expenses`.

## gRPC-сервер

Запуск: `make run-ledger` или `(cd ledger && go run ./cmd/server)`. Переменные: `LEDGER_GRPC_PORT` (50051), `LEDGER_METRICS_PORT` (9091), `SHUTDOWN_TIMEOUT` (10s), `DATABASE_URL`, `REDIS_*`. Не публикуйте этот порт наружу: Ledger верит заголовку `x-user-id`, поэтому достучаться до него должен только Gateway. Сервер слушает `0.0.0.0:$LEDGER_GRPC_PORT`, логирует каждый вызов с кодом ответа и регистрирует стандартный gRPC health-сервис: статус зависит от `Ping` PostgreSQL (проверка раз в 2 секунды). `ledger healthcheck` — та же проверка для Docker.

| Ошибка сервиса | Код gRPC |
|---|---|
| `ValidationError` | `InvalidArgument` (текст ошибки сохраняется) |
| `ErrBudgetExceeded` | `FailedPrecondition` (`budget exceeded`) |
| нет или неверный `x-user-id` | `Unauthenticated` |
| `context.DeadlineExceeded` / `context.Canceled` | `DeadlineExceeded` / `Canceled` |
| остальное | `Internal` (детали только в логе сервера) |

На SIGTERM сервер перестаёт принимать новые вызовы, дожидается текущих (`GracefulStop`, не дольше `SHUTDOWN_TIMEOUT`) и закрывает PostgreSQL и Redis.

## Тесты

Тесты сервиса (`internal/service`) работают на фейковых репозиториях, без PostgreSQL и Redis. Интеграционные тесты требуют отдельную TEST_DATABASE_URL, применённые миграции и REDIS_DB=15; без TEST_DATABASE_URL они пропускаются. `Reset` удаляет ВСЕ строки; он не входит в `Service` и доступен тестам через `ledger.Resetter`. Полные сценарии и порядок запуска — в корневом README.
