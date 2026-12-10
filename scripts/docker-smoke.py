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
    parser.add_argument("--email", default=None, help="user created by the first run (needed for --verify-only)")
    parser.add_argument("--password", default="smoke-password-123")
    parser.add_argument("--verify-only", action="store_true")
    args = parser.parse_args()
    if args.verify_only and not (args.category and args.email):
        parser.error("--verify-only requires --category and --email from the first run")
    category = args.category or "docker-smoke-" + uuid.uuid4().hex
    email = args.email or f"smoke-{uuid.uuid4().hex[:12]}@example.com"
    token = None

    def request(method, path, body=None, expected=200, auth=True, text=False):
        data = None if body is None else json.dumps(body).encode()
        headers = {"Content-Type": "application/json"}
        if auth and token:
            headers["Authorization"] = "Bearer " + token
        req = urllib.request.Request(
            args.base_url.rstrip("/") + path, data=data, method=method, headers=headers,
        )
        try:
            with urllib.request.urlopen(req, timeout=15) as response:
                status, raw = response.status, response.read()
        except urllib.error.HTTPError as error:
            status, raw = error.code, error.read()
        require(status == expected, f"{method} {path}: {status}, expected {expected}: {raw!r}")
        return raw.decode() if text else json.loads(raw)

    require(request("GET", "/ping").get("message") == "pong", "ping is not pong")
    require(request("GET", "/ready").get("status") == "ready", "gateway is not ready (Ledger unreachable?)")

    # Every /api call needs a token; only /ping, /ready, /docs and /api/auth/* are public.
    request("GET", "/api/transactions", expected=401, auth=False)
    if args.verify_only:
        token = request("POST", "/api/auth/login", {"email": email, "password": args.password}, 200, auth=False)["access_token"]
    else:
        token = request("POST", "/api/auth/register", {"email": email, "password": args.password}, 201, auth=False)["access_token"]
        request("POST", "/api/auth/register", {"email": email, "password": args.password}, 409, auth=False)
        request("POST", "/api/auth/login", {"email": email, "password": "wrong-password-1"}, 401, auth=False)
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
    exported = request("GET", "/api/transactions/export.csv?from=2026-12-01&to=2026-12-31", text=True)
    require(category in exported, "CSV export does not contain the smoke transactions")
    if not args.verify_only:
        # Data is private: a second user must not see it.
        other = request("POST", "/api/auth/register", {"email": "other-" + email, "password": args.password}, 201, auth=False)
        token = other["access_token"]
        require(request("GET", "/api/transactions") == [], "another user can see foreign transactions")
    print(f"OK: all checks passed; category={category} email={email}")


if __name__ == "__main__":
    try:
        main()
    except (RuntimeError, ValueError, OSError) as error:
        print(f"FAIL: {error}", file=sys.stderr)
        sys.exit(1)
