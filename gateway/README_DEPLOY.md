# Развёртывание стенда на виртуальной машине

Стенд: db (PostgreSQL) + redis + ledger (gRPC) + gateway (HTTP) через Docker Compose.

Минимум для ВМ: Linux (Ubuntu 22.04+), 2 vCPU, 2 ГБ RAM, 1 публичный IP. Во внешний мир открыт только порт 8080 Gateway; PostgreSQL, Redis и gRPC-порт Ledger наружу не публикуются.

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

## 3. Make и Go (нужны только для `make migrate-up`)

Makefile запускает Goose через `go run`, поэтому на ВМ нужен Go 1.24+ (пакет `golang-go` в Ubuntu 22.04 слишком старый).

```bash
apt -y install make git
curl -fsSL https://go.dev/dl/go1.24.5.linux-amd64.tar.gz | tar -C /usr/local -xz
echo 'export PATH=$PATH:/usr/local/go/bin' >> ~/.profile && source ~/.profile
go version
```

## 4. Репозиторий и окружение

```bash
git clone https://github.com/DITLEKS/GO_Project.git cashapp && cd cashapp
cp .env.example .env
```

Отредактируйте `.env` (например, `nano .env`):

- `POSTGRES_PASSWORD` — свой пароль, и тот же пароль внутри `DATABASE_URL`;
- `GATEWAY_BIND=0.0.0.0` — иначе порт 8080 слушает только localhost ВМ;
- `LEDGER_ADDR=ledger:50051` — адрес Ledger внутри сети Compose (значение из шаблона).

## 5. Фаервол (если включён UFW)

```bash
ufw allow 22/tcp
ufw allow 8080/tcp
ufw status
```

Откройте порт 8080 и в панели провайдера (security group), если она есть.

## 6. Миграции

`make migrate-up` сам поднимает контейнер db, дожидается его готовности и применяет миграции Goose через `DATABASE_URL` из `.env`. Порт БД проброшен на 127.0.0.1 ВМ, наружу он не виден.

```bash
make migrate-up
```

## 7. Запуск сервисов

```bash
make compose-up
docker compose ps
make logs
```

Одна команда `make compose-up` собирает образы и запускает db, redis, ledger и gateway. Ожидаемые строки в логах: `Ledger gRPC server listening on 0.0.0.0:50051` и `Gateway: connected to Ledger at LEDGER_ADDR=ledger:50051`.

## 8. Проверка снаружи

С вашего компьютера:

```bash
curl http://<VM_IP>:8080/ping
curl http://<VM_IP>:8080/ready
curl http://<VM_IP>:8080/api/transactions
```

## Обновление и остановка

```bash
git pull
make compose-up        # пересоберёт образы и перезапустит изменённые сервисы
make compose-down      # остановка; данные остаются в томе postgres-data
```
