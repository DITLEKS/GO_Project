# Система аналитики личных трат

Автор: Александра Харитонова

Учебный проект на Go. Вы вносите траты в Google Таблицу, сервис сохраняет их в PostgreSQL, проверяет лимиты по категориям и возвращает отчёт обратно в таблицу.

```
Google Таблица + Apps Script ──HTTPS, JWT──▶ Gateway :8080 ──gRPC──▶ Ledger :50051 ──▶ PostgreSQL
                                                  │                          └────────▶ Redis (кеш)
                                                  └──gRPC──▶ Auth :50052 ──▶ PostgreSQL (пользователи)
```

- **Gateway** принимает HTTP, проверяет JWT, вызывает Ledger и Auth по gRPC и переводит gRPC-ошибки в HTTP-коды. С базой не работает. Отдаёт Swagger UI.
- **Ledger** хранит транзакции и бюджеты, проверяет лимиты, считает отчёты, импортирует и экспортирует CSV. Данные разных пользователей не пересекаются.
- **Auth** регистрирует пользователей, проверяет пароли (bcrypt) и выдаёт JWT.
- **Google Таблица** служит интерфейсом. Скрипт Apps Script вызывает API.

Контракты лежат в [proto/ledger/v1](proto/ledger/v1/ledger.proto), [proto/auth/v1](proto/auth/v1/auth.proto) и [openapi.yaml](gateway/internal/api/openapi.yaml). Остальное:

- [Архитектура](ARCHITECTURE.md)
- [Демонстрация с выводом](docs/DEMO.md)
- [Подключение Google Таблицы](google-sheets/README.md)
- [Деплой на сервер с HTTPS](gateway/README_DEPLOY.md)
- [Пакетный импорт](docs/bulk-import.md)
- [Auth](auth/README.md), [Ledger](ledger/README.md), [Gateway](gateway/README.md)

## Запуск

Нужны Docker с Compose и `make`. Миграции применяет контейнер `migrate`, Go и Goose на машине не нужны.

```bash
git clone https://github.com/DITLEKS/GO_Project.git && cd GO_Project
make env          # создаст .env и запишет в него случайный JWT_SECRET
make compose-up   # соберёт образы, запустит все сервисы, дождётся /ready
make demo         # пройдёт весь сценарий
```

Если `make` нет: скопируйте `.env.example` в `.env`, впишите в `JWT_SECRET` результат `openssl rand -hex 32` и выполните `docker compose up -d --build`. Без `JWT_SECRET` (или с секретом короче 32 символов) сервисы не стартуют.

Проверка:

```bash
curl http://localhost:8080/ping    # {"message":"pong"}
curl http://localhost:8080/ready   # {"status":"ready"}
```

Swagger UI открывается на http://localhost:8080/docs. Остановить стенд: `make compose-down`. Данные останутся в томе `postgres-data`.

Сервисы стартуют по цепочке: `db`, затем `migrate` (применяет миграции и завершается), затем `ledger` и `auth`, затем `gateway`. Порты db, redis и счётчиков (9091) открыты только на 127.0.0.1, gRPC-порты наружу не выходят.

### Публичный адрес

Apps Script работает на серверах Google и до `localhost` не достанет. Нужен адрес из интернета. Если у вас есть сервер и домен, укажите в `.env` `PUBLIC_HOST=api.example.com` и запустите:

```bash
docker compose --profile public up -d --build
curl https://api.example.com/ping
```

Caddy сам получит сертификат Let's Encrypt. Пошаговая инструкция для виртуальной машины: [gateway/README_DEPLOY.md](gateway/README_DEPLOY.md). Чтобы быстро проверить таблицу с ноутбука, подойдёт `cloudflared tunnel --url http://localhost:8080` или `ngrok http 8080`.

## Документация API

Swagger UI: `/docs`. Спецификация OpenAPI 3.0.3: `/openapi.yaml`. Скрипты Swagger UI грузятся с CDN unpkg, поэтому странице нужен интернет. Чтобы выполнять защищённые запросы из Swagger, нажмите Authorize и вставьте `access_token` из ответа на вход.

## Эндпоинты

Все пути, кроме публичных, требуют заголовок `Authorization: Bearer <JWT>`.

