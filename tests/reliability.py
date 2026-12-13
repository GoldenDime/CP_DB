"""Called by run-reliability.sh with its own Compose project and volumes."""
import json
import os
import shutil
import ssl
import subprocess
import time
import urllib.error
import urllib.request
from pathlib import Path
from uuid import uuid4


def compose(*args, check=True, stdin=None):
    command = ["docker-compose"] if shutil.which("docker-compose") else ["docker", "compose"]
    return subprocess.run(command + list(args), check=check, capture_output=True, text=True,
                          input=stdin, timeout=100)


def expect(check, timeout=35):
    until = time.monotonic() + timeout
    while True:
        try:
            if check():
                return
        except (OSError, ValueError, subprocess.SubprocessError):
            pass
        if time.monotonic() >= until:
            raise AssertionError("timed out waiting for " + check.__name__)
        time.sleep(0.5)


def sql(query, **params):
    variables = [flag for key, value in params.items() for flag in ("-v", f"{key}={value}")]
    return compose("exec", "-T", "db", "psql", "-U", "postgres", "-d", "mai_points",
                   "-qAt", "-v", "ON_ERROR_STOP=1", *variables, "-f", "-", stdin=query).stdout.strip()


def main():
    assert os.environ["COMPOSE_PROJECT_NAME"].startswith("mai-reliability-")
    def api_origin():
        return "http://" + compose("port", "api", "8080").stdout.strip()
    base = api_origin()
    password = compose("exec", "-T", "db", "cat", "/run/credentials/demo-password").stdout.strip()

    def request(path, data=None, token=None, method=None, content_type="application/json"):
        headers = {"Content-Type": content_type}
        if token:
            headers["Authorization"] = "Bearer " + token
        payload = data if data is None or isinstance(data, bytes) else json.dumps(data).encode()
        req = urllib.request.Request(base + path, data=payload, headers=headers, method=method)
        try:
            response = urllib.request.urlopen(req, timeout=12)
        except urllib.error.HTTPError as error:
            response = error
        with response:
            content = response.read()
            return response.status, json.loads(content) if content else None

    def code(path, data):
        status, result = request("/api/v1/" + path, data)
        return status, result.get("error", {}).get("code")

    def login(email):
        status, response = request("/api/v1/auth/login", {"email": email, "password": password})
        assert status == 200, status
        return response["token"]

    expect(lambda: request("/readyz")[0] == 200)
    shop = login("morozova.sv@staff.mai.demo")
    email = "failure-" + uuid4().hex + "@student.mai.demo"
    register = "auth/register/code"
    compose("stop", "mailpit")
    started = time.monotonic()
    assert code(register, {"email": email, "consent": True}) == (503, "mail_unavailable")
    assert time.monotonic() - started < 10
    count_accounts = """
        SELECT count(*)
        FROM users
        WHERE email = :'email'
    """
    failed_attempts = """
        SELECT code_failures
        FROM auth_codes
        WHERE email = :'email'
    """
    count_codes = """
        SELECT count(*)
        FROM auth_codes
        WHERE email = :'email'
    """
    assert sql(count_accounts, email=email) == "0"
    assert sql(failed_attempts, email=email) == "0"
    assert code(register, {"email": email, "consent": True}) == (429, "code_resend_too_soon")
    for tag in ("two", "three"):
        assert code(register, {"email": tag + email, "consent": True}) == (503, "mail_unavailable")
    assert code(register, {"email": "blocked" + email, "consent": True}) == (503, "mail_unavailable")
    assert sql(count_codes, email="blocked" + email) == "0"
    student = login("ivanova.as@student.mai.demo")
    compose("start", "mailpit")
    recovered_by = time.monotonic() + 300
    print("ОТ-07: SMTP failure, cooldown and three-failure cutoff verified", flush=True)

    item = request("/api/v1/shop/products", token=shop)[1]["items"][0]
    old_path = item["photo_url"]
    photo_path = "/api/v1/shop/products/" + item["id"] + "/photo"
    boundary = uuid4().hex
    picture = Path("ops/mug.png").read_bytes()
    body = (f'--{boundary}\r\nContent-Disposition: form-data; name="photo"; filename="item.png"\r\n'
            "Content-Type: image/png\r\n\r\n").encode() + picture + f"\r\n--{boundary}--\r\n".encode()
    compose("stop", "minio")
    status, _ = request(photo_path, body, shop, "PUT", "multipart/form-data; boundary=" + boundary)
    assert 500 <= status < 600, status
    current = request("/api/v1/shop/products", token=shop)[1]["items"]
    assert next(p["photo_url"] for p in current if p["id"] == item["id"]) == old_path
    compose("start", "minio")
    expect(lambda: request(photo_path, body, shop, "PUT", "multipart/form-data; boundary=" + boundary)[0] == 200)
    print("СР-05: offline S3 preserves product reference, upload after recovery succeeds", flush=True)

    second = compose("exec", "-T", "worker", "bsserver", "worker", check=False)
    assert second.returncode == 3, second.returncode
    original = compose("ps", "-q", "api").stdout.strip()
    worker = compose("ps", "-q", "worker").stdout.strip()
    def restart_count(container):
        return int(subprocess.check_output(
            ["docker", "inspect", "-f", "{{.RestartCount}}", container], text=True))
    restarts = restart_count(worker)
    compose("stop", "db")
    expect(lambda: request("/readyz")[0] == 503)
    assert request("/healthz")[0] == 200
    assert code("auth/login", {"email": email, "password": "unavailable"}) == (503, "db_unavailable")
    expect(lambda: subprocess.check_output(
        ["docker", "inspect", "-f", "{{.State.Health.Status}}", original], text=True).strip() == "unhealthy")
    compose("start", "db")
    expect(lambda: request("/readyz")[0] == 200)
    assert compose("ps", "-q", "api").stdout.strip() == original
    assert request("/api/v1/me", token=student)[0] == 200
    expect(lambda: compose("exec", "-T", "worker", "test", "-f",
                           "/tmp/bs-worker-heartbeat", check=False).returncode == 0)
    assert restart_count(worker) > restarts
    assert compose("exec", "-T", "worker", "bsserver", "worker", check=False).returncode == 3
    print("ОТ-08/11, Э-07: DB outage, process health, API recovery and worker lease verified", flush=True)

    probe = {"consent": True, "email": "again" + email}
    expect(lambda: code(register, probe)[0] == 200, timeout=max(1, recovered_by - time.monotonic()))
    records = compose("exec", "-T", "api", "cat", "/var/log/bs/app-api.log").stdout
    assert email not in records and password not in records and student not in records
    assert any(event.get("msg") == "code_sent" and event.get("success") is False
               for event in map(json.loads, records.splitlines()))
    import_log = compose("exec", "-T", "worker", "cat", "/var/log/bs/import.log").stdout
    assert any(event.get("msg") == "import_run" and event.get("success") is True
               for event in map(json.loads, import_log.splitlines()))
    print("ОТ-07, Э-06: SMTP recovered within 5 minutes, JSON logs and synthetic markers verified", flush=True)

    stickers = request("/api/v1/showcase", token=student)[1]["items"]
    sticker = next(p for p in stickers if p["name"] == "Наклейка «Крылья МАИ»")
    purchase = {"product_id": sticker["id"], "expected_price": sticker["price"],
                "idempotency_key": str(uuid4())}
    purchase_totals = """
        SELECT
            (SELECT count(*) FROM orders),
            (SELECT count(*) FROM operations),
            (SELECT count(*) FROM ledger),
            (SELECT sum(stock) FROM products),
            (SELECT sum(value) FROM balances),
            (SELECT count(*) FROM order_events),
            (SELECT count(*) FROM audit_log WHERE table_name = 'orders')
    """
    reject_order_audit = """
        ALTER TABLE audit_log
        ADD CONSTRAINT reliability_reject_order CHECK (table_name <> 'orders') NOT VALID
    """
    restore_order_audit = """
        ALTER TABLE audit_log
        DROP CONSTRAINT reliability_reject_order
    """
    def state():
        return tuple(map(int, sql(purchase_totals).split("|")))
    original_state = state()
    sql(reject_order_audit)
    assert request("/api/v1/student/orders", purchase, student)[0] >= 500
    assert state() == original_state
    sql(restore_order_audit)
    # A full file sink exercises the actual logger when it writes after COMMIT.
    compose("exec", "-T", "api", "sh", "-ec",
            "cd /var/log/bs && mv app-api.log app-api.saved && ln -s /dev/full app-api.log")
    compose("restart", "api")
    base = api_origin()
    expect(lambda: request("/readyz")[0] == 200)
    compose("exec", "-T", "api", "sh", "-ec",
            "test -L /var/log/bs/app-api.log && ! echo probe >> /var/log/bs/app-api.log")
    order_status, order = request("/api/v1/student/orders", purchase, student)
    assert order_status == 201, (order_status, order.get("error", {}).get("code"))
    committed = state()
    assert tuple(new - old for old, new in zip(original_state, committed)) == (
        1, 1, 1, -1, -int(sticker["price"]), 1, 1)
    compose("exec", "-T", "api", "sh", "-ec",
            "cd /var/log/bs && mv -f app-api.saved app-api.log")
    compose("restart", "api")
    base = api_origin()
    expect(lambda: request("/readyz")[0] == 200)
    retry_status, repeated = request("/api/v1/student/orders", purchase, student)
    assert retry_status == 200 and repeated["order_id"] == order["order_id"]
    assert repeated["operation_id"] == order["operation_id"] and state() == committed
    print("М-06: audit failure rolls back; ENOSPC still returns 201, replay after restart posts once",
          flush=True)

    tls_port = compose("port", "proxy", "443").stdout.strip().rsplit(":", 1)[1]
    ca = compose("exec", "-T", "proxy", "cat", "/data/caddy/pki/authorities/local/root.crt").stdout
    tls = ssl.create_default_context(cadata=ca)
    compose("stop", "api")
    marker = uuid4().hex
    outage = urllib.request.Request("https://localhost:" + tls_port + "/api/v1/me?probe=" + marker,
                                    headers={"Authorization": "Bearer " + marker})
    try:
        urllib.request.urlopen(outage, context=tls, timeout=10)
    except urllib.error.HTTPError as error:
        with error:
            body = json.load(error)["error"]
            assert error.code == 503 and body["code"] == "maintenance"
            assert body["fields"] == [] and body["details"] is None
            assert body["request_id"] and body["request_id"] == error.headers["X-Request-ID"]
    else:
        raise AssertionError("missing maintenance response from proxy")
    access = compose("exec", "-T", "proxy", "cat", "/data/access/access.log").stdout
    assert any(event.get("status") == 503 for event in map(json.loads, access.splitlines()))
    assert marker not in access and marker not in compose("logs", "proxy").stdout
    compose("start", "api")
    base = api_origin()
    expect(lambda: request("/readyz")[0] == 200)
    # A separate one-off API uses the same service configuration with maintenance enabled.
    maintenance_api = compose("run", "-d", "--rm", "--no-deps", "-e", "BS_MAINTENANCE=true",
                              "-e", "BS_LOG_DIR=/tmp/maintenance-logs", "-p", "127.0.0.1::8080",
                              "api").stdout.strip()
    try:
        base = "http://" + subprocess.check_output(
            ["docker", "port", maintenance_api, "8080/tcp"], text=True).strip()
        expect(lambda: request("/healthz")[0] == 200)
        assert request("/readyz")[0] == 503
        assert code("auth/login", {}) == (503, "maintenance")
        status, response = request("/api/v1/me", token=student)
        assert status == 503 and response["error"]["code"] == "maintenance"
    finally:
        subprocess.run(["docker", "stop", maintenance_api], check=True, capture_output=True)
        expect(lambda: subprocess.run(["docker", "inspect", maintenance_api],
                                      capture_output=True).returncode != 0)
    print("ОТ-12: maintenance flag and real TLS proxy with offline API verified", flush=True)


if __name__ == "__main__":
    main()
