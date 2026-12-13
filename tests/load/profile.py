"""Authenticated local profile plus contention tests. Invoked by run.py on its private database."""

from gevent import monkey

monkey.patch_all()

import base64
from collections import Counter, defaultdict
import hashlib
import json
import math
import os
from pathlib import Path
import random
import subprocess
import time
import uuid

import gevent
from gevent.pool import Pool
from locust import HttpUser, between, task
from locust.env import Environment
import psycopg
import psutil
import requests

DB = os.environ["LOAD_DB"]
HOST = os.environ["LOAD_HOST"]
SEED = os.environ["LOAD_SEED"]
API = HOST + "/api/v1"
SAMPLES = defaultdict(list)
RESULT = {}


def rows(sql, *args):
    with psycopg.connect(DB, autocommit=True) as conn:
        return conn.execute(sql, args).fetchall()


def headers(uid):
    raw = hashlib.sha256((SEED + str(uid)).encode()).digest()
    encoded = base64.urlsafe_b64encode(raw).decode().rstrip("=")
    return {"Authorization": "Bearer " + encoded}


def summary(samples):
    ordered = sorted(samples)
    return {
        "count": len(ordered),
        "median_ms": round(ordered[math.ceil(0.5 * len(ordered)) - 1], 1),
        "p95_ms": round(ordered[math.ceil(0.95 * len(ordered)) - 1], 1),
        "max_ms": round(ordered[-1], 1),
    }


def call(method, path, uid, body=None):
    before = time.perf_counter()
    res = requests.request(
        method, API + path, headers=headers(uid), json=body, timeout=25
    )
    return res, (time.perf_counter() - before) * 1000


def checked(method, path, uid, body=None):
    res, ms = call(method, path, uid, body)
    if not res.ok:
        raise AssertionError((path, res.status_code, res.text[:200]))
    return res.json(), ms


def purchase(uid, product, price, key):
    return call(
        "POST",
        "/student/orders",
        uid,
        {
            "product_id": str(product),
            "expected_price": str(price),
            "idempotency_key": key,
        },
    )


def races(students, products):
    pool = Pool(100)
    specs = [(s, products["Last item"], 1, str(uuid.uuid4())) for s in students[:100]]
    results = pool.map(lambda x: purchase(*x), specs)
    # A connection or status error never becomes an out-of-stock success.
    statuses = Counter(r.status_code for r, _ in results)
    failures = Counter(r.json()["error"]["code"] for r, _ in results if not r.ok)
    assert statuses == {201: 1, 409: 99} and failures == {"out_of_stock": 99}, (
        statuses,
        failures,
    )
    state_query = """
        SELECT p.stock,
               (SELECT count(*) FROM orders WHERE product_id = p.id),
               (SELECT count(*) FROM balances WHERE student_id = ANY(%s) AND value = 10),
               (SELECT deadlocks FROM pg_stat_database WHERE datname = current_database())
        FROM products p
        WHERE id = %s
    """
    stock, count, unchanged, deadlocks = rows(
        state_query, students[:100], products["Last item"]
    )[0]
    assert (stock, count, unchanged, deadlocks) == (0, 1, 99, 0)
    RESULT["H04"] = {
        "statuses": dict(statuses),
        "errors": dict(failures),
        "stock": stock,
        "orders": count,
        "unchanged_balances": unchanged,
        "deadlocks": deadlocks,
        **summary([n for _, n in results]),
    }
    for same, users in [(True, students[100:150]), (False, students[150:200])]:
        specs = []
        for i in users:
            key = str(uuid.uuid4())
            specs.extend(
                [
                    (i, products["One balance"], 10, key),
                    (
                        i,
                        products["One balance"],
                        10,
                        key if same else str(uuid.uuid4()),
                    ),
                ]
            )
        results = pool.map(lambda x: purchase(*x), specs)
        assert all(
            r.status_code in (200, 201)
            or (
                not same
                and r.status_code == 409
                and r.json()["error"]["code"] == "insufficient_points"
            )
            for r, _ in results
        )
        count_query = """
            SELECT student_id, count(*)
            FROM orders
            WHERE student_id = ANY(%s)
            GROUP BY student_id
        """
        counts = rows(count_query, users)
        assert len(counts) == 50 and all(n == 1 for _, n in counts), counts
        RESULT["H05_same_key" if same else "H05_different_keys"] = {
            "orders": 50,
            "statuses": dict(Counter(r.status_code for r, _ in results)),
            **summary([ms for _, ms in results]),
        }


