# Развёртывание стенда на виртуальной машине

В стенд входят db (PostgreSQL), redis, одноразовый migrate, ledger и auth (gRPC), gateway (HTTP) и, если нужен HTTPS, caddy. Всё запускается через Docker Compose.

Минимум для ВМ: Linux (Ubuntu 22.04+), 2 vCPU, 2 ГБ RAM, 1 публичный IP. Наружу выходит только Gateway (порт 8080) или, если включён HTTPS, Caddy (80 и 443). PostgreSQL, Redis и gRPC-порты не публикуются.

## 1. Подключение по SSH

```bash
ssh root@<VM_IP>
```

## 2. Docker и Compose-плагин

Официальный скрипт Docker ставит сам Docker Engine и плагин `docker compose` (пакет `docker-compose-plugin` отсутствует в стандартных репозиториях Ubuntu).

```bash
apt update && apt -y upgrade
curl -fsSL https://get.docker.com | sh
docker compose version
```

Если работаете не под root: `sudo usermod -aG docker $USER`, затем перелогиньтесь.

## 3. Репозиторий и окружение

Go и Goose на сервере не нужны, миграции применяет контейнер `migrate`.

```bash
apt -y install make git openssl
git clone https://github.com/DITLEKS/GO_Project.git cashapp && cd cashapp
make env            # создаст .env со случайным JWT_SECRET
```

Отредактируйте `.env` (например, `nano .env`):

- `POSTGRES_PASSWORD`: задайте свой пароль из букв и цифр, спецсимволы сломают строку подключения.
- `JWT_SECRET`: `make env` уже его заполнил. Не показывайте его никому. Если он утёк, замените значение и перезапустите `auth` и `gateway`.
- Вариант A (HTTP по IP): поставьте `GATEWAY_BIND=0.0.0.0`.
- Вариант B (HTTPS): оставьте `127.0.0.1` и впишите домен в `PUBLIC_HOST`.

## 4. Фаервол (если включён UFW)

```bash
ufw allow 22/tcp
ufw allow 8080/tcp      # вариант A
ufw allow 80/tcp && ufw allow 443/tcp   # вариант B (Caddy)
ufw status
```

Те же порты откройте в панели провайдера, если там есть фаервол.

## 5. Запуск

Вариант A: HTTP на порту 8080.

```bash
make compose-up         # соберёт образы, применит миграции, дождётся /ready
docker compose ps
```

Вариант B: HTTPS на своём домене. Создайте A-запись `api.example.com` с IP сервера и впишите `PUBLIC_HOST=api.example.com` в `.env`. Caddy сам получит сертификат Let's Encrypt и будет его продлевать.

```bash
docker compose --profile public up -d --build
./scripts/wait-ready.sh http://127.0.0.1:8080 180
docker compose logs caddy | tail
```

В логах должны появиться строки: `Ledger gRPC server listening on 0.0.0.0:50051`, `Auth gRPC server listening on [::]:50052`, `Gateway: connected to Ledger at LEDGER_ADDR=ledger:50051`.

## 6. Проверка снаружи

С вашего компьютера (адрес `http://<VM_IP>:8080` или `https://api.example.com`):

```bash
curl https://api.example.com/ping
curl https://api.example.com/ready
curl -i https://api.example.com/api/transactions         # 401: нужен токен
BASE_URL=https://api.example.com ./scripts/demo.sh        # полный сценарий
```

Swagger UI открывается на `https://api.example.com/docs`. Этот же адрес впишите в ячейку `Настройки!B1` Google Таблицы ([google-sheets/README.md](../google-sheets/README.md)).

## Безопасность

- Порты db, redis, счётчиков (9091) и gRPC не открывайте наружу. В Compose они уже закрыты.
- Без HTTPS пароли и токены идут по сети открытым текстом. Для настоящих данных берите вариант B.
- Число попыток входа ничем не ограничено. Поставьте перед Gateway ограничитель запросов, например fail2ban по логам Caddy.
- Резервная копия: `docker compose exec -T db pg_dump -U postgres cashapp > backup.sql`.

## Обновление и остановка

```bash
git pull
make compose-up        # пересоберёт образы, применит новые миграции, перезапустит изменённые сервисы
# с HTTPS: docker compose --profile public up -d --build
make compose-down      # остановка; данные остаются в томе postgres-data
```
