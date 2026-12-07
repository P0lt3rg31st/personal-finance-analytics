#!/usr/bin/env python3
"""Exercise Gateway, Auth, Ledger, PostgreSQL and Redis in an isolated Compose project."""

import argparse
import base64
import csv
from concurrent.futures import ThreadPoolExecutor
import datetime
import http.client
import io
import json
import os
from pathlib import Path
import re
import secrets
import signal
import subprocess
import sys
import tempfile
import threading
import time
import uuid


ROOT = Path(__file__).resolve().parents[1]
MAX_MINOR = 2**63 - 1
CSV_COLUMNS = ["amount_minor", "category", "description", "date"]
CSV_HEADER = (",".join(CSV_COLUMNS) + "\n").encode()
CSV_FILE_LIMIT = 1 << 20
CSV_RECORD_LIMIT = 1000
JWT_PATTERN = re.compile(r"eyJ[\w-]+\.[\w-]+\.[\w-]+")


class TestFailure(Exception):
    pass


def require(condition, message):
    if not condition:
        raise TestFailure(message)


class Stack:
    def __init__(self, directory):
        self.project = "finance-e2e-" + secrets.token_hex(8)
        config = {
            "GATEWAY_PORT": "0",
            "POSTGRES_DB": "finance_e2e",
            "POSTGRES_USER": "finance_e2e",
            "POSTGRES_PASSWORD": secrets.token_hex(24),
            "JWT_SECRET": secrets.token_hex(32),
            "JWT_TTL": "1h",
            "REDIS_ADDR": "redis:6379",
            "REPORT_CACHE_TTL": "10s",
        }
        self.password = secrets.token_hex(16)
        self.sensitive = [config["JWT_SECRET"], config["POSTGRES_PASSWORD"], self.password]
        self.env = {
            key: value
            for key, value in os.environ.items()
            if not key.startswith("COMPOSE_") and key not in config
        }
        env_file = Path(directory) / "compose.env"
        with env_file.open("x") as stream:
            stream.write("".join(f"{key}={value}\n" for key, value in config.items()))
        env_file.chmod(0o600)
        self.command = [
            "docker", "compose", "--project-name", self.project,
            "--project-directory", str(ROOT), "--file", str(ROOT / "compose.yaml"),
            "--env-file", str(env_file),
        ]

    def redact(self, output):
        for value in self.sensitive:
            output = output.replace(value, "[redacted]")
        return JWT_PATTERN.sub("[redacted JWT]", output)

    def compose(self, *args, timeout=180, env=None):
        try:
            result = subprocess.run(
                [*self.command, *args], env={**self.env, **(env or {})}, cwd=ROOT,
                stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True,
                errors="replace", timeout=timeout, check=False,
            )
        except subprocess.TimeoutExpired as error:
            output = (error.stdout or b"").decode(errors="replace")
            raise TestFailure(f"Compose {args[0]} timed out\n{self.redact(output)}") from None
        if result.returncode:
            raise TestFailure(f"Compose {args[0]} failed ({result.returncode})\n"
                              + self.redact(result.stdout))
        return result.stdout

    def validate_config(self):
        config = json.loads(self.compose("config", "--format", "json"))
        services = config["services"]
        published = {name for name, service in services.items() if service.get("ports")}
        require(published == {"gateway"}, "only Gateway should publish a port")
        ports = services["gateway"]["ports"]
        require(len(ports) == 1 and ports[0]["host_ip"] == "127.0.0.1"
                and str(ports[0]["published"]) == "0", "expected a dynamic loopback port")
        volumes = config["volumes"]
        require("postgres_data" in volumes and all(
            not volume.get("external") and volume["name"] == f"{self.project}_{key}"
            for key, volume in volumes.items()
        ), "expected volumes scoped to the test project")

    def gateway_port(self):
        address = self.compose("port", "gateway", "8080").strip()
        match = re.fullmatch(r"127\.0\.0\.1:([1-9][0-9]*)", address)
        require(match and int(match[1]) <= 65535, "Compose did not allocate a loopback Gateway port")
        return int(match[1])

    def check_secret_logs(self):
        output = self.compose("logs", "--no-color")
        require(output == self.redact(output), "a test credential or JWT appeared in service logs")

    def diagnostics(self):
        for args in (("ps", "-a"), ("logs", "--no-color", "--tail", "100")):
            try:
                print(self.redact(self.compose(*args, timeout=20)), file=sys.stderr)
            except TestFailure as error:
                print(error, file=sys.stderr)


