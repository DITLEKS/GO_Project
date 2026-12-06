# GO_Project

Учебный проект по дисциплине «Язык Go», темы 1–11.

## Устройство

Gateway — HTTP на :8080; Ledger — библиотека с доменом, сервисом, PostgreSQL и Redis. Gateway импортирует Ledger через локальный replace ../ledger. В Compose запускаются db, redis, gateway; отдельного контейнера Ledger нет. Команда ledger/cmd/server только проверяет инфраструктуру, HTTP/RPC у неё пока нет.

Подробности: [архитектура](ARCHITECTURE.md), [Gateway](gateway/README.md), [Ledger](ledger/README.md), [пакетный импорт](docs/bulk-import.md).

## Тема 11: Docker

Нужны Docker с BuildKit/Buildx, Docker Compose 2.20+, Go 1.24 для Goose; Python 3 для smoke-проверки. Команды ниже выполняются из корня в Bash/Git Bash/WSL. Порты 5432, 6379, 8080 должны быть свободны. Учётные данные postgres/postgres — только для локального стенда.

Основной файл — docker-compose.yml; compose.yml включает его, чтобы обычный docker compose использовал ту же конфигурацию. При переходе со старого стенда сначала выполните `docker compose down --remove-orphans` без -v. PostgreSQL теперь называется db; версия 16 и том postgres-data сохранены.

### 1. Зависимости и здоровье

```bash
docker compose config --quiet
docker compose up -d db
docker compose up -d --wait --wait-timeout 90 db
docker compose up -d --wait --wait-timeout 90 redis
docker compose ps
```

Redis обязателен при старте существующей фабрики Ledger. Ждём healthy до следующих шагов.

### 2. Ручные миграции Goose

```bash
go install -tags='no_clickhouse no_libsql no_mssql no_mysql no_sqlite3 no_vertica no_ydb' github.com/pressly/goose/v3/cmd/goose@v3.24.1
export PATH="$(go env GOPATH)/bin:$PATH"
export DATABASE_URL='postgres://postgres:postgres@localhost:5432/cashapp?sslmode=disable'
goose -dir ledger/migrations postgres "$DATABASE_URL" up
goose -dir ledger/migrations postgres "$DATABASE_URL" status
```

С хоста — localhost:5432 через проброс порта. Из Gateway — db:5432 и redis:6379. База в этом проекте везде cashapp. depends_on ожидает здоровье БД, но не применяет миграции. Не запускайте Gateway до goose up: фабрика проверяет схему и завершится при её отсутствии. Отдельный Compose-сервис миграций не нужен.

### 3. Сборка и запуск

```bash
docker compose build gateway
docker build -t cashapp-ledger:local ./ledger
docker compose up -d gateway
docker compose up -d --wait --wait-timeout 90 gateway
docker compose ps
```

Dockerfile обоих модулей: builder golang:1.24-alpine, CGO_ENABLED=0, -ldflags="-s -w"; runner alpine:3.22 с бинарником и пользователем без root. Ledger собирается из ./cmd/server, поскольку корень — библиотека. В Compose его не запускаем.

### 4. Проверка обязательных маршрутов

```bash
curl -fsS http://localhost:8080/ping
docker compose exec -T gateway wget -qO- http://localhost:8080/ping
python3 scripts/docker-smoke.py --category hw11-check-1
```

Сохранён JSON-контракт /ping: {"message":"pong"}, не plain text. Healthcheck Gateway использует wget из Alpine; он проверяет HTTP, а smoke отдельно проверяет БД.

Smoke вызывает POST/GET /api/budgets, POST/GET /api/transactions, POST /api/transactions/bulk и GET /api/reports/summary?from=2026-12-01&to=2026-12-31. Создаёт бюджет 100, записывает расходы 25, 10, 15, проверяет 409 при превышении и сумму -50 в отчёте. Учебные записи остаются в БД. Для нового прогона используйте новую категорию либо не задавайте её — скрипт создаст уникальную. Не запускайте на рабочей БД.

Ручные примеры с новой категорией:

