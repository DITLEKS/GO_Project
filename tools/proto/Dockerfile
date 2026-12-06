FROM golang:1.24-alpine
ARG PROTOBUF_VERSION=v1.36.5
ARG GRPC_PLUGIN_VERSION=v1.5.1
RUN apk add --no-cache protobuf
RUN go install google.golang.org/protobuf/cmd/protoc-gen-go@${PROTOBUF_VERSION}
RUN go install google.golang.org/grpc/cmd/protoc-gen-go-grpc@${GRPC_PLUGIN_VERSION}
WORKDIR /workspace
ENTRYPOINT ["sh", "scripts/generate-proto.sh"]
