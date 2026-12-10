# Демонстрация

Сценарий из задания: пользователь вносит траты в таблицу и получает отчёт. Таблица отправляет те же HTTP-запросы, что и `scripts/demo.sh`, поэтому ниже полный вывод скрипта. Токены в нём сокращены.

## Как повторить

```bash
make env && make compose-up
make demo                       # или BASE_URL=https://api.example.com ./scripts/demo.sh
docker compose logs ledger | grep 'report cache'
```

Скрипт при каждом запуске регистрирует нового пользователя (`demo-<время>@example.com`), так что его можно запускать повторно на одной базе. Даты в сценарии относятся к декабрю 2026 года.

## Шаги

| Шаг | Что происходит |
|---|---|
| 1 | `/ping` и `/ready` отвечают 200 |
| 2 | регистрация возвращает 201 и JWT |
| 3 | запрос без токена получает 401 |
| 4 | задаются бюджеты: еда 5000, транспорт 2000 |
| 5 | транзакции из таблицы сохраняются (201) |
| 6 | транзакция сверх лимита получает 409 и не сохраняется |
| 7 | отчёт запрашивается дважды: в первый раз кеш Redis пуст, во второй ответ берётся из кеша |
| 8 | транзакции выгружаются в CSV |
| 9 | загружается CSV с двумя плохими строками: принято 4, отклонено 2, указаны номера строк |
| 10 | итоговый отчёт: расходы по категориям, лимит, процент использования, общие доходы, расходы и баланс |
| 11 | второй пользователь получает пустой список, чужих данных он не видит |

## Лог кеша Ledger

Число после пользователя (`v6`, `v10`) — версия данных. Она растёт после каждой записи. Поэтому после импорта отчёт считается заново, а не берётся из кеша:

```text
report cache miss: report:summary:v2:u1:v6:2026-12-01:2026-12-28
report cache hit: report:summary:v2:u1:v6:2026-12-01:2026-12-28
report cache miss: report:summary:v2:u1:v10:2026-12-01:2026-12-31
```

## Вывод скрипта

