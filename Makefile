SHELL := /bin/sh
.DEFAULT_GOAL := help
PROTO_IMAGE ?= cashapp-protoc:local
PROTOBUF_VERSION ?= v1.36.5
GRPC_PLUGIN_VERSION ?= v1.5.1

.PHONY: help proto proto-local proto-tools
help:
	@echo 'make proto       Generate Go protobuf/gRPC packages using Docker'
	@echo 'make proto-local Generate using locally installed protoc and plugins'

proto-tools:
	docker build --build-arg PROTOBUF_VERSION=$(PROTOBUF_VERSION) --build-arg GRPC_PLUGIN_VERSION=$(GRPC_PLUGIN_VERSION) -t $(PROTO_IMAGE) -f tools/proto/Dockerfile .

proto: proto-tools
	docker run --rm --user "$$(id -u):$$(id -g)" -v "$(CURDIR):/workspace" -w /workspace $(PROTO_IMAGE)

proto-local:
	sh scripts/generate-proto.sh