| Метод | Путь | Доступ | Что делает | Коды |
|---|---|---|---|---|
| GET | `/ping` | открыт | проверяет, что Gateway жив | 200 |
| GET | `/ready` | открыт | проверяет Ledger и Auth | 200, 503 |
| GET | `/docs`, `/openapi.yaml` | открыт | Swagger UI и спецификация | 200 |
| POST | `/api/auth/register` | открыт | регистрирует и сразу выдаёт токен | 201, 400, 409 |
| POST | `/api/auth/login` | открыт | выдаёт токен | 200, 400, 401 |
| POST, GET | `/api/budgets` | JWT | задаёт лимит категории (upsert), отдаёт список | 201 или 200, 400, 401, 500 |
| POST, GET | `/api/transactions` | JWT | добавляет транзакцию, отдаёт список | 201 или 200, 400, 401, 409, 500 |
| POST | `/api/transactions/bulk?workers=N` | JWT | принимает JSON-массив транзакций | 200, 400, 401 |
| GET | `/api/transactions/export.csv?from&to` | JWT | отдаёт CSV | 200, 400, 401 |
| POST | `/api/transactions/import?workers=N` | JWT | загружает CSV и возвращает ошибки по строкам | 200, 400, 401, 413 |
| GET | `/api/reports/summary?from&to` | JWT | отдаёт отчёт за период | 200, 400, 401 |

Ошибки всегда приходят в одном виде: `{"error":"текст"}`. Плохой JSON, пустая категория, нулевая сумма, неверная дата и лимит не больше нуля дают 400. Если транзакция превысит лимит категории, API вернёт 409 `budget exceeded` и ничего не сохранит. Внутренние сбои дают 500 `internal server error`, подробности пишутся только в лог. Расход записывается с минусом, доход с плюсом.

### Примеры

```bash
BASE=http://localhost:8080

# Регистрация (201) возвращает токен. Для повторного входа: POST /api/auth/login
TOKEN=$(curl -s -X POST $BASE/api/auth/register -H 'Content-Type: application/json' \
  -d '{"email":"me@example.com","password":"correct-horse-1"}' | jq -r .access_token)

# Без токена: 401
curl -i $BASE/api/transactions

# Бюджет и транзакции с токеном
curl -i -X POST $BASE/api/budgets -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -d '{"category":"еда","limit":5000}'                                     # 201
curl -i -X POST $BASE/api/transactions -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -d '{"amount":-3000,"category":"еда","description":"Продукты","date":"2026-12-01"}'   # 201
curl -i -X POST $BASE/api/transactions -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -d '{"amount":-3000,"category":"еда","date":"2026-12-02"}'               # 409, запись не создана
curl -i -X POST $BASE/api/transactions -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -d '{"amount":0,"category":"еда"}'                                       # 400

# Отчёт
curl -s "$BASE/api/reports/summary?from=2026-12-01&to=2026-12-31" -H "Authorization: Bearer $TOKEN"

# CSV
curl -s "$BASE/api/transactions/export.csv?from=2026-12-01&to=2026-12-31" -H "Authorization: Bearer $TOKEN" -o transactions.csv
curl -s -X POST $BASE/api/transactions/import -H "Authorization: Bearer $TOKEN" -H 'Content-Type: text/csv' \
  --data-binary @examples/transactions-import.csv
# {"accepted":4,"rejected":2,"errors":[{"index":5,"error":"invalid amount \"abc\""},{"index":6,"error":"budget exceeded"}]}
```

Отчёт возвращает по каждой категории итог, расходы, лимит и процент его использования, а в конце общие доходы, расходы и баланс. Процент равен расходам за период, делённым на лимит. У категории без бюджета лимита и процента нет.

```json
{"from":"2026-12-01","to":"2026-12-31","income":150000,"expenses":5939.9,"balance":144060.1,
 "categories":[{"category":"еда","total":-3939.9,"expenses":3939.9,"budget_limit":5000,"budget_used_percent":78.8}]}
```

### Формат CSV

Заголовок: `date,amount,category,description`. Столбцы можно переставлять, названия можно писать по-русски (`дата, сумма, категория, описание`). Разделитель `,` или `;`. Дата `ГГГГ-ММ-ДД` или `ДД.ММ.ГГГГ`. В сумме допустима запятая. Файл не больше 1 МиБ и 5000 строк.

