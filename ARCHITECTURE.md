# Архитектура

В проекте три сервиса. Gateway принимает HTTP и вызывает Ledger и Auth по gRPC. Каждый сервис собирается как отдельный Go-модуль и отдельный Docker-образ. Общего кода у них нет: gRPC-код, сгенерированный из `proto/ledger/v1` и `proto/auth/v1`, лежит в каждом модуле, который его использует.

```
Sheets, curl ──HTTP + JWT──▶ gateway ──gRPC (x-user-id)──▶ ledger ──▶ PostgreSQL, Redis
                                └──────gRPC────────────────▶ auth   ──▶ PostgreSQL (users)
```

## Авторизация и разделение данных

1. Gateway принимает `POST /api/auth/register` и `POST /api/auth/login` и передаёт их в Auth. Auth проверяет пароль (bcrypt) и выдаёт JWT: HS256, `iss=cashapp-auth`, `sub` равен id пользователя.
2. Middleware `Authenticate` проверяет подпись, алгоритм, издателя и срок токена в каждом запросе к `/api/*`, кроме регистрации и входа. Без `JWT_SECRET` Gateway не запускается, поэтому защищённые пути не могут остаться открытыми.
3. Gateway кладёт id пользователя в контекст, а клиентский перехватчик `UserMetadataInterceptor` добавляет его в метаданные каждого gRPC-вызова (`x-user-id`). Ledger доверяет этому заголовку, потому что его порт доступен только внутри сети Compose.
4. В Ledger `UserInterceptor` отклоняет вызовы без корректного `x-user-id` (`Unauthenticated`) и кладёт пользователя в контекст. Репозитории фильтруют по `user_id`. Бюджет уникален по паре «пользователь, категория». Advisory-блокировка и ключи кеша тоже зависят от пользователя. Пользователь 0 — это данные, созданные до появления авторизации.

## Отчёты и CSV

`ReportSummary` берёт суммы по категориям за период и бюджеты пользователя. Для категорий с лимитом он добавляет `expenses`, `budget_limit` и `budget_used_percent` (расходы периода, делённые на лимит, умноженные на 100). Результат лежит в Redis 30 секунд под ключом `report:summary:v2:u<user>:v<версия>:<from>:<to>`. Версия своя у каждого пользователя, хранится в PostgreSQL и растёт триггерами при любой записи. Список бюджетов кешируется отдельно, его поколение меняется после сохранения бюджета.

`ExportCSV` отдаёт `date,amount,category,description`, значения вроде `=...` получают апостроф в начале. `ImportCSV` разбирает файл (BOM, разделители `,` и `;`, русские и английские заголовки, два формата даты), проверяет строки по одной и передаёт верные тому же пулу воркеров, что и `bulk`. Ошибки возвращаются с номерами строк файла. Размер файла и число строк ограничены.

## Развёртывание

В `docker-compose.yml` описаны `db`, `redis`, одноразовый `migrate` (Goose для Ledger и Auth), `ledger`, `auth`, `gateway` и необязательный `caddy` (профиль `public`, HTTPS). Наружу выходит только Gateway или Caddy.

## Внутри Ledger и Gateway

Auth устроен так же, как Ledger: `auth/internal/{domain,service,token,hasher,repository/pg,grpcserver,app}`. Подробности в [auth/README.md](auth/README.md). Дерево ниже описывает Gateway и Ledger.

Зависимости в Ledger направлены внутрь, к домену.

