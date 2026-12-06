#!/bin/sh
set -eu
ROOT=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
cd "$ROOT"
OUTPUT_ROOT=${OUTPUT_ROOT:-$ROOT}
for tool in protoc protoc-gen-go protoc-gen-go-grpc; do
  command -v "$tool" >/dev/null 2>&1 || { echo "Missing tool: $tool" >&2; exit 1; }
done
protoc --version
protoc-gen-go --version
protoc-gen-go-grpc --version
for module in ledger gateway; do
  mkdir -p "$OUTPUT_ROOT/$module"
  package="github.com/DITLEKS/GO_Project/$module/ledger/v1"
  protoc -I ./proto --go_out="$OUTPUT_ROOT/$module" --go_opt=paths=source_relative --go_opt="Mledger/v1/ledger.proto=$package" --go-grpc_out="$OUTPUT_ROOT/$module" --go-grpc_opt=paths=source_relative --go-grpc_opt="Mledger/v1/ledger.proto=$package" proto/ledger/v1/ledger.proto
done
