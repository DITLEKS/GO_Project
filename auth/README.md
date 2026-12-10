# Auth

Отдельный Go-модуль и процесс с gRPC-сервером `AuthService` ([proto/auth/v1/auth.proto](../proto/auth/v1/auth.proto)). Gateway вызывает его для `POST /api/auth/register` и `POST /api/auth/login`. Запросов к данным Auth не видит. Пользователей он хранит в таблице `users`. Миграцию `migrations/00001_users.sql` Goose применяет с отдельной таблицей версий `auth_goose_db_version`, так что Ledger и Auth могут жить в одной базе.

## Пакеты

| Пакет | Что внутри |
|---|---|
| `internal/domain` | `User`, нормализация email (обрезает пробелы, переводит в нижний регистр), правила пароля (8–72 байта), ошибки, интерфейс хранилища |
| `internal/hasher` | bcrypt |
| `internal/token` | выпуск JWT: HS256, `iss=cashapp-auth`, `sub` равен id, поля `iat` и `exp`. Секрет не короче 32 символов |
| `internal/service` | регистрация и вход. Если email не найден, сервис всё равно сравнивает пароль с фиктивным хешем, чтобы по времени ответа нельзя было узнать, есть ли такой пользователь |
| `internal/repository/pg` | SQL. Нарушение уникальности email (код 23505) превращается в `ErrEmailTaken` |
| `internal/grpcserver` | перевод ошибок домена в коды gRPC |
| `internal/app` | сборка из переменных окружения |
| `cmd/server` | запуск, gRPC health, остановка по SIGTERM, подкоманда `healthcheck` для Docker |

## Настройки

| Переменная | По умолчанию | Что задаёт |
|---|---|---|
| `DATABASE_URL` | нет | строка подключения к PostgreSQL |
| `JWT_SECRET` | нет | ключ подписи, минимум 32 символа. Тот же, что у Gateway |
| `JWT_TTL` | `24h` | срок жизни токена |
| `AUTH_GRPC_PORT` | `50052` | порт gRPC. Наружу не публикуется |
| `SHUTDOWN_TIMEOUT` | `10s` | сколько ждать завершения вызовов после SIGTERM |

## Ошибки

| Ситуация | gRPC | HTTP через Gateway |
|---|---|---|
| email или пароль не прошли проверку формата | `InvalidArgument` | 400 |
| email уже занят | `AlreadyExists` | 409 |
| неверный email или пароль (ответ один и тот же) | `Unauthenticated` | 401 |
| остальное | `Internal` | 500 |

## Запуск и тесты

```bash
make migrate-up                          # миграции Ledger и Auth
make run-auth                            # нужны база, миграции и JWT_SECRET
cd auth && go test -race -count=1 ./...  # тест репозитория запускается только с TEST_DATABASE_URL
```

## Чего нет

Ограничения числа попыток входа, подтверждения email, сброса пароля, refresh-токенов и отзыва токенов. На публичном сервере поставьте перед Gateway ограничитель запросов (см. [gateway/README_DEPLOY.md](../gateway/README_DEPLOY.md)).
