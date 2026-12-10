# syntax=docker/dockerfile:1
# One-shot job: applies the Goose migrations of Ledger and Auth, then exits.
# Build context is the repository root (see docker-compose.yml).
FROM golang:1.24-alpine AS goose
RUN go install -tags='no_clickhouse no_libsql no_mssql no_mysql no_sqlite3 no_vertica no_ydb' \
    github.com/pressly/goose/v3/cmd/goose@v3.24.1

FROM alpine:3.22
RUN apk add --no-cache ca-certificates
COPY --from=goose /go/bin/goose /usr/local/bin/goose
COPY ledger/migrations /migrations/ledger
COPY auth/migrations /migrations/auth
COPY deploy/migrate/run.sh /run.sh
ENTRYPOINT ["/bin/sh", "/run.sh"]
