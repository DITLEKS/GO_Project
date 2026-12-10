#!/bin/sh
# Applies both migration sets to $DATABASE_URL. Safe to run on every start (goose skips applied files).
# Auth keeps its own version table so the two services do not share a migration history.
set -eu
: "${DATABASE_URL:?DATABASE_URL is required}"
echo "migrate: ledger"
goose -dir /migrations/ledger postgres "$DATABASE_URL" up
echo "migrate: auth"
goose -table auth_goose_db_version -dir /migrations/auth postgres "$DATABASE_URL" up
echo "migrate: done"
