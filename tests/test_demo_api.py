"""Acceptance checks for an isolated local Compose project with BS_DATASET=demo.

Set BS_E2E_URL, BS_E2E_CA and BS_E2E_PASSWORD_FILE for that project. Mailpit is
queried only on loopback. A unique fictional student and product are created.
"""
import json
import os
import re
import secrets
import ssl
import time
import urllib.error
import urllib.parse
import urllib.request
from datetime import datetime, timedelta
from pathlib import Path
from uuid import uuid4
from zoneinfo import ZoneInfo

import pytest


@pytest.fixture(scope="module")
def api():
    origin = os.environ.get("BS_E2E_URL")
    if not origin:
        pytest.skip("set BS_E2E_URL to a disposable local demo")
    assert urllib.parse.urlsplit(origin).hostname in {"localhost", "127.0.0.1"}
    context = ssl.create_default_context(cafile=os.environ["BS_E2E_CA"])

    def request(method, path, body=None, token=None, status=200):
        headers = {"Accept": "application/json"}
        data = None
        if body is not None:
            data = json.dumps(body).encode()
            headers["Content-Type"] = "application/json"
        if token:
            headers["Authorization"] = "Bearer " + token
        req = urllib.request.Request(origin + "/api/v1" + path, data=data, headers=headers, method=method)
        try:
            response = urllib.request.urlopen(req, context=context, timeout=15)
        except urllib.error.HTTPError as error:
            response = error
        with response:
            payload = response.read()
            value = json.loads(payload) if payload else None
            # Successful responses may carry credentials. Only error codes appear in diagnostics.
            code = value.get("error", {}).get("code") if isinstance(value, dict) else None
            assert response.status == status, (method, path, response.status, code)
            return value
    return request


def received_code(address):
    base = os.environ.get("BS_E2E_MAIL", "http://127.0.0.1:8025")
    assert urllib.parse.urlsplit(base).hostname in {"127.0.0.1", "localhost"}
    search = urllib.parse.urlencode({"query": "to:" + address})
    for _ in range(20):
        with urllib.request.urlopen(base + "/api/v1/search?" + search, timeout=5) as response:
            messages = json.load(response)["messages"]
        if messages:
            with urllib.request.urlopen(base + "/api/v1/message/" + messages[0]["ID"], timeout=5) as response:
                return re.search(r"\b\d{6}\b", json.load(response)["Text"]).group()
        time.sleep(0.25)
    pytest.fail("No OTP letter arrived in local Mailpit")


def test_ft1_ft5_registration_and_group(api):
    address = f"acceptance-{uuid4().hex}@student.mai.demo"
    version = api("GET", "/consent")["consent_version"]
    api("POST", "/auth/register/code", {"email": address, "consent": True})
    data = {"email": address, "code": received_code(address), "password": secrets.token_hex(18),
            "full_name": "Acceptance Student", "consent": True, "consent_version": version}
    api("POST", "/auth/register", dict(data, consent_version="obsolete"), status=409)
    session = api("POST", "/auth/register", data, status=201)["token"]
    groups = api("GET", "/groups", token=session)["items"]
    group = next(row for row in groups if row["number"] == "М8О-101Б-26")
    student = api("POST", "/me/student", {"group_id": group["id"]}, session, status=201)
    assert student["student_id"] == api("GET", "/me", token=session)["id"]
    assert api("GET", "/student/balance", token=session)["balance"] == "0"
    api("GET", "/shop/products", token=session, status=403)
    api("POST", "/auth/logout", token=session, status=204)
    api("GET", "/me", token=session, status=401)


def test_k4_purchase_issue_return(api):
    password = Path(os.environ["BS_E2E_PASSWORD_FILE"]).read_text().strip()

    def login(local, domain):
        return api("POST", "/auth/login", {"email": local + "@" + domain, "password": password})["token"]

    student = login("ivanova.as", "student.mai.demo")
    employee = login("morozova.sv", "staff.mai.demo")
    before = int(api("GET", "/student/balance", token=student)["balance"])
    assert before > 0
    catalog = api("GET", "/showcase", token=student)["items"]
    item = next(p for p in catalog if p["name"] == "Наклейка «Крылья МАИ»")
    purchase = {"product_id": item["id"], "expected_price": item["price"], "idempotency_key": str(uuid4())}
    order = api("POST", "/student/orders", purchase, student, status=201)
    retry = api("POST", "/student/orders", purchase, student)
    assert retry["order_id"] == order["order_id"] and retry["operation_id"] == order["operation_id"]
    order_id = order["order_id"]
    match = api("GET", "/shop/orders/by-code/" + order["pickup_code"].lower(), token=employee)
    assert match["id"] == order_id and match["status"] == "placed"
    assert api("POST", f"/shop/orders/{order_id}/issue", token=employee)["revision"] == 2
    key = {"idempotency_key": str(uuid4())}
    refund = api("POST", f"/shop/orders/{order_id}/return", key, employee)
    assert api("POST", f"/shop/orders/{order_id}/return", key, employee)["operation_id"] == refund["operation_id"]
    assert [event["status"] for event in refund["events"]] == ["placed", "issued", "returned"]
    assert int(api("GET", "/student/balance", token=student)["balance"]) == before