def attendance(lessons):
    n = int(os.environ["LOAD_SUBMISSIONS"])
    elapsed = []
    sizes = Counter()
    expected = 0
    start = time.monotonic()
    work = Pool(8)

    def submit(row):
        uid, lesson = row
        route = f"/teacher/lessons/{lesson}/attendance"
        sheet, _ = checked("GET", route, uid)
        marks = [
            {
                "student_id": m["student_id"],
                "group_id": m["group_id"],
                "status": "present",
                "idempotency_key": str(uuid.uuid4()),
            }
            for m in sheet["marks"]
        ]
        _, ms = checked(
            "PUT",
            route,
            uid,
            {"expected_version": sheet["attendance_version"], "marks": marks},
        )
        return len(marks), ms

    pending = []
    for i, lesson in enumerate(lessons[:n]):
        if n == 500:
            due = i * 180 / 230 if i < 230 else 180 + (i - 230) * 420 / 270
            gevent.sleep(max(0, start + due - time.monotonic()))
        pending.append(work.spawn(submit, lesson))
    for job in pending:
        size, ms = job.get()
        sizes[size] += 1
        expected += size
        elapsed.append(ms)
    lesson_ids = [v for _, v in lessons[:n]]
    awards_query = """
        SELECT count(*), count(o.id)
        FROM attendances a
        LEFT JOIN operations o ON o.attendance_id = a.id AND o.type = 'attendance_award'
        WHERE a.lesson_id = ANY(%s)
    """
    saved, awards = rows(awards_query, lesson_ids)[0]
    assert saved == expected == awards
    RESULT["H01"] = {
        "students_per_sheet": dict(sizes),
        "marks": saved,
        "active_awards": awards,
        "duration_sec": round(time.monotonic() - start, 2),
        **summary(elapsed),
    }