class API:
    def __init__(self, port, stack):
        self.port = port
        self.stack = stack

    def request(self, method, path, status, *, token=None, body=None, headers=None,
                error_code=None, media="application/json"):
        label = f"{method} {path.split('?')[0]} expected {status}"
        if error_code:
            label += f"/{error_code}"
        request_headers = dict(headers or {})
        if token is not None:
            request_headers["Authorization"] = "Bearer " + token
        if isinstance(body, dict):
            body = json.dumps(body, ensure_ascii=False).encode("utf-8")
        if body is not None:
            request_headers.setdefault("Content-Type", "application/json")
        connection = http.client.HTTPConnection("127.0.0.1", self.port, timeout=10)
        try:
            connection.request(method, path, body=body, headers=request_headers)
            response = connection.getresponse()
            allowed = status if isinstance(status, tuple) else (status,)
            require(response.status in allowed, f"{label}, got HTTP {response.status}")
            if response.status < 400:
                error_code = None
            require(response.headers.get_content_type() == media, f"{label}: wrong Content-Type")
            if error_code == "UNAUTHENTICATED":
                require(response.getheader("WWW-Authenticate") == "Bearer",
                        f"{label}: missing Bearer challenge")
            if path == "/api/auth/login" and status == 200:
                require(response.getheader("Cache-Control") == "no-store",
                        f"{label}: missing no-store")
            if media == "text/csv":
                require(response.headers.get_content_charset() == "utf-8"
                        and response.getheader("Content-Disposition") == 'attachment; filename="transactions.csv"'
                        and response.getheader("Cache-Control") == "no-store",
                        f"{label}: invalid CSV download headers")
            raw = response.read()
        except (OSError, http.client.HTTPException) as error:
            raise TestFailure(f"{label}: {type(error).__name__}") from None
        finally:
            connection.close()
        if media == "text/csv":
            try:
                return list(csv.reader(io.StringIO(raw.decode("utf-8"), newline=""), strict=True))
            except (ValueError, csv.Error):
                raise TestFailure(f"{label}: invalid UTF-8 CSV") from None
        if media == "text/plain":
            require(raw == b"pong\n", f"{label}: wrong ping body")
            return None
        try:
            payload = json.loads(raw)
        except (ValueError, UnicodeError):
            raise TestFailure(f"{label}: invalid JSON response") from None
        require(isinstance(payload, dict), f"{label}: expected JSON object")
        if error_code:
            error = payload.get("error")
            require(set(payload) == {"error"} and isinstance(error, dict)
                    and error.get("code") == error_code
                    and isinstance(error.get("message"), str) and error["message"].strip(),
                    f"{label}: wrong error payload")
        return payload

    def register(self, email):
        result = self.request("POST", "/api/auth/register", 201,
                              body={"email": email, "password": self.stack.password})
        user = result.get("user_id")
        require(set(result) == {"user_id", "email"} and isinstance(user, str)
                and re.fullmatch(r"[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}", user)
                and uuid.UUID(user).int != 0 and result["email"] == email.strip().lower(),
                "registration returned an unexpected account")
        return user

    def login(self, email):
        result = self.request("POST", "/api/auth/login", 200,
                              body={"email": email, "password": self.stack.password})
        token = result.get("access_token")
        require(set(result) == {"access_token"} and isinstance(token, str)
                and JWT_PATTERN.fullmatch(token), "login did not return a JWT")
        self.stack.sensitive.append(token)
        return token

    def identity(self, token, user, spoof=None):
        query = f"?user_id={spoof}" if spoof else ""
        headers = {"X-User-ID": spoof} if spoof else {}
        result = self.request("GET", "/api/auth/me" + query, 200, token=token, headers=headers)
        require(result == {"user_id": user}, "unexpected authenticated identity")

    def save_budget(self, token, status, category, limit):
        result = self.request("POST", "/api/budgets", status, token=token,
                              body={"category": category, "limit_minor": limit})
        require(set(result) == {"category", "limit_minor", "created_at", "updated_at"}
                and result["category"] == category.strip().lower()
                and type(result["limit_minor"]) is int and result["limit_minor"] == limit,
                "unexpected saved category or amount")
        try:
            created = datetime.datetime.fromisoformat(result["created_at"])
            updated = datetime.datetime.fromisoformat(result["updated_at"])
            require(created.tzinfo and updated.tzinfo and updated >= created,
                    "budget timestamps must include a timezone and be ordered")
        except (TypeError, ValueError):
            raise TestFailure("invalid budget timestamps") from None
        return result

    def budgets(self, token, expected, spoof=None):
        query = f"?user_id={spoof}" if spoof else ""
        headers = {"X-User-ID": spoof} if spoof else {}
        result = self.request("GET", "/api/budgets" + query, 200, token=token, headers=headers)
        rows = result.get("budgets")
        require(isinstance(rows, list) and all(isinstance(row, dict)
                and type(row.get("limit_minor")) is int for row in rows)
                and result == {"budgets": expected}, "unexpected budget list or ownership")

    def transactions(self, token, expected, query="", headers=None):
        require(self.request("GET", "/api/transactions" + query, 200, token=token, headers=headers)
                == {"transactions": expected}, "unexpected transactions or ownership")


def auth_cases(api):
    alice, bob = api.register(" Alice@example.test "), api.register("bob@example.test")
    require(alice != bob, "registered users share the same ID")
    alice_token, bob_token = api.login(" ALICE@example.test "), api.login("bob@example.test")
    api.identity(alice_token, alice, spoof=bob)
    api.identity(bob_token, bob)
    api.request("POST", "/api/auth/register", 409, error_code="EMAIL_TAKEN",
                body={"email": "ALICE@example.test", "password": api.stack.password})
    api.request("POST", "/api/auth/register", 400, error_code="INVALID_EMAIL",
                body={"email": "invalid", "password": api.stack.password})
    wrong_password = api.request(
        "POST", "/api/auth/login", 401, error_code="INVALID_CREDENTIALS",
        body={"email": "alice@example.test", "password": "incorrect-password"},
    )
    unknown_user = api.request(
        "POST", "/api/auth/login", 401, error_code="INVALID_CREDENTIALS",
        body={"email": "missing@example.test", "password": api.stack.password},
    )
    require(wrong_password == unknown_user, "login response reveals whether an account exists")
    api.request("GET", "/api/auth/me", 401, error_code="UNAUTHENTICATED")
    message, signature = alice_token.rsplit(".", 1)
    tampered = message + "." + ("A" if signature[0] != "A" else "B") + signature[1:]
    api.request("GET", "/api/auth/me", 401, error_code="UNAUTHENTICATED", token=tampered)
    print("Auth, invalid credentials, JWT signature and verified identity passed", flush=True)
    return alice, bob, alice_token, bob_token