```bash
curl -i -X POST http://localhost:8080/api/budgets -H 'Content-Type: application/json' -d '{"category":"hw11-manual-1","limit":5000}'
curl -i http://localhost:8080/api/budgets
curl -i -X POST http://localhost:8080/api/transactions -H 'Content-Type: application/json' -d '{"amount":-3000,"category":"hw11-manual-1","date":"2026-12-01"}'
curl -i http://localhost:8080/api/transactions
curl -i -X POST http://localhost:8080/api/transactions/bulk -H 'Content-Type: application/json' -d '[{"amount":-100,"category":"hw11-manual-1","date":"2026-12-02"}]'
curl -i 'http://localhost:8080/api/reports/summary?from=2026-12-01&to=2026-12-31'
```

### 5. Сохранность данных

После smoke с категорией hw11-check-1:

```bash
docker compose stop gateway
docker compose restart db
docker compose up -d --wait --wait-timeout 90 gateway
python3 scripts/docker-smoke.py --category hw11-check-1 --verify-only
```

verify-only ничего не записывает. `docker compose down` сохраняет том; `docker compose down -v` удаляет том и данные. Reset при старте не вызывается.

### Отдельные docker build / docker run

После запуска зависимостей и миграций остановите Compose Gateway:

```bash
docker compose stop gateway
docker build --build-context ledger_src=./ledger -f gateway/Dockerfile -t cashapp-gateway:local ./gateway
docker run -d --name cashapp-gateway-manual --network cashapp-dev -p 127.0.0.1:8080:8080 -e 'DATABASE_URL=postgres://postgres:postgres@db:5432/cashapp?sslmode=disable' -e REDIS_ADDR=redis:6379 cashapp-gateway:local
curl -fsS http://localhost:8080/ping
docker exec cashapp-gateway-manual wget -qO- http://localhost:8080/ping
docker rm -f cashapp-gateway-manual
docker compose up -d --wait gateway
```

Основной контекст ./gateway, дополнительный ledger_src=./ledger нужен для локального replace. Простой docker build ./gateway без --build-context не подходит этой структуре. БД в контейнерной сети доступна по имени db, не localhost.

## Локальная разработка и прошлые темы

Для запуска Go на хосте поднимите только db и redis, примените миграции, освободите порт Gateway:

```bash
cp .env.example .env
set -a; . ./.env; set +a
docker compose stop gateway
(cd gateway && go run .)
```

Go не читает .env автоматически. DATABASE_URL приоритетнее DB_HOST/DB_PORT/DB_USER/DB_PASS/DB_NAME; кеш настраивают REDIS_ADDR, REDIS_DB, REDIS_PASSWORD. Таймаут API GATEWAY_REQUEST_TIMEOUT по умолчанию 2s; некорректное значение заменяется значением по умолчанию. Контекст передаётся в сервис и SQL. Отчёт кешируется 30 секунд и инвалидируется после записи; после старта сбой кеша не отменяет SQL-расчёт.

Расходы отрицательные, доходы положительные. Бюджет накопительный. Валидация → 400, превышение → 409, таймаут → 504, ошибка SQL → 500. Bulk: до 1000 элементов / 1 МБ, workers 1–8 (по умолчанию 4), возможен частичный успех с кодом 200. Подробности — в docs/bulk-import.md.

Сохранились корневой go run . arg1 arg2, фасад Ledger, Validatable/CheckValid, DTO/middleware, отчёт с контекстом, пул воркеров импорта. Демо `(cd ledger && go run ./cmd/demo)` пишет в БД — только для учебной базы.

## Тесты и CI

Существующий .github/workflows/test.yml не меняется: vet/build, unit и интеграционные тесты, -race и покрытие. Свежие результаты смотрите в Actions.

Новый docker.yml собирает оба образа, явно применяет Goose, проверяет API внутри/снаружи и сохранность после рестарта БД и Gateway. Наличие workflow не означает, что он уже успешно выполнился.

Локальные интеграционные тесты — только в отдельной БД: Reset удаляет все её строки. Без TEST_DATABASE_URL интеграционные тесты пропускаются.

```bash
docker compose exec -T db createdb -U postgres cashapp_test
export TEST_DATABASE_URL='postgres://postgres:postgres@localhost:5432/cashapp_test?sslmode=disable'
export REDIS_ADDR=localhost:6379 REDIS_DB=15
goose -dir ledger/migrations postgres "$TEST_DATABASE_URL" up
for module in ledger gateway; do
  (cd "$module" && go vet ./... && go build ./... && go test -count=1 -race -cover ./...) || exit 1
done
```
