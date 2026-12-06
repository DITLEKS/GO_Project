# Gateway: HTTP поверх сервиса Ledger

Gateway импортирует Ledger через локальный replace и зависит от `ledger.Service` и фабрики `ledger.NewService`. Отдельного сетевого Ledger в теме 11 нет.

## Запуск

Полная инструкция Docker build/run, Compose, Goose и проверки API — в [корневом README](../README.md).

Из корня, после установки Goose:

```bash
docker compose up -d --wait db redis
export DATABASE_URL='postgres://postgres:postgres@localhost:5432/cashapp?sslmode=disable'
goose -dir ledger/migrations postgres "$DATABASE_URL" up
docker compose build gateway
docker compose up -d --wait gateway
python3 scripts/docker-smoke.py
```

Не запускайте весь стенд до применения миграций на пустой БД. Из контейнера PostgreSQL доступен как `db:5432`, Redis — `redis:6379`; localhost используется только при запуске Go на хосте. `.env` Go автоматически не загружает.

## Сборка

```bash
docker build --build-context ledger_src=./ledger -f gateway/Dockerfile -t cashapp-gateway:local ./gateway
```

Основной build-контекст — `./gateway`, дополнительный — `./ledger`. Сборка двухэтапная, CGO отключён, runner запускает непривилегированного пользователя. Порт HTTP — 8080.

## HTTP

| Метод | Путь |
|---|---|
| GET | /ping |
| POST, GET | /api/budgets |
| POST, GET | /api/transactions |
| POST | /api/transactions/bulk?workers=4 |
| GET | /api/reports/summary?from=2026-12-01&to=2026-12-31 |

`/ping`: 200 и `{"message":"pong"}`. Все ответы JSON. Валидация → 400, бюджет → 409, таймаут → 504, ошибка SQL → 500. Расходы отрицательные, доходы положительные. Bulk не атомарен и может вернуть 200 с частично отклонёнными элементами. Подробнее: [пакетный импорт](../docs/bulk-import.md).

Сервис создаётся через `ledger.NewService(ctx)`; миграции фабрика не выполняет. Обработчики переводят ошибки сервиса в HTTP и не знают деталей SQL. Таймаут API по умолчанию 2s, переменная `GATEWAY_REQUEST_TIMEOUT`; /ping этим таймаутом не ограничен. После перезапуска данные сохраняются в PostgreSQL.

## Тесты

Укажите отдельную TEST_DATABASE_URL и REDIS_DB=15, примените миграции, затем из gateway запустите `go vet ./...` и `go test -count=1 -race -cover ./...`. Тесты работают через `ledger.NewService`; тестовая БД очищается через `ledger.Resetter`. Без TEST_DATABASE_URL интеграционные сценарии пропускаются; в CI они включены.