def budget_cases(api, alice_token, bob_token, bob):
    api.budgets(bob_token, [])
    first = api.save_budget(alice_token, 201, " Food ", 1)
    updated = api.save_budget(alice_token, 200, "fOoD", MAX_MINOR)
    require(first["created_at"] == updated["created_at"], "upsert changed created_at")
    api.budgets(alice_token, [updated], spoof=bob)
    api.budgets(bob_token, [])
    other = api.save_budget(bob_token, 201, "food", 12500)
    api.request("GET", "/api/budgets", 401, error_code="UNAUTHENTICATED")
    api.request("POST", "/api/budgets", 401, error_code="UNAUTHENTICATED",
                body={"category": "food", "limit_minor": 2})
    for body, code in (
        ({"category": "food", "limit_minor": 2, "user_id": bob}, "INVALID_JSON"),
        ({"category": "food", "limit_minor": MAX_MINOR + 1}, "INVALID_JSON"),
        ({"category": "food", "limit_minor": 1.5}, "INVALID_JSON"),
        ({"category": "food", "limit_minor": 0}, "INVALID_LIMIT_MINOR"),
        ({"category": "  ", "limit_minor": 1}, "INVALID_CATEGORY"),
        ('{"category":', "INVALID_JSON"),
    ):
        api.request("POST", "/api/budgets", 400, token=alice_token, body=body, error_code=code)
    api.budgets(alice_token, [updated], spoof=bob)
    api.budgets(bob_token, [other])
    print("Budget create, upsert, int64 limits, invalid input and isolation passed", flush=True)
    return updated, other


def check_transaction_rows(stack, expenses_by_user):
    result = stack.compose(
        "exec", "-T", "postgres", "psql", "-XAt", "-F", "|", "-v", "ON_ERROR_STOP=1",
        "-U", "finance_e2e", "-d", "finance_e2e", "-c",
        "SELECT user_id, id, amount_minor, category, to_char(date, 'YYYY-MM-DD') FROM transactions",
    )
    expected = [
        f"{owner}|{row['id']}|{row['amount_minor']}|{row['category']}|{row['date']}"
        for owner, rows in expenses_by_user.items()
        for row in rows
    ]
    require(sorted(result.splitlines()) == sorted(expected), "unexpected stored transaction rows")