В ответе на импорт `errors[].index` показывает номер строки файла (заголовок считается первой строкой). Верные строки сохраняются, остальные попадают в список ошибок. При экспорте значения, которые начинаются с `=`, `+`, `@`, табуляции или возврата каретки, получают в начале апостроф. Так Excel и Google Таблицы не примут их за формулу.

## JWT

- Пароли лежат в базе только в виде bcrypt-хеша. Длина пароля от 8 до 72 байт. Email приводится к нижнему регистру.
- Токен подписан HS256. В нём `iss=cashapp-auth`, `sub` равен id пользователя, срок жизни задаёт `JWT_TTL` (по умолчанию 24 часа).
- Gateway проверяет подпись, алгоритм, издателя и срок. Токены с `alg=none` отклоняются. После проверки Gateway передаёт id пользователя в Ledger через метаданные gRPC `x-user-id`. Без этого заголовка Ledger отвечает `Unauthenticated`.
- Ledger фильтрует все запросы по пользователю. Чужие транзакции, бюджеты и отчёты не видны. Это проверено тестами и шагом 11 в `make demo`.
- При неверном email и при неверном пароле API отвечает одинаково (401).

## Google Таблица

Шаблон лежит в [google-sheets/template](google-sheets/template/expense-tracker-template.xlsx), скрипт в [Code.gs](google-sheets/Code.gs). Как подключить, написано в [google-sheets/README.md](google-sheets/README.md). В меню «Траты» есть вход и регистрация, отправка транзакций, сохранение бюджетов, загрузка отчёта на лист и выгрузка CSV.

## Демонстрация

`make demo` (или `BASE_URL=https://api.example.com ./scripts/demo.sh`) выполняет сценарий:

1. регистрируется;
2. проверяет, что без токена API отвечает 401;
3. задаёт бюджеты и добавляет транзакции;
4. добавляет транзакцию сверх лимита и получает 409;
5. дважды запрашивает отчёт (первый раз кеш пуст, второй раз ответ берётся из кеша);
6. выгружает и загружает CSV с двумя плохими строками;
7. запрашивает итоговый отчёт;
8. проверяет, что второй пользователь не видит чужих данных.

Полный вывод записан в [docs/DEMO.md](docs/DEMO.md).

## Redis

Ledger кеширует в Redis результаты отчёта и списки бюджетов с TTL 30 секунд. Клиент `go-redis`, код в [ledger/internal/cache](ledger/internal/cache/cache.go). Gateway про кеш не знает.

Compose поднимает Redis сам. Без Compose его можно запустить так:

```bash
docker run -p 6379:6379 --name cashcraft-redis -d redis:7-alpine
```

Подключение задают `REDIS_ADDR` (по умолчанию `localhost:6379`), `REDIS_DB` (`0`) и `REDIS_PASSWORD` (пусто).

| Что кешируется | Ключ |
|---|---|
| отчёт `GetReportSummary` | `report:summary:v2:u<user>:v<версия>:<from>:<to>` |
| список `ListBudgets` | `budgets:u<user>:g<поколение>` |

В ключах есть id пользователя: с общим ключом один пользователь увидел бы чужие данные.

- Отчёт. Версия данных лежит в PostgreSQL (`report_versions`), и триггеры меняют её в той же транзакции, что и данные. Старый отчёт не вернётся, даже если в момент записи Redis не отвечал.
- Список бюджетов. После `SetBudget` Ledger увеличивает поколение списка (`budgets:u<user>:generation`), и следующий запрос идёт в базу.

Чтобы увидеть miss и hit, дважды запросите один и тот же отчёт или список бюджетов и посмотрите лог:

```bash
docker compose logs ledger | grep -E 'connected to Redis|cache (hit|miss)'
# Ledger: connected to Redis (cache TTL 30s)
# report cache miss: report:summary:v2:u1:v2:2026-12-01:2026-12-31
# report cache hit: report:summary:v2:u1:v2:2026-12-01:2026-12-31
# budget cache miss: budgets:u1:g1
# budget cache hit: budgets:u1:g1
```

Без Redis всё работает: Ledger читает PostgreSQL, на каждый вызов кеша ждёт не больше 200 мс. Правило бюджета всегда проверяется по базе.

