#!/usr/bin/env bash
# Waits until Gateway answers GET /ready with 200 (Ledger and Auth are up, migrations applied).
#   ./scripts/wait-ready.sh [base-url] [timeout-seconds]
set -euo pipefail
BASE_URL="${1:-http://localhost:8080}"
TIMEOUT="${2:-120}"
for ((i = 0; i < TIMEOUT; i++)); do
  if curl -fsS -o /dev/null "$BASE_URL/ready" 2>/dev/null; then
    echo "ready: $BASE_URL (after ${i}s)"
    exit 0
  fi
  sleep 1
done
echo "not ready after ${TIMEOUT}s: $BASE_URL/ready" >&2
exit 1