def transaction_cases(api, alice, bob, alice_token, bob_token):
    path = "/api/transactions"

    def create(token, amount, category, date, status=201, **fields):
        return api.request("POST", path, status, token=token,
                           body={"amount_minor": amount, "category": category, "date": date, **fields},
                           error_code="BUDGET_EXCEEDED" if status in (409, (201, 409)) else None)

    def check_expense(row, amount, category, date, description=""):
        require(set(row) == {"id", "amount_minor", "category", "date", "description", "created_at"}
                and isinstance(row["id"], str)
                and re.fullmatch(r"[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}", row["id"])
                and uuid.UUID(row["id"]).int != 0 and type(row["amount_minor"]) is int
                and (row["amount_minor"], row["category"], row["date"], row["description"])
                == (amount, category, date, description)
                and datetime.datetime.fromisoformat(row["created_at"]).tzinfo,
                "unexpected transaction representation")

    for method in ("GET", "POST"):
        api.request(method, path, 401, error_code="UNAUTHENTICATED")
        api.request(method, path, 401, token="invalid", error_code="UNAUTHENTICATED")
    api.transactions(alice_token, [])
    valid = {"amount_minor": 1, "category": "travel", "date": "2024-02-29"}
    for override, code in (
        ({"amount_minor": 0}, "INVALID_AMOUNT_MINOR"),
        ({"amount_minor": -1}, "INVALID_AMOUNT_MINOR"),
        ({"amount_minor": 1.5}, "INVALID_JSON"),
        ({"amount_minor": MAX_MINOR + 1}, "INVALID_JSON"),
        ({"category": " "}, "INVALID_CATEGORY"),
        ({"category": "я" * 101}, "INVALID_CATEGORY"),
        ({"description": "я" * 1001}, "INVALID_DESCRIPTION"),
        ({"date": "2024-2-29"}, "INVALID_DATE"),
        ({"date": "2023-02-29"}, "INVALID_DATE"),
        ({"extra": True}, "INVALID_JSON"),
        ({"user_id": bob}, "INVALID_JSON"),
    ):
        api.request("POST", path, 400, token=alice_token, body={**valid, **override}, error_code=code)
    check_transaction_rows(api.stack, {})

    leap = create(alice_token, 1, " Travel ", "2024-02-29")
    check_expense(leap, 1, "travel", "2024-02-29")
    march = create(alice_token, MAX_MINOR, "TRAVEL", "2024-03-01", description="Поездка")
    check_expense(march, MAX_MINOR, "travel", "2024-03-01", "Поездка")
    foreign = create(bob_token, 1, "Travel", "2024-02-29")
    api.transactions(alice_token, [leap, march], headers={"X-User-ID": bob})
    api.transactions(alice_token, [march], "?from=2024-03-01")
    api.transactions(alice_token, [leap], "?to=2024-02-29")
    api.transactions(alice_token, [leap], "?from=2024-02-29&to=2024-02-29")
    api.transactions(alice_token, [], "?to=2024-02-28")
    api.transactions(bob_token, [foreign])
    for query in ("?from=2024-03-01&to=2024-02-29", "?from=2024-02-30", "?to=", f"?user_id={bob}"):
        api.request("GET", path + query, 400, token=alice_token, error_code="INVALID_PERIOD")

    api.save_budget(alice_token, 201, "monthly", 100)
    january = create(alice_token, 100, "monthly", "2024-01-31")
    february = create(alice_token, 60, "monthly", "2024-02-29")
    create(alice_token, 41, " Monthly ", "2024-02-01", 409)
    older = create(alice_token, 40, "monthly", "2024-02-01")
    create(alice_token, 1, "monthly", "2024-02-29", 409)
    december = create(alice_token, 100, "monthly", "2023-12-31")
    other_monthly = create(bob_token, 101, "monthly", "2024-02-29")
    monthly = api.save_budget(alice_token, 200, "monthly", 99)
    create(alice_token, 1, "monthly", "2024-02-29", 409)
    unordered = api.request("GET", path + "?from=2024-02-29&to=2024-02-29", 200, token=alice_token)
    require(sorted(row["id"] for row in unordered["transactions"]) == sorted([february["id"], leap["id"]]),
            "budget change or rejection altered February history")

    race = api.save_budget(alice_token, 201, "race", 100)
    start = threading.Barrier(2, timeout=10)

    def concurrent_expense():
        start.wait()
        return create(alice_token, 60, "race", "2024-04-01", (201, 409))

    with ThreadPoolExecutor(max_workers=2) as executor:
        futures = [executor.submit(concurrent_expense) for _ in range(2)]
        results = [future.result(timeout=15) for future in futures]
    accepted = [row for row in results if "id" in row]
    rejected = [row for row in results if "error" in row]
    require(len(accepted) == len(rejected) == 1
            and rejected[0]["error"] == {"code": "BUDGET_EXCEEDED", "message": "Budget limit exceeded"},
            "expected one successful expense and one budget rejection")
    check_expense(accepted[0], 60, "race", "2024-04-01")
    api.transactions(alice_token, accepted, "?from=2024-04-01")
    expenses_by_user = {
        alice: [december, january, older, leap, february, march, *accepted],
        bob: [foreign, other_monthly],
    }
    # Equal expense dates are ordered by creation time and then UUID by the API.
    for rows in expenses_by_user.values():
        rows.sort(key=lambda row: (row["date"], datetime.datetime.fromisoformat(row["created_at"]), row["id"]))
    check_transaction_rows(api.stack, expenses_by_user)
    print("Transactions, period, isolation, monthly budget and concurrent PostgreSQL writes passed", flush=True)
    return [monthly, race], expenses_by_user


def report_cases(api, alice_token, bob_token, bob):
    path = "/api/reports/summary"

    def check(token, start, end, total, categories, headers=None):
        result = api.request("GET", f"{path}?from={start}&to={end}", 200, token=token, headers=headers)
        rows = result.get("categories")
        require(set(result) == {"total_minor", "categories"}
                and type(result["total_minor"]) is int and result["total_minor"] == total
                and isinstance(rows, list) and len(rows) == len(categories),
                "unexpected report total or category count")
        for row, (name, spent, limit, usage) in zip(rows, categories):
            require(set(row) == {"category", "spent_minor", "limit_minor", "usage_percent"}
                    and type(row["spent_minor"]) is int
                    and (row["category"], row["spent_minor"], row["limit_minor"]) == (name, spent, limit)
                    and (row["limit_minor"] is None if limit is None else type(row["limit_minor"]) is int),
                    "unexpected report category, order or amounts")
            percent = row["usage_percent"]
            require(percent is None if usage is None else
                    type(percent) in (int, float) and abs(percent - usage) < 1e-9,
                    "unexpected budget usage percentage")

    # Reuse transactions and budgets from the earlier scenarios, including Alice's MaxInt64 food limit.
    query = "?from=2024-02-01&to=2024-02-29"
    for token in (None, "invalid"):
        api.request("GET", path + query, 401, token=token, error_code="UNAUTHENTICATED")
    for invalid in (
        "", "?from=2024-02-01", "?from=&to=2024-02-29", "?from=2024-02-01&to=2024-02-30",
        "?from=2024-03-01&to=2024-02-29", query + "&to=2024-02-29", query + f"&user_id={bob}",
    ):
        api.request("GET", path + invalid, 400, token=alice_token, error_code="INVALID_PERIOD")

    check(alice_token, "2024-02-01", "2024-02-29", 101, [
        ("food", 0, MAX_MINOR, 0), ("monthly", 100, 99, 100 / 99 * 100),
        ("race", 0, 100, 0), ("travel", 1, None, None),
    ], headers={"X-User-ID": bob})
    check(bob_token, "2024-01-31", "2024-02-29", 102, [
        ("food", 0, 25000, 0), ("monthly", 101, None, None), ("travel", 1, None, None),
    ])
    check(alice_token, "2024-03-01", "2024-03-01", MAX_MINOR, [
        ("food", 0, MAX_MINOR, 0), ("monthly", 0, 99, 0),
        ("race", 0, 100, 0), ("travel", MAX_MINOR, None, None),
    ])
    api.request("GET", path + "?from=2023-12-31&to=2024-01-01", 500,
                token=alice_token, error_code="INTERNAL")

    empty_email = "reports-empty@example.test"
    api.register(empty_email)
    check(api.login(empty_email), "2024-02-01", "2024-02-29", 0, [])
    print("Report totals, inclusive periods, budget usage, overflow and JWT isolation passed", flush=True)