```text
== 1. Service is alive and ready
GET /ping -> HTTP 200
{
  "message": "pong"
}
GET /ready -> HTTP 200
{
  "status": "ready"
}

== 2. Register (or log in when the user already exists)
POST /api/auth/register -> HTTP 201
{
  "user_id": 7,
  "email": "demo-1700000000@example.com",
  "access_token": "eyJhbGciOiJIUzI1NiIs...(JWT)",
  "token_type": "Bearer",
  "expires_in": 86399,
  "expires_at": "2026-12-16T21:38:12Z"
}
token: eyJhbGciOiJIUzI1NiIs...

== 3. The API refuses requests without a token
GET /api/transactions -> HTTP 401
{
  "error": "missing bearer token"
}

== 4. Set budgets (upsert per category)
POST /api/budgets -> HTTP 201
{
  "category": "demo-food",
  "limit": 5000,
  "period": "month"
}
POST /api/budgets -> HTTP 201
{
  "category": "demo-transport",
  "limit": 2000,
  "period": "month"
}

== 5. Add transactions (what the sheet sends row by row)
POST /api/transactions -> HTTP 201
{
  "id": 26,
  "amount": -1200,
  "category": "demo-food",
  "description": "Groceries",
  "date": "2026-12-05"
}
POST /api/transactions -> HTTP 201
{
  "id": 27,
  "amount": -2300,
  "category": "demo-food",
  "description": "Restaurant",
  "date": "2026-12-07"
}
POST /api/transactions -> HTTP 201
{
  "id": 28,
  "amount": -800,
  "category": "demo-transport",
  "description": "Taxi",
  "date": "2026-12-08"
}
POST /api/transactions -> HTTP 201
{
  "id": 29,
  "amount": 100000,
  "category": "demo-salary",
  "description": "Salary",
  "date": "2026-12-10"
}

== 6. Budget rule: 1200 + 2300 + 2000 > 5000, so the transaction is rejected (409) and not saved
POST /api/transactions -> HTTP 409
{
  "error": "budget exceeded"
}

== 7. Report for the month (first call: cache miss; second call: cache hit)
GET /api/reports/summary?from=2026-12-01&to=2026-12-28 -> HTTP 200
{
  "from": "2026-12-01",
  "to": "2026-12-28",
  "income": 100000,
  "expenses": 4300,
  "balance": 95700,
  "categories": [
    {
      "category": "demo-food",
      "total": -3500,
      "expenses": 3500,
      "budget_limit": 5000,
      "budget_used_percent": 70
    },
    {
      "category": "demo-salary",
      "total": 100000,
      "expenses": 0
    },
    {
      "category": "demo-transport",
      "total": -800,
      "expenses": 800,
      "budget_limit": 2000,
      "budget_used_percent": 40
    }
  ]
}
-- same request again
GET /api/reports/summary?from=2026-12-01&to=2026-12-28 -> HTTP 200
{
  "from": "2026-12-01",
  "to": "2026-12-28",
  "income": 100000,
  "expenses": 4300,
  "balance": 95700,
  "categories": [
    {
      "category": "demo-food",
      "total": -3500,
      "expenses": 3500,
      "budget_limit": 5000,
      "budget_used_percent": 70
    },
    {
      "category": "demo-salary",
      "total": 100000,
      "expenses": 0
    },
    {
      "category": "demo-transport",
      "total": -800,
      "expenses": 800,
      "budget_limit": 2000,
      "budget_used_percent": 40
    }
  ]
}
The Ledger log shows 'report cache miss' for the first call and 'report cache hit' for the second:
  docker compose logs ledger | grep 'report cache'

== 8. CSV export
GET /api/transactions/export.csv?from=2026-12-01&to=2026-12-28 -> HTTP 200
date,amount,category,description
2026-12-05,-1200.00,demo-food,Groceries
2026-12-07,-2300.00,demo-food,Restaurant
2026-12-08,-800.00,demo-transport,Taxi
2026-12-10,100000.00,demo-salary,Salary

== 9. CSV import with validation (one broken row, one row over the budget)
POST /api/transactions/import -> HTTP 200
{
  "accepted": 4,
  "rejected": 2,
  "errors": [
    {
      "index": 5,
      "error": "invalid amount \"abc\""
    },
    {
      "index": 6,
      "error": "budget exceeded"
    }
  ]
}
(Rows that are valid are saved; 'errors[].index' is the line number of the CSV file.)

== 10. Report after the import (the cache was invalidated by the new data)
GET /api/reports/summary?from=2026-12-01&to=2026-12-31 -> HTTP 200
{
  "from": "2026-12-01",
  "to": "2026-12-31",
  "income": 150000,
  "expenses": 5939.9,
  "balance": 144060.1,
  "categories": [
    {
      "category": "demo-food",
      "total": -3939.9,
      "expenses": 3939.9,
      "budget_limit": 5000,
      "budget_used_percent": 78.8
    },
    {
      "category": "demo-salary",
      "total": 150000,
      "expenses": 0
    },
    {
      "category": "demo-transport",
      "total": -2000,
      "expenses": 2000,
      "budget_limit": 2000,
      "budget_used_percent": 100
    }
  ]
}

== 11. Data is private: a second user sees none of it
POST /api/auth/register -> HTTP 201
{
  "user_id": 8,
  "email": "other-demo-1700000000@example.com",
  "access_token": "eyJhbGciOiJIUzI1NiIs...(JWT)",
  "token_type": "Bearer",
  "expires_in": 86399,
  "expires_at": "2026-12-16T21:38:12Z"
}
GET /api/transactions -> HTTP 200
[]

Demo finished.
```

## То же в Google Таблице

1. На листе «Бюджеты» заданы категории и лимиты. Меню «Траты → Сохранить бюджеты» выполняет шаг 4.
2. На листе «Транзакции» вписаны строки. Меню «Траты → Отправить новые транзакции» выполняет шаг 5. У строки сверх лимита в столбце «Статус» появится «превышен лимит бюджета» (шаг 6).
3. Меню «Траты → Загрузить отчёт за период» заполняет лист «Отчёт» (шаги 7 и 10). Для каждой категории там видны итог, расходы, лимит и процент использования, внизу доходы, расходы и баланс.

Скрипт таблицы проверяет автотест [google-sheets/test/code.test.js](../google-sheets/test/code.test.js). Он запускается против настоящего Gateway.
