#!/usr/bin/env bash
# End-to-end demo of the expense analytics API: the same calls the Google Sheet makes.
#
#   ./scripts/demo.sh                      # against http://localhost:8080
#   BASE_URL=https://api.example.com ./scripts/demo.sh
#
# Needs: bash, curl. jq is used for pretty printing when it is installed.
# The demo registers a new user for each run (set DEMO_EMAIL to re-use one) and uses the categories
# demo-food, demo-transport and demo-salary.
set -euo pipefail

BASE_URL="${BASE_URL:-http://localhost:8080}"
DEMO_EMAIL="${DEMO_EMAIL:-demo-$(date +%s)@example.com}"   # a new user per run keeps the budget numbers below exact
DEMO_PASSWORD="${DEMO_PASSWORD:-demo-password-1}"
MONTH="${DEMO_MONTH:-$(date +%Y-%m)}"
HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"

# Colors only when printing to a terminal (so that the output can be saved to a file).
if [ -t 1 ]; then JQ_COLOR="-C"; BOLD='\033[1m'; RESET='\033[0m'; else JQ_COLOR="-M"; BOLD=''; RESET=''; fi
pretty() { if command -v jq >/dev/null 2>&1; then jq $JQ_COLOR . 2>/dev/null || cat; else cat; fi; }
step()   { printf "\n${BOLD}== %s${RESET}\n" "$*"; }

# call METHOD PATH [curl args...]: prints the status line and the body, stores the body in $BODY and status in $CODE.
call() {
  local method="$1" path="$2"; shift 2
  local out
  out="$(curl -sS -o /tmp/demo-body.$$ -w '%{http_code}' -X "$method" "$BASE_URL$path" "$@")"
  CODE="$out"; BODY="$(cat /tmp/demo-body.$$)"; rm -f /tmp/demo-body.$$
  printf '%s %s -> HTTP %s\n' "$method" "$path" "$CODE"
}
json()   { call "$1" "$2" -H 'Content-Type: application/json' ${TOKEN:+-H "Authorization: Bearer $TOKEN"} ${3:+-d "$3"}; printf '%s\n' "$BODY" | pretty; }
expect() { [ "$CODE" = "$1" ] || { echo "FAILED: expected HTTP $1, got $CODE"; exit 1; }; }
field()  { printf '%s' "$BODY" | sed -n "s/.*\"$1\":\"\([^\"]*\)\".*/\1/p"; }

step "1. Service is alive and ready"
json GET /ping; expect 200
json GET /ready; expect 200

step "2. Register (or log in when the user already exists)"
TOKEN=""
json POST /api/auth/register "{\"email\":\"$DEMO_EMAIL\",\"password\":\"$DEMO_PASSWORD\"}"
if [ "$CODE" = "409" ]; then
  json POST /api/auth/login "{\"email\":\"$DEMO_EMAIL\",\"password\":\"$DEMO_PASSWORD\"}"; expect 200
else
  expect 201
fi
TOKEN="$(field access_token)"
[ -n "$TOKEN" ] || { echo "no access_token in the response"; exit 1; }
echo "token: ${TOKEN:0:20}..."

step "3. The API refuses requests without a token"
TOKEN_BACKUP="$TOKEN"; TOKEN=""
json GET /api/transactions; expect 401
TOKEN="$TOKEN_BACKUP"

step "4. Set budgets (upsert per category)"
json POST /api/budgets '{"category":"demo-food","limit":5000,"period":"month"}'; expect 201
json POST /api/budgets '{"category":"demo-transport","limit":2000,"period":"month"}'; expect 201

step "5. Add transactions (what the sheet sends row by row)"
json POST /api/transactions "{\"amount\":-1200,\"category\":\"demo-food\",\"description\":\"Groceries\",\"date\":\"$MONTH-05\"}"; expect 201
json POST /api/transactions "{\"amount\":-2300,\"category\":\"demo-food\",\"description\":\"Restaurant\",\"date\":\"$MONTH-07\"}"; expect 201
json POST /api/transactions "{\"amount\":-800,\"category\":\"demo-transport\",\"description\":\"Taxi\",\"date\":\"$MONTH-08\"}"; expect 201
json POST /api/transactions "{\"amount\":100000,\"category\":\"demo-salary\",\"description\":\"Salary\",\"date\":\"$MONTH-10\"}"; expect 201

step "6. Budget rule: 1200 + 2300 + 2000 > 5000, so the transaction is rejected (409) and not saved"
json POST /api/transactions "{\"amount\":-2000,\"category\":\"demo-food\",\"description\":\"Too much\",\"date\":\"$MONTH-09\"}"; expect 409

step "7. Report for the month (first call: cache miss; second call: cache hit)"
json GET "/api/reports/summary?from=$MONTH-01&to=$MONTH-28"; expect 200
echo "-- same request again"
json GET "/api/reports/summary?from=$MONTH-01&to=$MONTH-28"; expect 200
echo "The Ledger log shows 'report cache miss' for the first call and 'report cache hit' for the second:"
echo "  docker compose logs ledger | grep 'report cache'"

step "8. CSV export"
call GET "/api/transactions/export.csv?from=$MONTH-01&to=$MONTH-28" -H "Authorization: Bearer $TOKEN"; expect 200
printf '%s\n' "$BODY"

step "9. CSV import with validation (one broken row, one row over the budget)"
call POST /api/transactions/import -H 'Content-Type: text/csv' -H "Authorization: Bearer $TOKEN" --data-binary @"$HERE/../examples/transactions-import.csv"
expect 200; printf '%s\n' "$BODY" | pretty
echo "(Rows that are valid are saved; 'errors[].index' is the line number of the CSV file.)"

step "10. Report after the import (the cache was invalidated by the new data)"
json GET "/api/reports/summary?from=2026-12-01&to=2026-12-31"; expect 200

step "11. Data is private: a second user sees none of it"
json POST /api/auth/register "{\"email\":\"other-$DEMO_EMAIL\",\"password\":\"$DEMO_PASSWORD\"}"; expect 201
TOKEN="$(field access_token)"
json GET /api/transactions; expect 200
[ "$BODY" = "[]" ] || { echo "FAILED: the second user must see an empty list"; exit 1; }

printf '\nDemo finished.\n'