def report_cache_cases(stack, api):
    alice_email, bob_email = "cache-alice@example.test", "cache-bob@example.test"
    alice = api.register(alice_email)
    bob = api.register(bob_email)
    alice_token, bob_token = api.login(alice_email), api.login(bob_email)
    api.save_budget(alice_token, 201, "food", 100000)
    api.save_budget(bob_token, 201, "food", 200000)
    feb, mar = ("2024-02-01", "2024-02-29"), ("2024-03-01", "2024-03-31")

    def summary(token, period):
        start, end = period
        return api.request("GET", f"/api/reports/summary?from={start}&to={end}", 200, token=token)

    def check(token, period, total, limit, usage):
        require(summary(token, period) == {"total_minor": total, "categories": [
            {"category": "food", "spent_minor": total, "limit_minor": limit, "usage_percent": usage},
        ]}, "cache scenario returned the wrong report")

    def redis(*args):
        return stack.compose("exec", "-T", "redis", "redis-cli", "--raw", *args).strip()

    def redis_keys(user, period):
        start, end = period
        return redis("--scan", "--pattern", f"report:summary:v1:{user}:{start}:{end}:*").splitlines()

    def events():
        logs = stack.compose("logs", "--no-color", "ledger")
        return re.findall(r"report cache (?:hit|miss|unavailable)", logs)

    def expense(amount, date):
        api.request("POST", "/api/transactions", 201, token=alice_token,
                    body={"amount_minor": amount, "category": "food", "date": date})

    baseline = len(events())
    require(not redis_keys(alice, feb), "unexpected cache entry before first request")
    check(alice_token, feb, 0, 100000, 0)
    check(alice_token, feb, 0, 100000, 0)
    keys = redis_keys(alice, feb)
    require(len(keys) == 1, "first report did not create a Redis key")
    key = keys[0]
    require(0 < int(redis("PTTL", key)) <= 10000, "Redis expiration does not match configured TTL")
    check(bob_token, feb, 0, 200000, 0)
    check(alice_token, mar, 0, 100000, 0)
    require(len(redis_keys(bob, feb)) == 1 and len(redis_keys(alice, mar)) == 1,
            "missing separate keys for a different user or period")
    require(events()[baseline:] == [
        "report cache miss", "report cache hit", "report cache miss", "report cache miss",
    ], "missing expected hit/miss sequence")

    deadline = time.monotonic() + 12
    while redis("EXISTS", key) != "0":
        require(time.monotonic() < deadline, "report cache TTL did not expire")
        time.sleep(0.15)
    check(alice_token, feb, 0, 100000, 0)
    require(events()[-1] == "report cache miss" and int(redis("PTTL", key)) > 0,
            "expired report was not regenerated")

    # Refresh both periods and the second user's cache before the budget change.
    check(alice_token, mar, 0, 100000, 0)
    check(bob_token, feb, 0, 200000, 0)
    api.save_budget(alice_token, 200, "food", 125000)
    check(alice_token, feb, 0, 125000, 0)
    check(alice_token, mar, 0, 125000, 0)
    check(bob_token, feb, 0, 200000, 0)
    require(events()[-3:] == ["report cache miss", "report cache miss", "report cache hit"],
            "budget change did not invalidate exactly the affected user's reports")

    barrier = threading.Barrier(5, timeout=10)

    def concurrent_read():
        barrier.wait()
        result = summary(alice_token, feb)
        require(result["total_minor"] in (0, 25000), "unexpected total during concurrent write")

    with ThreadPoolExecutor(max_workers=4) as executor:
        readers = [executor.submit(concurrent_read) for _ in range(4)]
        barrier.wait()
        expense(25000, feb[0])
        for reader in readers:
            reader.result()
    check(alice_token, feb, 25000, 125000, 20)
    check(alice_token, mar, 0, 125000, 0)
    check(bob_token, feb, 0, 200000, 0)

    # Keep the current entry alive through the outage and verify it still
    # exists on recovery, so a false hit could return stale data.
    current_key = max(redis_keys(alice, feb), key=lambda value: int(value.rsplit(":", 1)[1]))
    require(redis("PEXPIRE", current_key, "180000") == "1" and redis("SAVE") == "OK",
            "failed to preserve stale cache entry for the outage scenario")
    stack.compose("stop", "redis")
    check(alice_token, feb, 25000, 125000, 20)
    expense(25000, feb[0])
    check(alice_token, feb, 50000, 125000, 40)
    require(events()[-2:] == ["report cache unavailable", "report cache unavailable"],
            "Redis outage did not exercise report fallback")
    stack.compose("up", "-d", "--no-deps", "--wait", "--wait-timeout", "90", "redis")
    require(redis("EXISTS", current_key) == "1", "stale entry did not survive Redis restart")
    check(alice_token, feb, 50000, 125000, 40)
    check(alice_token, feb, 50000, 125000, 40)
    require(events()[-2:] == ["report cache miss", "report cache hit"],
            "Redis recovery did not populate and reuse the fresh report")
    print("Redis hit/miss, TTL, isolation, invalidation, concurrent writes and outage recovery passed", flush=True)