def mixed(students, lessons, shops, product):
    # Distinct eligible users stay in their assigned role for the whole run.
    student_ids = iter(students[300:440])
    teacher_rows = iter(lessons[:50])
    shop_ids = iter(shops)
    active = students[500:510]
    orders = [
        checked(
            "POST",
            "/student/orders",
            uid,
            {
                "product_id": str(product),
                "expected_price": "1",
                "idempotency_key": str(uuid.uuid4()),
            },
        )[0]
        for uid in active
    ]
    codes = iter([o["pickup_code"] for o in orders])

    class Student(HttpUser):
        host = HOST
        fixed_count = 140
        wait_time = between(0.8, 1.2)

        def on_start(self):
            self.client.headers.update(headers(next(student_ids)))

        @task
        def step(self):
            path = random.choice(
                (
                    "/student/balance",
                    "/student/movements",
                    "/student/attendance",
                    "/showcase",
                )
            )
            self.client.get("/api/v1" + path, name=path)

    class Teacher(HttpUser):
        host = HOST
        fixed_count = 50
        wait_time = between(0.8, 1.2)

        def on_start(self):
            uid, self.lesson = next(teacher_rows)
            self.client.headers.update(headers(uid))

        @task
        def step(self):
            if random.random() < 0.5:
                self.client.get("/api/v1/teacher/lessons", name="/teacher/lessons")
            else:
                path = f"/api/v1/teacher/lessons/{self.lesson}/attendance"
                sheet = self.client.get(path, name="/teacher/lessons/:id/attendance")
                if sheet.ok and random.random() < 0.1:
                    data = sheet.json()
                    marks = [
                        {
                            "student_id": mark["student_id"],
                            "group_id": mark["group_id"],
                            "status": mark["status"] or "present",
                            "idempotency_key": str(uuid.uuid4()),
                        }
                        for mark in data["marks"]
                        if not mark["read_only"]
                    ]
                    self.client.put(
                        path,
                        name="/teacher/lessons/:id/attendance (save)",
                        json={
                            "marks": marks,
                            "expected_version": data["attendance_version"],
                        },
                    )

    class Staff(HttpUser):
        host = HOST
        fixed_count = 10
        wait_time = between(0.8, 1.2)

        def on_start(self):
            self.client.headers.update(headers(next(shop_ids)))
            self.code = next(codes)

        @task
        def step(self):
            self.client.get(
                "/api/v1/shop/orders/by-code/" + self.code,
                name="/shop/orders/by-code/:code",
            )

    env = Environment(user_classes=[Student, Teacher, Staff])
    samples = defaultdict(list)
    errors = Counter()
    windows = defaultdict(list)
    seconds = int(os.environ["LOAD_SECONDS"])
    window = min(600, seconds / 2)
    start = time.monotonic()

    @env.events.request.add_listener
    def record(name, response_time, exception=None, response=None, **kwargs):
        samples[name].append(response_time)
        elapsed = time.monotonic() - start
        if elapsed <= window:
            windows["first"].append(response_time)
        if elapsed >= seconds - window:
            windows["last"].append(response_time)
        if exception or response is None or response.status_code != 200:
            errors[str(getattr(response, "status_code", None))] += 1

    runner = env.create_local_runner()
    runner.start(200, spawn_rate=100)

    # All four monetary paths and reconciliation run alongside the read workload.
    def shop_actions():
        buyer = students[750]
        shop = shops[0]
        for i in range(20):
            order, ms = checked(
                "POST",
                "/student/orders",
                buyer,
                {
                    "product_id": str(product),
                    "expected_price": "1",
                    "idempotency_key": str(uuid.uuid4()),
                },
            )
            SAMPLES["purchase"].append(ms)
            if i % 2 == 0:
                _, ms = checked(
                    "POST",
                    f"/student/orders/{order['id']}/cancel",
                    buyer,
                    {"idempotency_key": str(uuid.uuid4())},
                )
                SAMPLES["cancel"].append(ms)
            else:
                _, ms = checked("POST", f"/shop/orders/{order['id']}/issue", shop)
                SAMPLES["issue"].append(ms)
                _, ms = checked(
                    "POST",
                    f"/shop/orders/{order['id']}/return",
                    shop,
                    {"idempotency_key": str(uuid.uuid4())},
                )
                SAMPLES["return"].append(ms)
            gevent.sleep(max(0, start + (i + 1) * seconds / 20 - time.monotonic()))

    shop_work = gevent.spawn(shop_actions)

    def reconcile_once():
        began = time.monotonic()
        result = subprocess.run(
            [os.environ["LOAD_BINARY"], "reconcile"],
            capture_output=True,
            check=True,
            text=True,
        )
        assert "corrected: 0" in result.stdout, result.stdout
        return round(time.monotonic() - began, 3)

    reconcile = gevent.spawn(reconcile_once)
    api = psutil.Process(int(os.environ["LOAD_API_PID"]))
    worker = psutil.Process(int(os.environ["LOAD_WORKER_PID"]))
    api_rss_peak = 0
    worker_rss_peak = 0
    while time.monotonic() - start < seconds:
        api_rss_peak = max(api_rss_peak, api.memory_info().rss)
        worker_rss_peak = max(worker_rss_peak, worker.memory_info().rss)
        gevent.sleep(min(1, max(0, seconds - (time.monotonic() - start))))
    runner.quit()
    shop_work.get()
    query = """
        SELECT count(*) FROM ledger
    """
    RESULT["H07_local"] = {
        "balances": len(students),
        "movements_after": rows(query)[0][0],
        "seconds": reconcile.get(),
        "corrected": 0,
    }
    RESULT["H08_local"] = {
        "window_seconds": window,
        "api_peak_sampled_rss_mib": round(api_rss_peak / (1024**2), 1),
        "worker_peak_sampled_rss_mib": round(worker_rss_peak / (1024**2), 1),
        "windows": {k: summary(v) for k, v in windows.items()},
    }
    RESULT["H02"] = {
        "users": 200,
        "seconds": seconds,
        "wait_sec": "0.8-1.2",
        "status_errors": dict(errors),
        "all": summary(sum(samples.values(), [])),
        "endpoints": {k: summary(v) for k, v in samples.items()},
    }
    RESULT["H03"] = {k: summary(v) for k, v in SAMPLES.items()}
    assert not errors, errors


