# Project control panel. Everything is configured through .env / environment variables.
#   make env   &&   make compose-up   &&   make demo
SHELL := /bin/bash

# Load .env if present; environment variables passed on the command line still win.
-include .env
export

DATABASE_URL     ?= postgres://postgres:postgres@localhost:5432/cashapp?sslmode=disable
LEDGER_GRPC_PORT ?= 50051
AUTH_GRPC_PORT   ?= 50052
GATEWAY_PORT     ?= 8080
GOOSE_VERSION    ?= v3.24.1
GOOSE_TAGS       := no_clickhouse no_libsql no_mssql no_mysql no_sqlite3 no_vertica no_ydb
# Use an installed goose, otherwise run the pinned version through `go run` (needs Go 1.24+).
GOOSE            := $(or $(shell command -v goose 2>/dev/null),go run -tags='$(GOOSE_TAGS)' github.com/pressly/goose/v3/cmd/goose@$(GOOSE_VERSION))
LEDGER_MIGRATIONS := ledger/migrations
AUTH_MIGRATIONS   := auth/migrations
# Auth keeps its own goose version table, so both services can share one database.
AUTH_GOOSE_TABLE  := auth_goose_db_version
BIN_DIR          := bin
MODULES          := ledger auth gateway

.DEFAULT_GOAL := help
.PHONY: env help build test vet proto proto-tools migrate-up migrate-down migrate-status db-up cover demo run-auth compose-up compose-down compose-ps logs run-ledger run-gateway clean

help: ## Show this help
	@awk 'BEGIN{FS=":.*## "} /^[a-zA-Z_-]+:.*## /{printf "  make %-16s %s\n", $$1, $$2}' $(MAKEFILE_LIST)

env: ## Create .env from .env.example with a random JWT_SECRET (does nothing if .env exists)
	@if [ -f .env ]; then echo ".env already exists, left unchanged"; else \
	  cp .env.example .env && sed -i "s/^JWT_SECRET=.*/JWT_SECRET=$$(openssl rand -hex 32)/" .env && echo "created .env with a new JWT_SECRET"; fi

build: ## Build bin/ledger, bin/auth and bin/gateway
	mkdir -p $(BIN_DIR)
	cd ledger  && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o ../$(BIN_DIR)/ledger ./cmd/server
	cd auth    && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o ../$(BIN_DIR)/auth ./cmd/server
	cd gateway && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o ../$(BIN_DIR)/gateway .

test: ## Run go test ./... in every module (set TEST_DATABASE_URL for DB tests)
	@for m in $(MODULES); do echo "== $$m"; (cd $$m && go test -count=1 ./...) || exit 1; done

vet: ## Run go vet ./... in every module
	@for m in $(MODULES); do echo "== $$m"; (cd $$m && go vet ./...) || exit 1; done

cover: ## Run tests with the race detector and write <module>/cover.out (+ cover.html)
	@for m in $(MODULES); do echo "== $$m"; (cd $$m && go test -count=1 -race -coverprofile=cover.out $$(go list ./... | grep -Ev '/cmd/|/v1$$') && go tool cover -func=cover.out | tail -n 1 && go tool cover -html=cover.out -o cover.html) || exit 1; done

proto-tools: ## Install protoc-gen-go and protoc-gen-go-grpc (versions compatible with Go 1.24)
	go install google.golang.org/protobuf/cmd/protoc-gen-go@v1.36.6
	go install google.golang.org/grpc/cmd/protoc-gen-go-grpc@v1.5.1

proto: ## Generate Go code from proto/*/v1/*.proto into ledger/, auth/ and gateway/
	protoc -I ./proto --go_out=./ledger --go_opt=paths=source_relative \
		--go-grpc_out=./ledger --go-grpc_opt=paths=source_relative proto/ledger/v1/ledger.proto
	protoc -I ./proto --go_out=./gateway --go_opt=paths=source_relative \
		--go-grpc_out=./gateway --go-grpc_opt=paths=source_relative proto/ledger/v1/ledger.proto proto/auth/v1/auth.proto
	protoc -I ./proto --go_out=./auth --go_opt=paths=source_relative \
		--go-grpc_out=./auth --go-grpc_opt=paths=source_relative proto/auth/v1/auth.proto

db-up: ## Start the db container and wait until it is healthy
	docker compose up -d --wait db

migrate-up: db-up ## Apply Goose migrations of Ledger and Auth to DATABASE_URL (.env)
	$(GOOSE) -dir $(LEDGER_MIGRATIONS) postgres "$(DATABASE_URL)" up
	$(GOOSE) -table $(AUTH_GOOSE_TABLE) -dir $(AUTH_MIGRATIONS) postgres "$(DATABASE_URL)" up

migrate-down: ## Roll back the last Goose migration of Ledger and of Auth (drops data of that migration!)
	$(GOOSE) -dir $(LEDGER_MIGRATIONS) postgres "$(DATABASE_URL)" down
	$(GOOSE) -table $(AUTH_GOOSE_TABLE) -dir $(AUTH_MIGRATIONS) postgres "$(DATABASE_URL)" down

migrate-status: ## Show applied migrations of Ledger and Auth
	$(GOOSE) -dir $(LEDGER_MIGRATIONS) postgres "$(DATABASE_URL)" status
	$(GOOSE) -table $(AUTH_GOOSE_TABLE) -dir $(AUTH_MIGRATIONS) postgres "$(DATABASE_URL)" status

compose-up: ## Build and start everything (migrations run automatically), wait for /ready
	docker compose up -d --build
	./scripts/wait-ready.sh http://localhost:$(GATEWAY_PORT) 180

compose-down: ## Stop the stack (data volume is kept; add -v by hand to delete it)
	docker compose down --remove-orphans

compose-ps: ## Show the state of the containers
	docker compose ps

logs: ## Follow logs of gateway, ledger, auth and db
	docker compose logs -f --tail=100 gateway ledger auth db

demo: ## Run the demo scenario against http://localhost:$(GATEWAY_PORT)
	BASE_URL=http://localhost:$(GATEWAY_PORT) ./scripts/demo.sh

run-ledger: ## Run Ledger on the host (needs db + redis + migrations)
	cd ledger && go run ./cmd/server

run-auth: ## Run Auth on the host (needs db + migrations + JWT_SECRET)
	cd auth && go run ./cmd/server

run-gateway: ## Run Gateway on the host against Ledger and Auth on localhost (needs JWT_SECRET)
	cd gateway && LEDGER_ADDR=localhost:$(LEDGER_GRPC_PORT) AUTH_ADDR=localhost:$(AUTH_GRPC_PORT) GATEWAY_PORT=$(GATEWAY_PORT) go run .

clean: ## Remove built binaries
	rm -rf $(BIN_DIR) */cover.out */cover.html
