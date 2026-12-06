# syntax=docker/dockerfile:1
FROM golang:1.24-alpine AS builder
WORKDIR /src/gateway
COPY go.mod go.sum ./
COPY --from=ledger_src /go.mod /go.sum /src/ledger/
RUN go mod download
COPY . .
COPY --from=ledger_src / /src/ledger/
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/gateway .

FROM alpine:3.22 AS runner
RUN apk add --no-cache ca-certificates     && addgroup -S -g 10001 app     && adduser -S -D -H -u 10001 -G app app
WORKDIR /app
COPY --from=builder /out/gateway /app/gateway
USER app:app
EXPOSE 8080
ENTRYPOINT ["/app/gateway"]