def scheduled_import(size):
    import datetime
    from zoneinfo import ZoneInfo
    from gevent.pywsgi import WSGIServer

    today = datetime.datetime.now(ZoneInfo("Europe/Moscow")).date()
    groups = [
        {"name": "SIM-" + str(i), "course": "1", "fac": "Simulation"}
        for i in range(size)
    ]
    content = {"/groups.json": json.dumps(groups).encode()}
    for index, g in enumerate(groups):
        sched = {"group": g["name"]}
        for day in range(14):
            pairs = {}
            for slot, span in enumerate(
                [
                    ("09:00:00", "10:30:00"),
                    ("10:45:00", "12:15:00"),
                    ("13:00:00", "14:30:00"),
                ][: 2 + int(day % 2 == 0)]
            ):
                start, end = span
                pairs[start] = {
                    "Synthetic algebra": {
                        "time_start": start,
                        "time_end": end,
                        "lector": {"gen-" + str(index): "Synthetic Tutor"},
                        "room": {"bench": "101"},
                        "type": {"ПЗ": 1},
                    }
                }
            sched[(today + datetime.timedelta(days=day)).strftime("%d.%m.%Y")] = {
                "pairs": pairs
            }
        content["/" + hashlib.md5(g["name"].encode()).hexdigest() + ".json"] = (
            json.dumps(sched).encode()
        )

    def application(environ, start_response):
        payload = content.get(environ["PATH_INFO"])
        start_response(
            "200 OK" if payload else "404 Not Found",
            [("Content-Type", "application/json")],
        )
        return [payload or b"{}"]

    server = WSGIServer(("127.0.0.1", 0), application, log=None)
    server.start()
    try:
        env = dict(
            os.environ, BS_MAI_SCHEDULE_URL=f"http://127.0.0.1:{server.server_port}"
        )
        times = []
        snapshots = []
        for trial in range(2):
            start = time.monotonic()
            subprocess.run(
                [os.environ["LOAD_BINARY"], "import"],
                env=env,
                stdout=subprocess.DEVNULL,
                check=True,
            )
            times.append(round(time.monotonic() - start, 3))
            lessons_query = """
                SELECT count(*)
                FROM lessons l
                JOIN teachers t ON t.id = l.teacher_id
                WHERE t.mai_code LIKE 'gen-%%'
            """
            actual = rows(lessons_query)[0][0]
            assert actual == 35 * size, actual
            snapshot_query = """
                SELECT md5(string_agg(
                    concat_ws('|', l.id, l.lesson_date, l.slot_no, l.kind, l.room, t.id,
                              t.mai_code, t.full_name, t.user_id, s.id, s.name, g.id, g.number,
                              g.course, f.id, f.name, f.mai_code),
                    E'\n' ORDER BY l.id, g.id
                ))
                FROM lessons l
                JOIN teachers t ON t.id = l.teacher_id
                JOIN subjects s ON s.id = l.subject_id
                JOIN lesson_groups lg ON lg.lesson_id = l.id
                JOIN groups g ON g.id = lg.group_id
                JOIN faculties f ON f.id = g.faculty_id
                WHERE t.mai_code LIKE 'gen-%%'
            """
            snapshots.append(rows(snapshot_query)[0][0])
        assert snapshots[0] == snapshots[1]
        RESULT["H06"] = {
            "groups": size,
            "lessons": actual,
            "snapshot_unchanged": True,
            "first_seconds": times[0],
            "repeat_seconds": times[1],
        }
    finally:
        server.stop()


def add_history(days):
    script = Path(__file__).with_name("add_history.sql").read_text()
    with psycopg.connect(DB, autocommit=True) as conn:
        for day in range(days):
            conn.execute(script)