def upload_csv(api, token, data, status=200, *, field="file", error_code=None, headers=None):
    boundary = "pfa-" + secrets.token_hex(12)
    body = (
        f'--{boundary}\r\nContent-Disposition: form-data; name="{field}"; filename="expenses.csv"\r\n'
        "Content-Type: text/csv\r\n\r\n"
    ).encode() + data + f"\r\n--{boundary}--\r\n".encode()
    return api.request("POST", "/api/transactions/import.csv", status, token=token, body=body,
                       headers={**(headers or {}), "Content-Type": f"multipart/form-data; boundary={boundary}"},
                       error_code=error_code)


def csv_cases(api, alice_token, bob_token, alice, bob, expenses_by_user):
    export_path = "/api/transactions/export.csv"
    for token, owner, other in ((alice_token, alice, bob), (bob_token, bob, alice)):
        for query, start, end in (("", "", "9999-12-31"),
                                  ("?from=2024-01-31&to=2024-02-29", "2024-01-31", "2024-02-29")):
            expected = [[str(row[key]) for key in CSV_COLUMNS] for row in expenses_by_user[owner]
                        if start <= row["date"] <= end]
            rows = api.request("GET", export_path + query, 200, token=token,
                               headers={"X-User-ID": other}, media="text/csv")
            require(rows == [CSV_COLUMNS, *expected], "export differs from existing expenses for this user and period")
    for token in (None, "invalid"):
        api.request("GET", export_path, 401, token=token, error_code="UNAUTHENTICATED")
        upload_csv(api, token, CSV_HEADER, 401, error_code="UNAUTHENTICATED")
    api.request("GET", export_path + "?from=2024-03-01&to=2024-02-29", 400, token=alice_token,
                error_code="INVALID_PERIOD")

    owner_email, other_email = "csv-owner@example.test", "csv-other@example.test"
    api.register(owner_email)
    other = api.register(other_email)
    token, other_token = api.login(owner_email), api.login(other_email)
    api.save_budget(token, 201, "еда", 100)
    api.save_budget(other_token, 201, "еда", 200)
    spoof = {"X-User-ID": other}
    day = "2024-02-29"
    query = f"?from={day}&to={day}"

    def export(user, period=""):
        return api.request("GET", export_path + period, 200, token=user, media="text/csv", headers=spoof)

    def summary(user, total, limit):
        result = api.request("GET", "/api/reports/summary" + query, 200, token=user)
        require(result == {"total_minor": total, "categories": [
            {"category": "еда", "spent_minor": total, "limit_minor": limit, "usage_percent": total / limit * 100},
        ]}, "wrong report after CSV operation")

    require(export(token) == [CSV_COLUMNS], "empty download must contain the header")
    valid_row = "60,еда,,2024-02-29\n".encode()
    upload_csv(api, token, CSV_HEADER, 400, field="wrong", error_code="INVALID_MULTIPART")
    upload_csv(api, token, b"", 400, error_code="INVALID_CSV_HEADER")
    upload_csv(api, token, b"amount,category,description,date\n" + valid_row, 400, error_code="INVALID_CSV_HEADER")
    upload_csv(api, token, CSV_HEADER + valid_row + b'1,food,"open', 400, error_code="INVALID_CSV")
    upload_csv(api, token, CSV_HEADER + valid_row + b"\xff", 400, error_code="INVALID_CSV")
    upload_csv(api, token, CSV_HEADER + valid_row * (CSV_RECORD_LIMIT + 1), 429,
               error_code="CSV_TOO_MANY_RECORDS")
    at_limit = CSV_HEADER.ljust(CSV_FILE_LIMIT, b"\n")
    upload_csv(api, token, at_limit + b"\n", 413, error_code="CSV_TOO_LARGE")
    require(upload_csv(api, token, at_limit) == {"total": 0, "imported": 0, "rejected": 0, "errors": []},
            "file at byte limit did not pass")
    bad_row = b"0,food,,2024-02-29\n"
    boundary_report = upload_csv(api, token, CSV_HEADER + bad_row * CSV_RECORD_LIMIT)
    require(boundary_report.get("total") == boundary_report.get("rejected") == CSV_RECORD_LIMIT
            and boundary_report.get("imported") == 0
            and [row.get("record") for row in boundary_report.get("errors", [])] == list(range(2, CSV_RECORD_LIMIT + 2)),
            "file at record limit did not pass")
    require(export(token) == [CSV_COLUMNS], "malformed and oversized imports changed stored expenses")

    require(upload_csv(api, other_token, CSV_HEADER + valid_row)["imported"] == 1, "other user import failed")
    summary(token, 0, 100)
    summary(token, 0, 100)
    summary(other_token, 60, 200)

    description = 'Чай, "чёрный"\nс лимоном'
    entries = [
        [60, " ЕДА ", description, day], [0, "еда", "", day], [60, "еда", "over budget", day],
        [1, "еда", "", "2024-02-30"], [40, "еда", "", day], [5, "поездки", "March", "2024-03-01"],
    ]
    stream = io.StringIO(newline="")
    csv.writer(stream).writerows([CSV_COLUMNS, *entries])
    report = upload_csv(api, token, stream.getvalue().encode("utf-8"), headers=spoof)
    require(report == {"total": 6, "imported": 3, "rejected": 3, "errors": [
        {"record": 3, "code": "INVALID_AMOUNT_MINOR", "message": "amount_minor must be positive"},
        {"record": 4, "code": "BUDGET_EXCEEDED", "message": "Budget limit exceeded"},
        {"record": 5, "code": "INVALID_DATE", "message": "date must be a valid calendar date in YYYY-MM-DD format"},
    ]}, "wrong CSV record errors or counts")
    expected = [["60", "еда", description, day], ["40", "еда", "", day]]
    require(export(token, query) == [CSV_COLUMNS, *expected], "period export lost or added a CSV record")
    require(export(token) == [CSV_COLUMNS, *expected, ["5", "поездки", "March", "2024-03-01"]],
            "unfiltered export did not include the out-of-period transaction")
    require(export(other_token) == [CSV_COLUMNS, ["60", "еда", "", day]], "CSV import crossed user boundaries")
    summary(token, 100, 100)
    summary(token, 100, 100)
    summary(other_token, 60, 200)

    repeat = CSV_HEADER + "5,поездки,March,2024-03-01\n".encode()
    march_row = ["5", "поездки", "March", "2024-03-01"]
    require(upload_csv(api, token, repeat) == {"total": 1, "imported": 1, "rejected": 0, "errors": []}
            and export(token, "?from=2024-03-01") == [CSV_COLUMNS, march_row, march_row],
            "re-import did not create a second eligible expense")
    print("CSV export, partial import, limits, JWT isolation and report refresh passed", flush=True)