Попадания, промахи и ошибки кеша Ledger считает с момента запуска:

```bash
curl http://localhost:9091/metrics
# {"report":{"hit":1,"miss":2,"error":0,"write_errors":0},"budget":{...},"budget_invalidation_errors":0}
```

## Переменные окружения

Makefile и Compose читают `.env`, шаблон лежит в [.env.example](.env.example). Обязательна одна переменная: `JWT_SECRET`.

| Переменная | По умолчанию | Где используется | Что задаёт |
|---|---|---|---|
| `JWT_SECRET` | нет | Auth, Gateway | ключ подписи JWT, минимум 32 символа (`openssl rand -hex 32`) |
| `JWT_TTL` | `24h` | Auth | срок жизни токена |
| `POSTGRES_USER`, `POSTGRES_PASSWORD`, `POSTGRES_DB` | `postgres`, `postgres`, `cashapp` | Compose | доступ к базе. На сервере смените пароль |
| `POSTGRES_PORT` | `5432` | Compose | порт базы на хосте (только 127.0.0.1) |
| `DATABASE_URL` | `postgres://postgres:postgres@localhost:5432/cashapp?sslmode=disable` | Makefile, запуск на хосте | строка подключения для миграций, `go run` и тестов. Контейнеры собирают её сами из `POSTGRES_*` |
| `REDIS_ADDR`, `REDIS_DB`, `REDIS_PASSWORD` | `localhost:6379`, `0`, пусто | Ledger на хосте | кеш отчётов и бюджетов. В Compose адрес всегда `redis:6379` |
| `LEDGER_METRICS_PORT`, `LEDGER_METRICS_HOST_PORT` | `9091` | Ledger, Compose | порт `GET /metrics` на хосте при `go run` и в Compose |
| `LEDGER_GRPC_PORT`, `LEDGER_ADDR` | `50051`, `ledger:50051` | Ledger, Gateway | порт gRPC-сервера и адрес для клиента |
| `AUTH_GRPC_PORT`, `AUTH_ADDR` | `50052`, `auth:50052` | Auth, Gateway | то же для Auth |
| `GATEWAY_PORT` | `8080` | Compose | порт Gateway на хосте |
| `GATEWAY_BIND` | `127.0.0.1` | Compose | интерфейс для порта. `0.0.0.0` открывает его всем |
| `GATEWAY_REQUEST_TIMEOUT` | `2s` | Gateway | таймаут запроса к `/api/*` и дедлайн gRPC-вызова |
| `GATEWAY_IMPORT_TIMEOUT` | `30s` | Gateway | таймаут импорта CSV |
| `PUBLIC_HOST` | `localhost` | Caddy | домен для HTTPS (профиль `public`) |
| `SHUTDOWN_TIMEOUT` | `10s` | все сервисы | сколько ждать завершения запросов после SIGTERM |

Go `.env` не читает, его загружают Makefile и Compose. Без `make` загрузите файл так: `set -a; . ./.env; set +a`.

## Makefile

`make help` покажет все цели. Основные:

| Цель | Что делает |
|---|---|
| `make env` | создаёт `.env` со случайным `JWT_SECRET` |
| `make compose-up`, `make compose-down` | запускает стенд (сборка, миграции, ожидание `/ready`) и останавливает его |
| `make demo` | запускает сценарий |
| `make logs`, `make compose-ps` | показывает логи и состояние контейнеров |
| `make test`, `make vet` | запускает `go test` и `go vet` в трёх модулях |
| `make cover` | запускает тесты с `-race` и пишет `cover.out` и `cover.html` в каждый модуль |
| `make migrate-up`, `migrate-down`, `migrate-status` | управляет миграциями Ledger и Auth на хосте (в Compose это делает `migrate`) |
| `make proto`, `make proto-tools` | генерирует gRPC-код и ставит плагины |
| `make build`, `make run-ledger`, `make run-auth`, `make run-gateway` | собирает и запускает сервисы без Docker |

## Миграции и данные