def test_ft12_ft13_teacher_history(api):
    password = Path(os.environ["BS_E2E_PASSWORD_FILE"]).read_text().strip()
    email = "petrov.iv" + "@staff.mai.demo"
    token = api("POST", "/auth/login", {"email": email, "password": password})["token"]
    today = datetime.now(ZoneInfo("Europe/Moscow")).date()
    # Sunday is omitted by the historical data set.
    for days in (1, 2):
        lessons = api("GET", "/teacher/lessons?date=" + str(today - timedelta(days=days)), token=token)["items"]
        if lessons:
            break
    assert lessons
    lesson_id = lessons[0]["id"]
    roster = api("GET", "/teacher/lessons/" + lesson_id + "/attendance", token=token)
    assert not roster["can_edit"] and roster["marks"]
    assert isinstance(roster["attendance_version"], str)


def test_bp22_full_reversal_can_create_debt(api):
    """Late corrections are available in the morning and after midnight too."""
    password = Path(os.environ["BS_E2E_PASSWORD_FILE"]).read_text().strip()
    staff_domain = "staff.mai.demo"

    def employee(name):
        return api("POST", "/auth/login", {"email": name + "@" + staff_domain,
                                           "password": password})["token"]

    teacher, admin, shop = (employee(name) for name in ("petrov.iv", "admin", "morozova.sv"))
    address = f"debt-{uuid4().hex}@student.mai.demo"
    version = api("GET", "/consent")["consent_version"]
    api("POST", "/auth/register/code", {"email": address, "consent": True})
    session = api("POST", "/auth/register",
                  {"email": address, "code": received_code(address), "password": secrets.token_hex(18),
                   "full_name": "Debt Student", "consent": True, "consent_version": version},
                  status=201)["token"]
    groups = api("GET", "/groups", token=session)["items"]
    group = next(row for row in groups if row["number"] == "М8О-101Б-26")
    student_id = api("POST", "/me/student", {"group_id": group["id"]}, session, status=201)["student_id"]
    today = datetime.now(ZoneInfo("Europe/Moscow")).date()
    for days in (1, 2):
        lessons = api("GET", "/teacher/lessons?date=" + str(today - timedelta(days=days)), token=teacher)["items"]
        if lessons:
            break
    lesson = lessons[0]["id"]
    path = "/admin/lessons/" + lesson
    revision = api("GET", path + "/attendance", token=admin)["attendance_version"]
    mark = {"expected_version": revision, "student_id": student_id, "group_id": int(group["id"]),
            "status": "present", "amount": "10", "idempotency_key": str(uuid4()), "reason": "Control case"}
    result = api("POST", path + "/attendance-corrections", mark, admin)
    assert api("GET", "/student/balance", token=session)["balance"] == "10"
    product = next(p for p in api("GET", "/showcase", token=session)["items"] if p["name"] == "Кружка МАИ")
    order = api("POST", "/student/orders", {"product_id": product["id"], "expected_price": "8",
                "idempotency_key": str(uuid4())}, session, status=201)
    api("POST", "/shop/orders/" + order["id"] + "/issue", token=shop)
    reversal = dict(mark, status="absent", expected_version=result["attendance_version"],
                    idempotency_key=str(uuid4()))
    del reversal["amount"]
    api("POST", path + "/attendance-corrections", reversal, admin)
    balance = api("GET", "/student/balance", token=session)
    assert (balance["balance"], balance["available"], balance["debt"]) == ("-8", "0", "8")
    api("POST", "/shop/orders/" + order["id"] + "/return", {"idempotency_key": str(uuid4())}, shop)
    assert api("GET", "/student/balance", token=session)["balance"] == "0"
    movements = api("GET", "/student/movements", token=session)["items"]
    assert sorted(int(m["amount"]) for m in movements) == [-10, -8, 8, 10]


def test_ft17_product_photo_replacement(api):
    origin = os.environ["BS_E2E_URL"]
    tls = ssl.create_default_context(cafile=os.environ["BS_E2E_CA"])
    password = Path(os.environ["BS_E2E_PASSWORD_FILE"]).read_text().strip()
    token = api("POST", "/auth/login", {"email": "morozova.sv" + "@staff.mai.demo", "password": password})["token"]
    png = (Path(__file__).resolve().parents[1] / "ops/mug.png").read_bytes()
    boundary = uuid4().hex

    def upload(method, path, photo, fields, status):
        parts = []
        for name, value in fields.items():
            parts.append(f'--{boundary}\r\nContent-Disposition: form-data; name="{name}"\r\n\r\n{value}\r\n'.encode())
        parts.append(f'--{boundary}\r\nContent-Disposition: form-data; name="photo"; filename="item.png"\r\n'
                     'Content-Type: image/png\r\n\r\n'.encode() + photo)
        parts.append(f"\r\n--{boundary}--\r\n".encode())
        request = urllib.request.Request(origin + "/api/v1" + path, data=b"".join(parts), method=method,
                                         headers={"Content-Type": "multipart/form-data; boundary=" + boundary,
                                                  "Authorization": "Bearer " + token})
        try:
            response = urllib.request.urlopen(request, context=tls, timeout=15)
        except urllib.error.HTTPError as error:
            response = error
        with response:
            assert response.status == status
            return json.load(response)

    product = upload("POST", "/shop/products", png, {"name": "Photo " + uuid4().hex, "description": "Fixture",
                     "price": "8", "stock": "1", "on_sale": "false"}, 201)
    path = "/shop/products/" + product["id"] + "/photo"
    upload("PUT", path, b"invalid image", {}, 422)
    updated = upload("PUT", path, png, {}, 200)
    assert updated["photo_url"] != product["photo_url"]
    for url in (product["photo_url"], updated["photo_url"]):
        with urllib.request.urlopen(origin + url, context=tls, timeout=15) as photo:
            assert photo.headers.get_content_type() == "image/png"
            assert photo.read() == png
