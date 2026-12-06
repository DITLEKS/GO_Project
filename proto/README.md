# Ledger RPC contract

Единый контракт — ledger/v1/ledger.proto. Это подготовительный этап: приложения пока не переключены на gRPC. Текущий код Gateway, Ledger и Compose этим коммитом не меняется.

## Генерация

Из корня в Linux/WSL/Git Bash с работающим Docker:

```bash
make proto
```

Go и protoc на хосте не требуются. Создаются ledger.pb.go и ledger_grpc.pb.go в ledger/ledger/v1 и gateway/ledger/v1. Эти пакеты предназначены для разных процессов: не импортируйте оба в один процесс из-за одинаковых protobuf-имён.

С локальным protoc:

```bash
go install google.golang.org/protobuf/cmd/protoc-gen-go@v1.36.5
go install google.golang.org/grpc/cmd/protoc-gen-go-grpc@v1.5.1
export PATH="$(go env GOPATH)/bin:$PATH"
make proto-local
```

scripts/generate-proto.sh использует paths=source_relative и Mledger/v1/ledger.proto с разным Go import path для каждого модуля. Версии плагинов закреплены, protoc берётся из Alpine; фактические версии выводятся в лог. Побайтовая воспроизводимость образа не гарантируется.

Сгенерированные файлы появятся только после запуска команды и пока не включены в этот коммит. Не коммитьте генерацию отдельно до обновления зависимостей сервисов: текущие go.mod ещё не требуют gRPC/Protobuf.

## Сохранение HTTP-контракта

- Transaction/Budget соответствуют текущим полям домена; даты YYYY-MM-DD. Деньги double сохраняют float64 текущего сервиса, валидация и округление остаются в Ledger.
- Добавлен шестой RPC ImportTransactions: пакет должен обрабатываться существующим пулом воркеров в Ledger. workers=0 означает значение по умолчанию, верхний предел 8, пакет до 1000 элементов. Эти ограничения должен проверить будущий транспорт.
- Bulk сохраняет accepted/rejected/errors и индексы с нуля.
- В отчёте кроме totals сохранены from/to/income/expenses/balance. Общие доходы и расходы нельзя восстановить из totals, когда в одной категории есть операции разных знаков. Gateway должен отсортировать categories по имени.

## Проверка и следующие изменения

Workflow proto.yml генерирует пакеты во временный каталог, компилирует каждый отдельно с grpc v1.70.0 / protobuf v1.36.5 и сохраняет исходники артефактом. Он не меняет репозиторий и не создаёт коммитов. Наличие workflow не означает, что генерация или компиляция уже прошла.

Ещё нужны gRPC-сервер/клиент, зависимости и go.sum, /ready, graceful shutdown, env-конфигурация, остальные цели Makefile, Compose с отдельным Ledger и сквозные тесты. Эта ветка пока не является готовым результатом задания.

Документация генераторов: https://protobuf.dev/reference/go/go-generated/ и https://grpc.io/docs/languages/go/quickstart/ .