def set_auth_ttl(stack, ttl):
    stack.compose("up", "-d", "--no-deps", "--wait", "--wait-timeout", "90", "auth",
                  env={"JWT_TTL": ttl} if ttl else None)
    # Reconnect Gateway after Auth is recreated and may have a new IP.
    stack.compose("restart", "--no-deps", "gateway")
    stack.compose("up", "-d", "--no-deps", "--wait", "--wait-timeout", "90", "gateway")


def remaining_ttl(token):
    payload = token.split(".")[1]
    claims = json.loads(base64.urlsafe_b64decode(payload + "=" * (-len(payload) % 4)))
    require(isinstance(claims, dict) and type(claims.get("exp")) is int,
            "Auth issued a JWT without an integer exp")
    return claims["exp"] - time.time()


def jwt_expiration(stack, api, alice):
    try:
        set_auth_ttl(stack, "10s")
        api.port = stack.gateway_port()
        short_token = api.login("alice@example.test")
        api.identity(short_token, alice)
        remaining = remaining_ttl(short_token)
        require(0 < remaining <= 10, "Auth did not issue a token with the short TTL")
        time.sleep(remaining + 0.25)
        api.request("GET", "/api/auth/me", 401, token=short_token, error_code="UNAUTHENTICATED")
        api.request("GET", "/api/reports/summary?from=2024-02-01&to=2024-02-29", 401,
                    token=short_token, error_code="UNAUTHENTICATED")
        api.request("GET", "/api/transactions/export.csv", 401, token=short_token, error_code="UNAUTHENTICATED")
        upload_csv(api, short_token, CSV_HEADER, 401, error_code="UNAUTHENTICATED")
        stack.check_secret_logs()
    finally:
        # The override applies to a single Compose invocation.
        set_auth_ttl(stack, None)
    api.port = stack.gateway_port()
    token = api.login("alice@example.test")
    api.identity(token, alice)
    require(3500 < remaining_ttl(token) <= 3600, "Auth did not restore the original TTL")
    stack.check_secret_logs()
    print("JWT expiration and Auth configuration restoration passed", flush=True)


def start_stack(stack):
    stack.compose("up", "-d", "--build", "--wait", "--wait-timeout", "120", timeout=600)
    api = API(stack.gateway_port(), stack)
    api.request("GET", "/ping", 200, media="text/plain")
    print("Compose healthy and Gateway /ping passed", flush=True)
    return api