def reconcile_samples():
    samples = []
    for i in range(3):
        if i:
            add_history(int(os.environ["LOAD_HISTORY_STEP"]))
        ledger_query = """
            SELECT count(*) FROM ledger
        """
        total = rows(ledger_query)[0][0]
        start = time.monotonic()
        result = subprocess.run(
            [os.environ["LOAD_BINARY"], "reconcile"],
            text=True,
            stdout=subprocess.PIPE,
            check=True,
        )
        assert "corrected: 0" in result.stdout, result.stdout
        samples.append(
            {"movements": total, "seconds": round(time.monotonic() - start, 3)}
        )
    RESULT["H07_samples"] = samples


def plans(student, lesson, teacher_uid, code):
    teacher_query = """
        SELECT id FROM teachers WHERE user_id = %s
    """
    teacher = rows(teacher_query, teacher_uid)[0][0]
    date_query = """
        SELECT current_date, now()
    """
    today, now = rows(date_query)[0]
    # Refresh the planner's statistics after the bulk schedule and history imports.
    analyze_query = """
        ANALYZE lessons, lesson_groups, attendances, students, users, groups, teachers,
                subjects, orders, order_events, products, balances, ledger, operations
    """
    with psycopg.connect(DB, autocommit=True) as conn:
        conn.execute(analyze_query)
    parameters = {
        "balance_history": [student, None, None, "all", 50, 0],
        "attendance_roster": [lesson, teacher_uid],
        "schedule": [teacher, today, now],
        "showcase": [True, 0, 50],
        "pickup_code": [code],
    }
    out = {}
    with psycopg.connect(DB, cursor_factory=psycopg.RawCursor) as conn:
        for name, args in parameters.items():
            statement = Path(__file__).with_name(name + ".sql").read_text()
            explain_query = "EXPLAIN (ANALYZE, BUFFERS, FORMAT JSON) " + statement
            trials = [
                conn.execute(explain_query, args).fetchone()[0][0] for _ in range(7)
            ]
            trials.sort(key=lambda plan: plan["Execution Time"])
            median = trials[len(trials) // 2]
            out[name] = {
                "median_execution_ms": median["Execution Time"],
                "plan": median["Plan"],
            }
    RESULT["H09"] = out


def main():
    users_query = """
        SELECT id, email FROM users ORDER BY id
    """
    users = rows(users_query)
    students = [i for i, email in users if email.startswith("s")]
    shops = [i for i, email in users if email.startswith("w")]
    lessons_query = """
        SELECT t.user_id, l.id
        FROM lessons l
        JOIN teachers t ON l.teacher_id = t.id
        WHERE l.slot_no = 8
        ORDER BY substring(t.mai_code FROM '[0-9]+')::int
    """
    lessons = rows(lessons_query)
    products_query = """
        SELECT name, id FROM products
    """
    products = dict(rows(products_query))
    assert len(students) == 5000 and len(shops) == 10 and len(lessons) == 500
    version_query = """
        SELECT version()
    """
    RESULT["postgres"] = rows(version_query)[0][0]
    RESULT["machine"] = {
        "cores": psutil.cpu_count(),
        "ram_gib": round(psutil.virtual_memory().total / 1024**3, 1),
    }
    races(students, products)
    add_history(int(os.environ["LOAD_HISTORY_DAYS"]) - 1)
    attendance(lessons)
    mixed(students, lessons, shops, products["Load mug"])
    mismatches_query = """
        SELECT count(*)
        FROM balances b
        LEFT JOIN (
            SELECT student_id, sum(amount) AS total FROM ledger GROUP BY student_id
        ) l USING (student_id)
        WHERE b.value <> coalesce(l.total, 0)
    """
    mismatch = rows(mismatches_query)[0][0]
    stock_query = """
        SELECT count(*) FROM products WHERE stock < 0
    """
    negative = rows(stock_query)[0][0]
    assert mismatch == 0 and negative == 0
    RESULT["invariants"] = {"balance_mismatches": mismatch, "negative_stock": negative}
    scheduled_import(int(os.environ["LOAD_IMPORT_GROUPS"]))
    reconcile_samples()
    code_query = """
        SELECT pickup_code FROM orders ORDER BY id LIMIT 1
    """
    plans(students[0], lessons[0][1], lessons[0][0], rows(code_query)[0][0])
    Path(os.environ["LOAD_RESULT"]).write_text(json.dumps(RESULT, indent=2))


if __name__ == "__main__":
    main()
