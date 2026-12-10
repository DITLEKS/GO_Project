# Project control panel. Everything is configured through .env / environment variables.
#   cp .env.example .env && make migrate-up && make compose-up
SHELL := /bin/bash

# Load .env if present; environment variables passed on the command line still win.
-include .env
export

DATABASE_URL     ?= postgres://postgres:postgres@localhost:5432/cashapp?sslmode=disable
LEDGER_GRPC_PORT ?= 50051
GATEWAY_PORT     ?= 8080
GOOSE_VERSION    ?= v3.24.1
GOOSE_TAGS       := no_clickhouse no_libsql no_mssql no_mysql no_sqlite3 no_vertica no_ydb
# Use an installed goose, otherwise run the pinned version through `go run` (needs Go 1.24+).
GOOSE            := $(or $(shell command -v goose 2>/dev/null),go run -tags='$(GOOSE_TAGS)' github.com/pressly/goose/v3/cmd/goose@$(GOOSE_VERSION))
MIGRATIONS_DIR   := ledger/migrations
BIN_DIR          := bin
MODULES          := ledger gateway

.DEFAULT_GOAL := help
.PHONY: help build test vet proto proto-tools migrate-up migrate-down migrate-status db-up compose-up compose-down compose-ps logs run-ledger run-gateway clean

help: ## Show this help
	@awk 'BEGIN{FS=":.*## "} /^[a-zA-Z_-]+:.*## /{printf "  make %-16s %s\n", $$1, $$2}' $(MAKEFILE_LIST)

build: ## Build bin/ledger and bin/gateway
	mkdir -p $(BIN_DIR)
	cd ledger  && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o ../$(BIN_DIR)/ledger ./cmd/server
	cd gateway && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o ../$(BIN_DIR)/gateway .

test: ## Run go test ./... in every module (set TEST_DATABASE_URL for DB tests)
	@for m in $(MODULES); do echo "== $$m"; (cd $$m && go test -count=1 ./...) || exit 1; done

vet: ## Run go vet ./... in every module
	@for m in $(MODULES); do echo "== $$m"; (cd $$m && go vet ./...) || exit 1; done

proto-tools: ## Install protoc-gen-go and protoc-gen-go-grpc (versions compatible with Go 1.24)
	go install google.golang.org/protobuf/cmd/protoc-gen-go@v1.36.6
	go install google.golang.org/grpc/cmd/protoc-gen-go-grpc@v1.5.1

proto: ## Generate Go code from proto/ledger/v1/ledger.proto into ledger/ and gateway/
	protoc -I ./proto \
		--go_out=./ledger --go_opt=paths=source_relative \
		--go-grpc_out=./ledger --go-grpc_opt=paths=source_relative \
		proto/ledger/v1/ledger.proto
	protoc -I ./proto \
		--go_out=./gateway --go_opt=paths=source_relative \
		--go-grpc_out=./gateway --go-grpc_opt=paths=source_relative \
		proto/ledger/v1/ledger.proto

db-up: ## Start the db container and wait until it is healthy
	docker compose up -d --wait db

migrate-up: db-up ## Apply Goose migrations to DATABASE_URL (.env)
	$(GOOSE) -dir $(MIGRATIONS_DIR) postgres "$(DATABASE_URL)" up

migrate-down: ## Roll back the last Goose migration (drops its table!)
	$(GOOSE) -dir $(MIGRATIONS_DIR) postgres "$(DATABASE_URL)" down

migrate-status: ## Show applied migrations
	$(GOOSE) -dir $(MIGRATIONS_DIR) postgres "$(DATABASE_URL)" status

compose-up: ## Build and start db + redis + ledger + gateway
	docker compose up -d --build --wait --wait-timeout 120

compose-down: ## Stop the stack (data volume is kept; add -v by hand to delete it)
	docker compose down --remove-orphans

compose-ps: ## Show the state of the containers
	docker compose ps

logs: ## Follow logs of gateway, ledger and db
	docker compose logs -f --tail=100 gateway ledger db

run-ledger: ## Run Ledger on the host (needs db + redis + migrations)
	cd ledger && go run ./cmd/server

run-gateway: ## Run Gateway on the host against a Ledger on localhost
	cd gateway && LEDGER_ADDR=localhost:$(LEDGER_GRPC_PORT) GATEWAY_PORT=$(GATEWAY_PORT) go run .

clean: ## Remove built binaries
	rm -rf $(BIN_DIR)