Миграции Goose лежат в `ledger/migrations` (бюджеты, транзакции, привязка к пользователю) и `auth/migrations` (пользователи). Auth ведёт свою таблицу версий `auth_goose_db_version`, чтобы истории миграций не смешивались. Бюджет уникален по паре «пользователь, категория», поэтому повторный запрос с той же категорией обновляет лимит. Данные лежат в томе `postgres-data`. Они переживают `docker compose restart` и `down`, удаляет их только `down -v`. Что данные сохраняются после перезапуска, проверяет CI.

## Тесты

```bash
make test       # тесты без базы
docker compose exec -T db createdb -U postgres cashapp_test
export TEST_DATABASE_URL='postgres://postgres:postgres@localhost:5432/cashapp_test?sslmode=disable' REDIS_DB=15
goose -dir ledger/migrations postgres "$TEST_DATABASE_URL" up
goose -table auth_goose_db_version -dir auth/migrations postgres "$TEST_DATABASE_URL" up
make cover      # тесты с -race и cover.out
```

Тесты с базой чистят таблицы, поэтому запускайте их только на отдельной базе `cashapp_test`.

- Ledger: табличные тесты домена и сервиса, тесты gRPC-сервера через `bufconn`, тесты с PostgreSQL и Redis (изоляция пользователей, кеш, CSV, пакетный импорт).
- Auth: домен, bcrypt, токены, сервис, gRPC-сервер, репозиторий.
- Gateway: HTTP-обработчики на подменном gRPC-клиенте. Проверяют таблицу «gRPC-код в HTTP-статус», защиту всех эндпоинтов (нет токена, чужой секрет, истёкший токен, `alg=none`, чужой издатель), регистрацию, вход и CSV.
- Покрытие: gateway/api 94%, ledger/grpcserver 96%, ledger/service 80%, ledger/domain 86%, пакеты Auth от 75 до 100%.
- CI на GitHub Actions: `test.yml` запускает vet, сборку, миграции (вверх, вниз, вверх) и тесты с `-race`, сохраняет `cover.out` по каждому модулю. `docker.yml` собирает образы, поднимает Compose, прогоняет smoke-проверку с JWT, сценарий demo и скрипт таблицы, затем перезапускает базу и проверяет, что данные на месте.

## gRPC

Сервис `LedgerService`: `AddTransaction`, `ListTransactions`, `SetBudget`, `ListBudgets`, `GetReportSummary`, `ImportTransactions`, `ExportTransactionsCSV`, `ImportTransactionsCSV`. Сервис `AuthService`: `Register`, `Login`. Код генерирует `make proto` (после `make proto-tools`) в `ledger/`, `auth/` и `gateway/`, поэтому модули не зависят друг от друга.

| Ситуация | gRPC | HTTP |
|---|---|---|
| неверные данные | `InvalidArgument` | 400 |
| превышен бюджет | `FailedPrecondition` (или `Aborted`) | 409 `budget exceeded` |
| нет токена, неверный токен или пароль | `Unauthenticated` | 401 |
| email занят | `AlreadyExists` | 409 |
| таймаут или отмена | `DeadlineExceeded`, `Canceled` | 504 |
| Auth недоступен при входе или регистрации | `Unavailable` | 503 |
| всё остальное | `Internal` | 500 |

Получив SIGTERM, сервис перестаёт принимать запросы, ждёт текущие (не дольше `SHUTDOWN_TIMEOUT`) и закрывает базу и Redis. `/ready` в это время отвечает 503.

## Структура репозитория

```
gateway/        HTTP, JWT, Swagger, gRPC-клиенты
ledger/         gRPC-сервер, домен, сервис, PostgreSQL, Redis, миграции
auth/           gRPC-сервер, пользователи, JWT, миграции
proto/          контракты ledger/v1 и auth/v1
google-sheets/  Code.gs, манифест, шаблон таблицы, тест скрипта
deploy/         контейнер миграций, Caddyfile
scripts/        demo.sh, docker-smoke.py, wait-ready.sh
examples/       пример CSV для импорта
docs/           DEMO.md, bulk-import.md
```

## Чего в проекте нет

- Ограничения числа попыток входа и подтверждения email. На публичном сервере поставьте перед Gateway ограничитель запросов.
- Отзыва токенов. Токен действует до конца срока. Если секрет утёк, замените `JWT_SECRET`, и все выданные токены перестанут работать.
- Помесячных бюджетов. Лимит считается по всем расходам категории, а процент в отчёте только по выбранному периоду.