```
gateway/
  main.go                    создаёт gRPC-клиенты, собирает роутер, завершается по SIGTERM
  ledger/v1/, auth/v1/       сгенерированные клиенты и сообщения (make proto)
  internal/api/              HTTP: DTO, обработчики, JWT-middleware, CSV, Swagger; знает только gRPC-клиенты
ledger/
  service.go, budget.go ...  публичный фасад: псевдонимы типов, интерфейс Service, фабрика NewService
  internal/domain/           сущности (Transaction, Budget, отчёт), Validate, контракты хранения
  internal/repository/pg/    реализация контрактов на PostgreSQL (весь SQL здесь)
  internal/service/          бизнес-логика: валидация, правило бюджета, отчёт, использование кеша
  internal/app/              сборка: env → sql.Open → Ping → репозитории → сервис
  internal/grpcserver/       gRPC-сервер: сообщения ↔ домен, ошибки домена → коды gRPC
  ledger/v1/                 сгенерированный сервер и сообщения (make proto)
  cmd/server/                запуск gRPC-сервера, health, graceful shutdown
  internal/cache/            кеш отчётов и бюджетов в Redis, счётчики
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

Корневой пакет `ledger` — фасад для тестов и утилит модуля. Gateway его не импортирует, логики в нём нет.

## Контракты домена

- `BudgetRepository`: `Upsert`, `GetByCategory`, `List`.
- `ExpenseRepository`: `Add`, `List`, `SumByCategory`, `TotalsByCategory` (для отчёта).
- `CategoryLocker`: `WithCategoryLock` — выполняет функцию атомарно под блокировкой категории. В PostgreSQL это одна SQL-транзакция с advisory lock; транзакция передаётся репозиториям через `context`.
- `ReportCache`, `BudgetCache`: кеш в Redis, `ReportVersions`: версия данных отчёта из PostgreSQL, `Purger`: очистка данных для тестов.

## Сервис

`service.Service` — интерфейс для gRPC-слоя: `SetBudget`, `ListBudgets`, `AddTransaction`, `ListTransactions`, `ImportTransactions`, `ReportSummary`, `ExportCSV`, `ImportCSV`. Пользователь берётся из контекста (`domain.UserFromContext`).

`AddTransaction`: валидация сущности → нормализация (trim категории, округление до копейки, дата по умолчанию) → под блокировкой категории: для расхода с бюджетом проверка «потрачено + новая сумма ≤ лимит» (в целых копейках) → вставка (триггер меняет версию отчётов). Ошибки валидации сервис возвращает как `ValidationError`, превышение — как `ErrBudgetExceeded`.

## Gateway как gRPC-клиент

```go
conn, err := grpc.NewClient(os.Getenv("LEDGER_ADDR"), grpc.WithTransportCredentials(insecure.NewCredentials()))
client := ledgerv1.NewLedgerServiceClient(conn)
srv := &http.Server{Handler: api.NewRouter(client, api.WithReadiness(ready), api.WithAuth(authClient, verifier))}
```

Обработчик собирает gRPC-запрос из DTO и вызывает Ledger с контекстом запроса (в нём дедлайн из middleware `Timeout`). Ошибки переводятся так: `InvalidArgument` в 400, `FailedPrecondition` и `Aborted` в 409 `budget exceeded`, `Unauthenticated` в 401, `DeadlineExceeded` и `Canceled` в 504, остальное в 500. Формат ошибки везде `{"error":"…"}`.

## Тесты

- `ledger/internal/service/service_test.go` — правило бюджета и валидация на фейковых репозиториях, без PostgreSQL и Redis.
- Тесты пакета `ledger` из прошлых тем не переписаны: `testmain_test.go` сопоставляет прежние функции (`SetBudget`, `AddTransaction`, ...) с сервисом из фабрики.
- `gateway/internal/api` — тесты на фейковых `LedgerServiceClient` и `AuthServiceClient`: таблица «код gRPC → статус HTTP», таблица неверных токенов, проверка, что каждый защищённый путь отвечает 401 без токена.
- `ledger/internal/service/csv_test.go`, `ledger/users_test.go` — CSV (импорт, экспорт, круговой обмен) и изоляция пользователей в PostgreSQL.
- `auth/internal/*` — домен, хеширование, токены, сервис, gRPC, репозиторий.
- `google-sheets/test/code.test.js` — скрипт таблицы против настоящего Gateway.
- `ledger/internal/grpcserver` — тесты gRPC-сервера через `bufconn`.