def demo_cases(stack, api):
    email = "delivery-demo@example.test"
    user = api.register(email)
    token = api.login(email)
    api.identity(token, user)
    api.request("GET", "/api/budgets", 401, error_code="UNAUTHENTICATED")
    budget = api.save_budget(token, 201, " Еда ", 100000)
    api.budgets(token, [budget])
    print("JWT accepted, unauthenticated request rejected, budget set to 1000 RUB", flush=True)

    expenses = []
    for amount, day in ((30000, 2), (20000, 3)):
        payload = {"amount_minor": amount, "category": "еда", "date": f"2026-12-{day:02}"}
        result = api.request("POST", "/api/transactions", 201, token=token, body=payload)
        require(all(result.get(key) == value for key, value in payload.items()), "wrong saved expense")
        expenses.append(result)
        print(f"Expense {amount // 100} RUB accepted (201)", flush=True)
    period = "?from=2026-12-01&to=2026-12-31"
    summary_path = "/api/reports/summary" + period
    expected = {"total_minor": 50000, "categories": [
        {"category": "еда", "spent_minor": 50000, "limit_minor": 100000, "usage_percent": 50},
    ]}
    for _ in range(2):
        require(api.request("GET", summary_path, 200, token=token) == expected,
                "demo report must show 500 RUB and 50%")
    logs = stack.compose("logs", "--no-color", "ledger")
    require(re.findall(r"report cache (?:hit|miss|unavailable)", logs)[-2:] ==
            ["report cache miss", "report cache hit"], "expected a cache miss followed by a hit")
    print("Summary: 500 RUB, 50% of the budget; Redis miss, then hit", flush=True)

    api.request("POST", "/api/transactions", 409, token=token, error_code="BUDGET_EXCEEDED",
                body={"amount_minor": 60000, "category": "еда", "date": "2026-12-04"})
    api.transactions(token, expenses, query=period)
    require(api.request("GET", summary_path, 200, token=token) == expected, "rejected expense changed report")
    print("Expense 600 RUB rejected (409 BUDGET_EXCEEDED); report unchanged", flush=True)

    examples = ROOT / "examples"
    valid = upload_csv(api, token, (examples / "transactions-valid.csv").read_bytes())
    mixed = upload_csv(api, token, (examples / "transactions-with-errors.csv").read_bytes())
    require(valid == {"total": 2, "imported": 2, "rejected": 0, "errors": []}, "valid sample import failed")
    require((mixed["total"], mixed["imported"], mixed["rejected"]) == (3, 1, 2)
            and [(item["record"], item["code"]) for item in mixed["errors"]]
            == [(3, "INVALID_AMOUNT_MINOR"), (4, "INVALID_DATE")], "mixed sample summary differs")
    path = "/api/transactions/export.csv?from=2024-02-01&to=2024-02-29"
    rows = [CSV_COLUMNS, ["12500", "еда", 'Чай, "чёрный"\nс лимоном', "2024-02-29"],
            ["12500", "еда", "Чай", "2024-02-29"]]
    require(api.request("GET", path, 200, token=token, media="text/csv") == rows, "wrong CSV export")
    print("CSV: valid file 2/2, mixed file 1/3; February export contains both accepted rows", flush=True)

    stack.compose("restart", "postgres")
    stack.compose("up", "-d", "--no-deps", "--wait", "--wait-timeout", "90", "postgres")
    token = api.login(email)
    api.identity(token, user)
    api.budgets(token, [budget])
    api.transactions(token, expenses, query=period)
    require(api.request("GET", path, 200, token=token, media="text/csv") == rows, "CSV lost after restart")
    stack.check_secret_logs()
    print("Account, budget and expenses persisted after PostgreSQL restart", flush=True)


def run_e2e(stack):
    api = start_stack(stack)
    alice, bob, alice_token, bob_token = auth_cases(api)
    alice_food, bob_food = budget_cases(api, alice_token, bob_token, bob)
    extra_budgets, expenses_by_user = transaction_cases(api, alice, bob, alice_token, bob_token)
    report_cases(api, alice_token, bob_token, bob)
    stack.compose("restart", "postgres")
    stack.compose("up", "-d", "--no-deps", "--wait", "--wait-timeout", "90", "postgres")
    for email, user, other, budgets in (
        ("alice@example.test", alice, bob, [alice_food, *extra_budgets]),
        ("bob@example.test", bob, alice, [bob_food]),
    ):
        token = api.login(email)
        api.identity(token, user, spoof=other)
        api.budgets(token, sorted(budgets, key=lambda row: row["category"]), spoof=other)
        api.transactions(token, expenses_by_user[user], headers={"X-User-ID": other})
    check_transaction_rows(stack, expenses_by_user)
    print("Accounts, budgets and transactions persisted after PostgreSQL restart", flush=True)
    csv_cases(api, alice_token, bob_token, alice, bob, expenses_by_user)
    report_cache_cases(stack, api)
    stack.check_secret_logs()
    jwt_expiration(stack, api, alice)
    demo_cases(stack, api)


def interrupt(_signal, _frame):
    raise KeyboardInterrupt


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--demo", action="store_true", help="run the short delivery scenario")
    args = parser.parse_args()
    signal.signal(signal.SIGTERM, interrupt)
    with tempfile.TemporaryDirectory(prefix="finance-e2e-") as directory:
        stack = Stack(directory)
        started = False
        failed = False
        try:
            stack.validate_config()
            started = True
            if args.demo:
                demo_cases(stack, start_stack(stack))
            else:
                run_e2e(stack)
        except (Exception, KeyboardInterrupt) as error:
            failed = True
            # Avoid payloads and tracebacks, including malformed response bodies.
            detail = f": {stack.redact(str(error))}" if isinstance(error, TestFailure) else ""
            print(f"E2E failed ({type(error).__name__}){detail}", file=sys.stderr)
            if started:
                stack.diagnostics()
        finally:
            if started:
                try:
                    stack.compose("down", "--volumes", "--remove-orphans", timeout=90)
                except TestFailure as error:
                    failed = True
                    print(error, file=sys.stderr)
                    stack.diagnostics()
        if not failed:
            print("E2E passed and isolated environment removed", flush=True)
        return int(failed)


if __name__ == "__main__":
    sys.exit(main())
