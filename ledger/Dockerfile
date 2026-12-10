# syntax=docker/dockerfile:1
FROM golang:1.24-alpine AS builder
WORKDIR /src/ledger
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/ledger ./cmd/server

FROM alpine:3.22 AS runner
RUN apk add --no-cache ca-certificates     && addgroup -S -g 10001 app     && adduser -S -D -H -u 10001 -G app app
WORKDIR /app
COPY --from=builder /out/ledger /app/ledger
USER app:app
EXPOSE 50051 9091
ENTRYPOINT ["/app/ledger"]
