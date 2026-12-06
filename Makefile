SHELL := /bin/sh
.DEFAULT_GOAL := help
PROTO_IMAGE ?= cashapp-protoc:local
PROTOBUF_VERSION ?= v1.36.5
GRPC_PLUGIN_VERSION ?= v1.5.1
GO ?= go

.PHONY: help proto proto-local proto-tools deps build test
help:
	@echo 'make proto / proto-local: generate both local protobuf packages'
	@echo 'make build / test: generate, resolve dependencies, build or test both modules'
proto-tools:
	docker build --build-arg PROTOBUF_VERSION=$(PROTOBUF_VERSION) --build-arg GRPC_PLUGIN_VERSION=$(GRPC_PLUGIN_VERSION) -t $(PROTO_IMAGE) -f tools/proto/Dockerfile .
proto: proto-tools
	docker run --rm --user "$$(id -u):$$(id -g)" -v "$(CURDIR):/workspace" -w /workspace $(PROTO_IMAGE)
proto-local:
	sh scripts/generate-proto.sh
deps: proto
	@set -e; for module in ledger gateway; do (cd $$module && $(GO) mod tidy); done
build: deps
	mkdir -p bin
	cd ledger && $(GO) build -o ../bin/ledger ./cmd/server
	cd gateway && $(GO) build -o ../bin/gateway .
test: deps
	@set -e; for module in ledger gateway; do (cd $$module && $(GO) test ./...); done
