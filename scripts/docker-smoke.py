#!/usr/bin/env python3
"""HTTP smoke checks against a running Gateway; no third-party packages."""
import argparse
import json
import sys
import urllib.error
import urllib.request
import uuid


def require(condition, message):
    if not condition:
        raise RuntimeError(message)


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--base-url", default="http://localhost:8080")
    parser.add_argument("--category", default=None)
    parser.add_argument("--verify-only", action="store_true")
    args = parser.parse_args()
    if args.verify_only and not args.category:
        parser.error("--verify-only requires --category from the first run")
    category = args.category or "docker-smoke-" + uuid.uuid4().hex

    def request(method, path, body=None, expected=200):
        data = None if body is None else json.dumps(body).encode()
        req = urllib.request.Request(
            args.base_url.rstrip("/") + path, data=data, method=method,
            headers={"Content-Type": "application/json"},
        )
        try:
            with urllib.request.urlopen(req, timeout=15) as response:
                status, raw = response.status, response.read()
        except urllib.error.HTTPError as error:
            status, raw = error.code, error.read()
        require(status == expected, f"{method} {path}: {status}, expected {expected}: {raw!r}")
        return json.loads(raw)

    require(request("GET", "/ping").get("message") == "pong", "ping is not pong")
    require(request("GET", "/ready").get("status") == "ready", "gateway is not ready (Ledger unreachable?)")
    if not args.verify_only:
        request("POST", "/api/budgets", {"category": category, "limit": 100}, 201)
        request("POST", "/api/transactions", {
            "category": category, "amount": -25, "date": "2026-12-01",
            "description": "Docker smoke check",
        }, 201)
        result = request("POST", "/api/transactions/bulk?workers=2", [
            {"category": category, "amount": -10, "date": "2026-12-02"},
            {"category": category, "amount": -15, "date": "2026-12-03"},
        ])
        require(result.get("accepted") == 2 and result.get("rejected") == 0, f"bulk failed: {result}")
        request("POST", "/api/transactions", {
            "category": category, "amount": -60, "date": "2026-12-04",
        }, 409)
    budgets = request("GET", "/api/budgets")
    require(any(b.get("category") == category for b in budgets), "budget not found")
    transactions = [t for t in request("GET", "/api/transactions") if t.get("category") == category]
    require(len(transactions) == 3, f"expected 3 saved transactions, got {len(transactions)}")
    require(abs(sum(float(t["amount"]) for t in transactions) + 50) < 0.001, "wrong saved total")
    report = request("GET", "/api/reports/summary?from=2026-12-01&to=2026-12-31")
    found = [r for r in report.get("categories", []) if r.get("category") == category]
    require(len(found) == 1 and abs(float(found[0]["total"]) + 50) < 0.001, f"wrong report: {found}")
    print(f"OK: all checks passed; category={category}")


if __name__ == "__main__":
    try:
        main()
    except (RuntimeError, ValueError, OSError) as error:
        print(f"FAIL: {error}", file=sys.stderr)
        sys.exit(1)
