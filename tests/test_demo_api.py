"""Acceptance checks for an isolated local Compose project with BS_DATASET=demo.

Set BS_E2E_URL, BS_E2E_CA and BS_E2E_PASSWORD_FILE for that project. Mailpit is
queried only on loopback. A unique fictional student and product are created.
"""
import json
import os
import re
import secrets
import time
import urllib.parse
import urllib.request
from datetime import datetime, timedelta
from pathlib import Path
from uuid import uuid4
from zoneinfo import ZoneInfo

import pytest
import requests


pytestmark = pytest.mark.e2e


@pytest.fixture(scope="module")
def http_session():
    """Reuse one verified HTTPS connection pool for the module's API calls."""
    origin = os.environ.get("BS_E2E_URL")
    if not origin:
        pytest.skip("set BS_E2E_URL to a disposable local demo")
    assert urllib.parse.urlsplit(origin).hostname in {"localhost", "127.0.0.1"}

    session = requests.Session()
    session.verify = os.environ["BS_E2E_CA"]
    session.trust_env = False
    session.headers.update({"Accept": "application/json"})
    try:
        yield session
    finally:
        session.close()


@pytest.fixture(scope="module")
def api(http_session):
    origin = os.environ["BS_E2E_URL"].rstrip("/")

    def request(method, path, body=None, token=None, status=200):
        headers = {}
        if token:
            headers["Authorization"] = "Bearer " + token
        kwargs = {
            "headers": headers,
            "timeout": 15,
            "allow_redirects": False,
        }
        if body is not None:
            kwargs["json"] = body
        response = http_session.request(method, origin + "/api/v1" + path, **kwargs)
        payload = response.content
        value = response.json() if payload else None
        code = value.get("error", {}).get("code") if isinstance(value, dict) else None
        assert response.status_code == status, (method, path, response.status_code, code)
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

    profile = api("GET", "/me", token=session)
    assert profile["student_id"] is None
    assert profile["roles"] == []
    api("GET", "/student/balance", token=session, status=403)
    api("GET", "/showcase", token=session, status=403)
    api("POST", "/student/orders", {
        "product_id": "1", "expected_price": "1", "idempotency_key": str(uuid4())
    }, session, status=403)

    teacher = demo_login(api, "petrov.iv", "staff.mai.demo")
    ungrouped_lesson = None
    today = datetime.now(ZoneInfo("Europe/Moscow")).date()
    for offset in range(1, 14):
        rows = api(
            "GET", f"/teacher/lessons?date={(today - timedelta(days=offset)).isoformat()}",
            token=teacher,
        )["items"]
        ungrouped_lesson = next((row for row in rows if "М8О-101Б-26" in row["group_numbers"]), None)
        if ungrouped_lesson:
            break
    assert ungrouped_lesson is not None, "demo timetable must contain a group 101 lesson"
    ungrouped_roster = api(
        "GET", f"/teacher/lessons/{ungrouped_lesson['id']}/attendance", token=teacher
    )
    assert all(mark["student_id"] != profile["id"] for mark in ungrouped_roster["marks"])

    faculties = api("GET", "/faculties", token=session)["items"]
    assert faculties
    groups = api("GET", "/groups", token=session)["items"]
    group = next(row for row in groups if row["number"] == "М8О-101Б-26")
    filtered = api("GET", f"/groups?faculty_id={group['faculty_id']}&course=1", token=session)["items"]
    assert group in filtered
    assert all(row["faculty_id"] == group["faculty_id"] and row["course"] == 1 for row in filtered)

    student = api("POST", "/me/student", {"group_id": group["id"]}, session, status=201)
    assert student["student_id"] == api("GET", "/me", token=session)["id"]
    assert api("GET", "/student/balance", token=session)["balance"] == "0"
    api("POST", "/me/student", {"group_id": group["id"]}, session, status=409)
    api("GET", "/shop/products", token=session, status=403)
    api("POST", "/auth/logout", token=session, status=204)
    api("GET", "/me", token=session, status=401)


def test_k4_purchase_issue_return(api):
    password = Path(os.environ["BS_E2E_PASSWORD_FILE"]).read_text().strip()

    def login(local, domain):
        return api("POST", "/auth/login", {"email": local + "@" + domain, "password": password})["token"]

    student = login("ivanova.as", "student.mai.demo")
    employee = login("morozova.sv", "staff.mai.demo")
    other_student = login("alekseev.mi", "student.mai.demo")
    before = int(api("GET", "/student/balance", token=student)["balance"])
    assert before > 0
    catalog = api("GET", "/showcase", token=student)["items"]
    item = next(p for p in catalog if p["name"] == "Наклейка «Крылья МАИ»")
    purchase = {"product_id": item["id"], "expected_price": item["price"], "idempotency_key": str(uuid4())}
    order = api("POST", "/student/orders", purchase, student, status=201)
    retry = api("POST", "/student/orders", purchase, student)
    assert retry["order_id"] == order["order_id"] and retry["operation_id"] == order["operation_id"]
    order_id = order["order_id"]

    own_orders = api("GET", "/student/orders", token=student)["items"]
    foreign_orders = api("GET", "/student/orders", token=other_student)["items"]
    assert any(row["id"] == order_id for row in own_orders)
    assert all(row["id"] != order_id for row in foreign_orders)
    api("GET", f"/student/orders/{order_id}", token=other_student, status=404)

    api("GET", "/shop/orders/by-code/INVALID0", token=employee, status=404)
    match = api("GET", "/shop/orders/by-code/" + order["pickup_code"].lower(), token=employee)
    assert match["id"] == order_id and match["status"] == "placed"
    assert match["student_name"] and match["group_number"]
    assert match["purchase_price"] == item["price"]
    issued = api("POST", f"/shop/orders/{order_id}/issue", token=employee)
    assert issued["revision"] == 2
    repeated_issue = api("POST", f"/shop/orders/{order_id}/issue", token=employee)
    assert repeated_issue["revision"] == 2
    key = {"idempotency_key": str(uuid4())}
    refund = api("POST", f"/shop/orders/{order_id}/return", key, employee)
    assert api("POST", f"/shop/orders/{order_id}/return", key, employee)["operation_id"] == refund["operation_id"]
    assert [event["status"] for event in refund["events"]] == ["placed", "issued", "returned"]
    bad_repeat_return = api(
        "POST", f"/shop/orders/{order_id}/return", {"idempotency_key": str(uuid4())},
        employee, status=409,
    )
    assert bad_repeat_return["error"]["code"] == "order_bad_state"
    assert int(api("GET", "/student/balance", token=student)["balance"]) == before
    after_return = api("GET", f"/student/orders/{order_id}", token=student)
    assert after_return["status"] == "returned" and after_return["purchase_price"] == item["price"]


def test_ft12_ft13_teacher_history(api):
    password = Path(os.environ["BS_E2E_PASSWORD_FILE"]).read_text().strip()
    email = "petrov.iv" + "@staff.mai.demo"
    token = api("POST", "/auth/login", {"email": email, "password": password})["token"]
    today = datetime.now(ZoneInfo("Europe/Moscow")).date()
    for days in (1, 2):
        lessons = api("GET", "/teacher/lessons?date=" + str(today - timedelta(days=days)), token=token)["items"]
        if lessons:
            break
    assert lessons
    lesson_id = lessons[0]["id"]
    roster = api("GET", "/teacher/lessons/" + lesson_id + "/attendance", token=token)
    assert not roster["can_edit"] and roster["marks"]
    assert isinstance(roster["attendance_version"], str)

    other_teacher = demo_login(api, "sokolova.ma", "staff.mai.demo")
    same_day_petrov = api("GET", "/teacher/lessons?date=" + str(today - timedelta(days=days)), token=token)["items"]
    same_day_sokolova = api(
        "GET", "/teacher/lessons?date=" + str(today - timedelta(days=days)), token=other_teacher
    )["items"]
    assert all(row["id"] != lesson_id for row in same_day_sokolova)
    if same_day_sokolova:
        foreign_id = same_day_sokolova[0]["id"]
        assert all(row["id"] != foreign_id for row in same_day_petrov)
        api("GET", "/teacher/lessons/" + foreign_id + "/attendance", token=token, status=403)
    api("GET", "/teacher/lessons/" + lesson_id + "/attendance", token=other_teacher, status=403)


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
    lesson = None
    for days in (1, 2, 3, 4, 5, 6, 7):
        lessons = api("GET", "/teacher/lessons?date=" + str(today - timedelta(days=days)), token=teacher)["items"]
        lesson = next((row for row in lessons if group["number"] in row["group_numbers"]), None)
        if lesson:
            break
    assert lesson is not None, "teacher schedule must contain a previous lesson for the selected group"
    lesson = lesson["id"]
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

    stock_before = next(row for row in api("GET", "/shop/products", token=shop)["items"]
                        if row["id"] == product["id"])["stock"]
    denied = api(
        "POST", "/student/orders",
        {"product_id": product["id"], "expected_price": "8", "idempotency_key": str(uuid4())},
        session, status=409,
    )
    assert denied["error"]["code"] == "insufficient_points"
    assert api("GET", "/student/balance", token=session)["balance"] == "-8"
    assert next(row for row in api("GET", "/shop/products", token=shop)["items"]
                if row["id"] == product["id"])["stock"] == stock_before

    second_lesson = None
    for days in (1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13):
        rows = api("GET", "/teacher/lessons?date=" + str(today - timedelta(days=days)), token=teacher)["items"]
        second_lesson = next(
            (row for row in rows if row["id"] != lesson and group["number"] in row["group_numbers"]),
            None,
        )
        if second_lesson:
            break
    assert second_lesson is not None
    second_path = "/admin/lessons/" + second_lesson["id"]
    second_revision = api("GET", second_path + "/attendance", token=admin)["attendance_version"]
    api(
        "POST", second_path + "/attendance-corrections",
        {"expected_version": second_revision, "student_id": student_id, "group_id": int(group["id"]),
         "status": "present", "amount": "8", "idempotency_key": str(uuid4()),
         "reason": "New attendance repays debt"},
        admin,
    )
    assert api("GET", "/student/balance", token=session)["balance"] == "0"
    movements = api("GET", "/student/movements", token=session)["items"]
    assert sorted(int(m["amount"]) for m in movements) == [-10, -8, 8, 10]



def register_demo_student(api, full_name="Pytest Student"):
    """Register a unique student through OTP and return (email, token, profile)."""
    email = f"pytest-{uuid4().hex}@student.mai.demo"
    consent_version = api("GET", "/consent")["consent_version"]
    api("POST", "/auth/register/code", {"email": email, "consent": True})
    result = api(
        "POST",
        "/auth/register",
        {
            "email": email,
            "code": received_code(email),
            "password": secrets.token_urlsafe(24),
            "full_name": full_name,
            "consent": True,
            "consent_version": consent_version,
        },
        status=201,
    )
    token = result["token"]
    return email, token, api("GET", "/me", token=token)


def test_ba_reg_02_reject_invalid_domain(api):
    admin = demo_login(api, "admin", "staff.mai.demo")
    invalid_email = f"external-{uuid4().hex}@example.com"
    invalid = api(
        "POST",
        "/auth/register/code",
        {"email": invalid_email, "consent": True},
        status=422,
    )
    assert invalid["error"]["code"] == "email_domain_not_allowed"
    assert api("GET", "/admin/users?q=" + urllib.parse.quote(invalid_email), token=admin)["items"] == []


def test_ba_reg_04_teacher_temporary_password_and_onboarding(api):
    admin = demo_login(api, "admin", "staff.mai.demo")
    teachers = api("GET", "/admin/teachers?page_size=100", token=admin)["items"]
    unlinked = next(
        (row for row in teachers if row["teacher_guid"] and row["user_id"] is None),
        None,
    )

    if unlinked is not None:
        email = f"onboarding-{uuid4().hex}@staff.mai.demo"
        created = api(
            "POST",
            "/admin/teachers",
            {
                "teacher_guid": unlinked["teacher_guid"],
                "email": email,
                "full_name": "Pytest Teacher",
            },
            admin,
            status=201,
        )
        teacher_id = created["teacher_id"]
        temporary_password = created["temporary_password"]
    else:
        users = api(
            "GET",
            "/admin/users?q=orlov.ds%40staff.mai.demo&page_size=100",
            token=admin,
        )["items"]
        pending_teacher = next(
            (
                row for row in users
                if row["teacher_id"]
                and "teacher" in row["roles"]
                and row["must_change_password"]
            ),
            None,
        )
        if pending_teacher is None:
            pytest.skip(
                "Demo fixture has no unlinked or first-login teacher; "
                "run against a fresh demo dataset (Go onboarding integration "
                "test covers the service flow independently)."
            )
        teacher_id = pending_teacher["teacher_id"]
        email = pending_teacher["email"]
        issued = api(
            "POST",
            f"/admin/teachers/{teacher_id}/temporary-password",
            {"reason": "Проверка первого входа преподавателя"},
            admin,
        )
        temporary_password = issued["temporary_password"]

    assert temporary_password
    pending = api("POST", "/auth/login", {"email": email, "password": temporary_password})
    assert pending["onboarding_required"] is True
    token = pending["token"]
    onboarding = api("GET", "/auth/onboarding", token=token)
    assert onboarding["must_change_password"] is True
    blocked = api("GET", "/teacher/lessons?date=" + datetime.now(ZoneInfo("Europe/Moscow")).date().isoformat(),
                  token=token, status=403)
    assert blocked["error"]["code"] == "onboarding_required"

    permanent_password = secrets.token_urlsafe(24)
    completed = api(
        "POST",
        "/auth/onboarding",
        {
            "new_password": permanent_password,
            "consent": True,
            "consent_version": onboarding["consent_version"],
        },
        token,
    )
    assert completed["onboarding_required"] is False
    profile = api("GET", "/me", token=completed["token"])
    assert "teacher" in profile["roles"]
    assert profile["teacher_id"] == teacher_id

    today = datetime.now(ZoneInfo("Europe/Moscow")).date()
    own_lessons = []
    lesson_date = None
    for offset in range(1, 14):
        candidate = today + timedelta(days=offset)
        rows = api("GET", f"/teacher/lessons?date={candidate.isoformat()}", token=completed["token"])["items"]
        if rows:
            own_lessons = rows
            lesson_date = candidate
            break
    assert own_lessons, "the linked demo teacher should have an upcoming timetable entry"
    other_teacher = demo_login(api, "petrov.iv", "staff.mai.demo")
    foreign = api("GET", f"/teacher/lessons?date={lesson_date.isoformat()}", token=other_teacher)["items"]
    if foreign:
        api("GET", "/teacher/lessons/" + foreign[0]["id"] + "/attendance",
            token=completed["token"], status=403)


def test_ba_acc_01_role_matrix_and_no_role_user(api):
    student = demo_login(api, "ivanova.as", "student.mai.demo")
    teacher = demo_login(api, "petrov.iv", "staff.mai.demo")
    shop = demo_login(api, "morozova.sv", "staff.mai.demo")
    student_shop = demo_login(api, "belov.ka", "student.mai.demo")

    # Student-only account.
    assert api("GET", "/student/balance", token=student)["balance"] is not None
    api("GET", "/student/movements", token=student)
    api("GET", "/student/attendance", token=student)
    api("GET", "/showcase", token=student)
    api("GET", "/student/orders", token=student)
    api("GET", "/teacher/lessons", token=student, status=403)
    api("GET", "/shop/products", token=student, status=403)

    # Teacher-only account.
    api("GET", "/teacher/lessons", token=teacher)
    api("GET", "/student/balance", token=teacher, status=403)
    api("GET", "/shop/products", token=teacher, status=403)

    # Shop-only account.
    api("GET", "/shop/products", token=shop)
    api("GET", "/student/balance", token=shop, status=403)
    api("GET", "/showcase", token=shop, status=403)

    assert "shop" in api("GET", "/me", token=student_shop)["roles"]
    api("GET", "/student/balance", token=student_shop)
    api("GET", "/shop/products", token=student_shop)

    admin = demo_login(api, "admin", "staff.mai.demo")
    api("GET", "/admin/users", token=admin)

    _, no_role, profile = register_demo_student(api, "No Role Student")
    assert profile["roles"] == [] and profile["student_id"] is None
    api("GET", "/student/balance", token=no_role, status=403)
    api("GET", "/teacher/lessons", token=no_role, status=403)
    api("GET", "/shop/products", token=no_role, status=403)
    api("GET", "/admin/users", token=no_role, status=403)


def test_ba_adm_01_assign_role_update_parameter_and_audit(api, multipart_api, request):
    admin = demo_login(api, "admin", "staff.mai.demo")
    admin_id = api("GET", "/me", token=admin)["id"]
    teacher = demo_login(api, "petrov.iv", "staff.mai.demo")
    email, student, profile = register_demo_student(api, "Audit Scenario Student")
    groups = api("GET", "/groups", token=student)["items"]
    group = next(row for row in groups if row["number"] == "М8О-101Б-26")
    enrollment = api("POST", "/me/student", {"group_id": group["id"]}, student, status=201)
    student_id = enrollment["student_id"]

    forbidden = api("PUT", f"/admin/users/{student_id}/roles/shop", token=student, status=403)
    assert forbidden["error"]["code"] == "forbidden"

    today = datetime.now(ZoneInfo("Europe/Moscow")).date()
    lesson = None
    for offset in range(1, 14):
        date = today - timedelta(days=offset)
        lessons = api("GET", f"/teacher/lessons?date={date.isoformat()}", token=teacher)["items"]
        lesson = next((row for row in lessons if group["number"] in row["group_numbers"]), None)
        if lesson:
            break
    assert lesson is not None, "demo timetable must contain a previous lesson for the selected group"
    sheet = api("GET", "/admin/lessons/" + lesson["id"] + "/attendance", token=admin)
    correction = api(
        "POST",
        "/admin/lessons/" + lesson["id"] + "/attendance-corrections",
        {
            "expected_version": sheet["attendance_version"],
            "student_id": student_id,
            "group_id": int(group["id"]),
            "status": "present",
            "amount": "1",
            "idempotency_key": str(uuid4()),
            "reason": "Initial role acceptance fixture",
        },
        admin,
    )
    assert api("GET", "/student/balance", token=student)["balance"] == "1"

    old_rate = next(row["value"] for row in api("GET", "/admin/parameters", token=admin)["items"]
                    if row["code"] == "points_per_lesson")
    request.addfinalizer(
        lambda: api("PUT", "/admin/parameters/points_per_lesson", {"value": old_rate}, admin)
    )
    api("PUT", "/admin/parameters/points_per_lesson", {"value": "2"}, admin)
    parameters = api("GET", "/admin/parameters", token=admin)["items"]
    rate_row = next(row for row in parameters if row["code"] == "points_per_lesson")
    assert rate_row["value"] == "2" and rate_row["updated_by"] == admin_id
    assert rate_row["updated_at"]

    second_lesson = None
    for offset in range(1, 14):
        date = today - timedelta(days=offset)
        lessons = api("GET", f"/teacher/lessons?date={date.isoformat()}", token=teacher)["items"]
        candidate = next((row for row in lessons
                          if group["number"] in row["group_numbers"] and row["id"] != lesson["id"]), None)
        if candidate:
            second_lesson = candidate
            break
    assert second_lesson is not None
    second_sheet = api("GET", "/admin/lessons/" + second_lesson["id"] + "/attendance", token=admin)
    api(
        "POST",
        "/admin/lessons/" + second_lesson["id"] + "/attendance-corrections",
        {
            "expected_version": second_sheet["attendance_version"],
            "student_id": student_id,
            "group_id": int(group["id"]),
            "status": "present",
            "amount": "2",
            "idempotency_key": str(uuid4()),
            "reason": "New rate acceptance fixture",
        },
        admin,
    )
    movements = api("GET", "/student/movements?kind=attendance", token=student)
    assert sorted(int(row["amount"]) for row in movements["items"]) == [1, 2]
    assert api("GET", "/student/balance", token=student)["balance"] == "3"

    assigned = api("PUT", f"/admin/users/{student_id}/roles/shop", token=admin)
    assert assigned["role"] == "shop"
    current = api("GET", "/me", token=student)
    assert "shop" in current["roles"]
    api("GET", "/shop/products", token=student)

    role_audit = api("GET", "/admin/audit?table_name=user_roles&page_size=100", token=admin)["items"]
    role_record = next(
        row for row in role_audit
        if str(row["record_id"]).startswith(str(student_id) + ":")
        and row["new_value"] is not None
        and str(row["new_value"].get("user_id")) == str(student_id)
    )
    assert str(role_record["user_id"]) == str(admin_id)
    assert role_record["action"] == "INSERT"
    assert role_record["changed_at"]
    assert role_record["new_value"].get("role_id") is not None

    parameter_audit = api(
        "GET", "/admin/audit?table_name=parameters&record_id=points_per_lesson&page_size=100", token=admin
    )["items"]
    parameter_record = next(row for row in parameter_audit
                            if row["new_value"] and row["new_value"].get("value") == "2")
    assert parameter_record["old_value"]["value"] == old_rate
    assert str(parameter_record["user_id"]) == str(admin_id)
    assert parameter_record["action"] == "UPDATE"
    assert parameter_record["changed_at"]

    product = multipart_api(
        "POST", "/shop/products",
        {"name": "Self issue " + uuid4().hex, "description": "BA-ORD-01", "price": "3",
         "stock": "1", "on_sale": "true"},
        student, status=201,
    )
    order = api(
        "POST", "/student/orders",
        {"product_id": product["id"], "expected_price": "3", "idempotency_key": str(uuid4())},
        student, status=201,
    )
    api("POST", f"/shop/orders/{order['order_id']}/issue", token=student, status=403)
    unchanged = api("GET", f"/student/orders/{order['order_id']}", token=student)
    assert unchanged["status"] == "placed"

    api("PUT", "/admin/parameters/points_per_lesson", {"value": old_rate}, admin)


def test_ba_shop_02_purchase_at_exact_balance_and_full_issue(api, multipart_api):
    """The last exact-price balance point buys a product and the shop issues it."""
    student = demo_login(api, "ivanova.as", "student.mai.demo")
    shop = demo_login(api, "morozova.sv", "staff.mai.demo")
    balance = int(api("GET", "/student/balance", token=student)["balance"])
    assert balance > 0

    product = multipart_api(
        "POST", "/shop/products",
        {"name": "Exact balance " + uuid4().hex, "description": "BA-SHOP-02 / BA-E2E-02",
         "price": str(balance), "stock": "1", "on_sale": "true"},
        shop, status=201,
    )
    assert any(row["id"] == product["id"] for row in api("GET", "/showcase", token=student)["items"])

    order = api(
        "POST", "/student/orders",
        {"product_id": product["id"], "expected_price": str(balance), "idempotency_key": str(uuid4())},
        student, status=201,
    )
    assert order["pickup_code"]
    assert int(api("GET", "/student/balance", token=student)["balance"]) == 0
    product_after_purchase = next(
        row for row in api("GET", "/shop/products", token=shop)["items"]
        if row["id"] == product["id"]
    )
    assert product_after_purchase["stock"] == 0
    assert order["purchase_price"] == str(balance)

    lookup = api("GET", "/shop/orders/by-code/" + order["pickup_code"], token=shop)
    assert lookup["student_id"] == api("GET", "/me", token=student)["id"]
    assert lookup["status"] == "placed"
    issued = api("POST", f"/shop/orders/{order['order_id']}/issue", token=shop)
    assert issued["status"] == "issued"
    assert issued["revision"] == 2
    owner_view = api("GET", f"/student/orders/{order['order_id']}", token=student)
    assert owner_view["status"] == "issued"
    assert owner_view["purchase_price"] == str(balance)

    api("PATCH", f"/shop/products/{product['id']}", {"on_sale": False}, shop)

    returned = api(
        "POST", f"/shop/orders/{order['order_id']}/return",
        {"idempotency_key": str(uuid4())}, shop,
    )
    assert returned["status"] == "returned"
    assert int(api("GET", "/student/balance", token=student)["balance"]) == balance
    returned_product = next(
        row for row in api("GET", "/shop/products", token=shop)["items"]
        if row["id"] == product["id"]
    )
    assert returned_product["stock"] == 1 and returned_product["on_sale"] is False


def test_ba_shop_03_reject_insufficient_stock_and_off_sale(api, multipart_api):
    student = demo_login(api, "ivanova.as", "student.mai.demo")
    shop = demo_login(api, "morozova.sv", "staff.mai.demo")
    balance_before = int(api("GET", "/student/balance", token=student)["balance"])

    expensive = multipart_api(
        "POST", "/shop/products",
        {"name": "Expensive " + uuid4().hex, "description": "Insufficient balance", "price": "999999",
         "stock": "2", "on_sale": "true"},
        shop, status=201,
    )
    response = api(
        "POST", "/student/orders",
        {"product_id": expensive["id"], "expected_price": "999999", "idempotency_key": str(uuid4())},
        student, status=409,
    )
    assert response["error"]["code"] == "insufficient_points"

    empty = multipart_api(
        "POST", "/shop/products",
        {"name": "Empty " + uuid4().hex, "description": "No stock", "price": "1",
         "stock": "0", "on_sale": "true"},
        shop, status=201,
    )
    response = api(
        "POST", "/student/orders",
        {"product_id": empty["id"], "expected_price": "1", "idempotency_key": str(uuid4())},
        student, status=409,
    )
    assert response["error"]["code"] == "out_of_stock"

    hidden = multipart_api(
        "POST", "/shop/products",
        {"name": "Hidden " + uuid4().hex, "description": "Off sale", "price": "1",
         "stock": "2", "on_sale": "false"},
        shop, status=201,
    )
    response = api(
        "POST", "/student/orders",
        {"product_id": hidden["id"], "expected_price": "1", "idempotency_key": str(uuid4())},
        student, status=409,
    )
    assert response["error"]["code"] == "product_not_on_sale"

    catalog = api("GET", "/shop/products?page_size=100", token=shop)["items"]
    assert next(row for row in catalog if row["id"] == empty["id"])["stock"] == 0
    showcase = api("GET", "/showcase?page_size=100", token=student)["items"]
    assert any(row["id"] == empty["id"] and row["stock"] == 0 for row in showcase)
    assert all(row["id"] != hidden["id"] for row in showcase)
    assert int(api("GET", "/student/balance", token=student)["balance"]) == balance_before
    assert next(row for row in catalog if row["id"] == expensive["id"])["stock"] == 2


def test_ba_ord_04_expired_return_is_rejected(api, multipart_api):
    admin = demo_login(api, "admin", "staff.mai.demo")
    student = demo_login(api, "ivanova.as", "student.mai.demo")
    shop = demo_login(api, "morozova.sv", "staff.mai.demo")
    old_days = next(row["value"] for row in api("GET", "/admin/parameters", token=admin)["items"]
                    if row["code"] == "return_days")
    try:
        api("PUT", "/admin/parameters/return_days", {"value": "0"}, admin)
        product = multipart_api(
            "POST", "/shop/products",
            {"name": "Expired " + uuid4().hex, "description": "Return expiry", "price": "1",
             "stock": "1", "on_sale": "true"},
            shop, status=201,
        )
        before = int(api("GET", "/student/balance", token=student)["balance"])
        assert before >= 1
        order = api(
            "POST", "/student/orders",
            {"product_id": product["id"], "expected_price": "1", "idempotency_key": str(uuid4())},
            student, status=201,
        )
        api("POST", f"/shop/orders/{order['order_id']}/issue", token=shop)
        view = api("GET", f"/student/orders/{order['order_id']}", token=student)
        assert view["return_deadline"] is not None
        response = api(
            "POST", f"/shop/orders/{order['order_id']}/return",
            {"idempotency_key": str(uuid4())}, shop, status=409,
        )
        assert response["error"]["code"] == "return_expired"
        after = api("GET", "/student/balance", token=student)
        assert int(after["balance"]) == before - 1
        catalog = api("GET", "/shop/products?page_size=100", token=shop)["items"]
        assert next(row for row in catalog if row["id"] == product["id"])["stock"] == 0
        assert api("GET", f"/student/orders/{order['order_id']}", token=student)["status"] == "issued"
    finally:
        api("PUT", "/admin/parameters/return_days", {"value": old_days}, admin)


def test_ba_pts_04_no_student_to_student_transfer_endpoint(api, http_session):
    student_a = demo_login(api, "ivanova.as", "student.mai.demo")
    student_b = demo_login(api, "alekseev.mi", "student.mai.demo")
    before_a = api("GET", "/student/balance", token=student_a)["balance"]
    before_b = api("GET", "/student/balance", token=student_b)["balance"]
    origin = os.environ["BS_E2E_URL"].rstrip("/")
    response = http_session.post(
        origin + "/api/v1/student/transfers",
        json={"to_student_id": "1", "amount": "1"},
        headers={"Authorization": "Bearer " + student_a},
        timeout=15,
        allow_redirects=False,
    )
    assert response.status_code in (404, 405)
    assert api("GET", "/student/balance", token=student_a)["balance"] == before_a
    assert api("GET", "/student/balance", token=student_b)["balance"] == before_b


def test_ba_e2e_01_new_student_registration_to_attendance_points(api):
    teacher = demo_login(api, "petrov.iv", "staff.mai.demo")
    known_absent_student = demo_login(api, "ivanova.as", "student.mai.demo")
    absent_student_id = api("GET", "/me", token=known_absent_student)["id"]
    absent_balance_before = api("GET", "/student/balance", token=known_absent_student)["balance"]
    email, student, _ = register_demo_student(api, "End To End Attendance Student")
    groups = api("GET", "/groups", token=student)["items"]
    group = next(row for row in groups if row["number"] == "М8О-101Б-26")
    enrolled = api("POST", "/me/student", {"group_id": group["id"]}, student, status=201)
    student_id = enrolled["student_id"]

    today = datetime.now(ZoneInfo("Europe/Moscow")).date()
    lessons = api("GET", f"/teacher/lessons?date={today.isoformat()}", token=teacher)["items"]
    lesson = next((row for row in lessons if group["number"] in row["group_numbers"]), None)
    if lesson is None or not lesson["can_edit"]:
        pytest.skip("the seeded same-day lesson is not currently inside the attendance window")

    sheet_path = "/teacher/lessons/" + lesson["id"] + "/attendance"
    sheet = api("GET", sheet_path, token=teacher)
    assert sheet["can_edit"]
    candidates = [mark for mark in sheet["marks"] if not mark["read_only"]]
    assert any(mark["student_id"] == student_id for mark in candidates)
    assert all(mark["student_id"] != api("GET", "/me", token=teacher)["id"] for mark in candidates)

    rate = next(row["value"] for row in api("GET", "/admin/parameters", token=demo_login(api, "admin", "staff.mai.demo"))["items"]
                if row["code"] == "points_per_lesson")
    batch = []
    absent_assigned = False
    for mark in candidates:
        status = "present"
        if mark["student_id"] == absent_student_id:
            status = "absent"
            absent_assigned = True
        batch.append({
            "student_id": mark["student_id"],
            "group_id": mark["group_id"],
            "status": status,
            "idempotency_key": str(uuid4()),
        })
    assert absent_assigned, "the seeded absent student must be in the selected attendance roster"

    incomplete = api(
        "PUT", sheet_path,
        {"expected_version": sheet["attendance_version"], "marks": batch[:-1]},
        teacher, status=409,
    )
    assert incomplete["error"]["code"] == "attendance_roster_conflict"
    unchanged = api("GET", sheet_path, token=teacher)
    assert unchanged["attendance_version"] == sheet["attendance_version"]
    assert api("GET", "/student/balance", token=student)["balance"] == "0"

    submitted = api(
        "PUT", sheet_path,
        {"expected_version": sheet["attendance_version"], "marks": batch},
        teacher,
    )
    target = next(mark for mark in submitted["marks"] if mark["student_id"] == student_id)
    assert target["status"] == "present"
    assert api("GET", "/student/balance", token=student)["balance"] == rate
    assert api("GET", "/student/balance", token=known_absent_student)["balance"] == absent_balance_before

    repeated = api(
        "PUT", sheet_path,
        {"expected_version": submitted["attendance_version"], "marks": batch},
        teacher,
    )
    assert repeated["attendance_version"] != submitted["attendance_version"]
    history = api("GET", "/student/movements?kind=attendance", token=student)
    assert history["total"] == 1
    assert api("GET", "/student/balance", token=student)["balance"] == rate

    admin = demo_login(api, "admin", "staff.mai.demo")
    old_rate = rate
    new_rate = str(int(old_rate) + 1)
    try:
        changed = [dict(mark) for mark in batch]
        changed_target = next(mark for mark in changed if mark["student_id"] == student_id)
        changed_target["status"] = "absent"
        changed_target["idempotency_key"] = str(uuid4())
        absent = api(
            "PUT", sheet_path,
            {"expected_version": repeated["attendance_version"], "marks": changed},
            teacher,
        )
        api("PUT", "/admin/parameters/points_per_lesson", {"value": new_rate}, admin)
        changed_target["status"] = "present"
        changed_target["idempotency_key"] = str(uuid4())
        present_again = api(
            "PUT", sheet_path,
            {"expected_version": absent["attendance_version"], "marks": changed},
            teacher,
        )
        assert api("GET", "/student/balance", token=student)["balance"] == new_rate
        history = api("GET", "/student/movements?kind=attendance", token=student)
        assert history["total"] == 3
        assert sorted(int(item["amount"]) for item in history["items"]) == [
            -int(old_rate), int(old_rate), int(new_rate)
        ]
        assert present_again["attendance_version"]
    finally:
        api("PUT", "/admin/parameters/points_per_lesson", {"value": old_rate}, admin)


def test_ba_att_06_admin_late_correction_is_audited(api):
    teacher = demo_login(api, "petrov.iv", "staff.mai.demo")
    admin = demo_login(api, "admin", "staff.mai.demo")
    today = datetime.now(ZoneInfo("Europe/Moscow")).date()
    old_lesson = None
    for offset in range(1, 14):
        date = today - timedelta(days=offset)
        rows = api("GET", f"/teacher/lessons?date={date.isoformat()}", token=teacher)["items"]
        if rows:
            old_lesson = rows[0]
            break
    assert old_lesson is not None
    path = "/teacher/lessons/" + old_lesson["id"] + "/attendance"
    teacher_sheet = api("GET", path, token=teacher)
    current_marks = [mark for mark in teacher_sheet["marks"] if not mark["read_only"]]
    if current_marks:
        attempted = [
            {"student_id": row["student_id"], "group_id": row["group_id"],
             "status": row["status"] or "absent", "idempotency_key": str(uuid4())}
            for row in current_marks
        ]
        locked = api(
            "PUT", path,
            {"expected_version": teacher_sheet["attendance_version"], "marks": attempted},
            teacher, status=409,
        )
        assert locked["error"]["code"] == "attendance_locked"

    admin_path = "/admin/lessons/" + old_lesson["id"] + "/attendance"
    admin_sheet = api("GET", admin_path, token=admin)
    row = next(mark for mark in admin_sheet["marks"] if not mark["read_only"])
    new_status = "absent" if row["status"] == "present" else "present"
    correction = {
        "expected_version": admin_sheet["attendance_version"],
        "student_id": row["student_id"],
        "group_id": row["group_id"],
        "status": new_status,
        "idempotency_key": str(uuid4()),
        "reason": "BA-ATT-06 late correction verification",
    }
    if new_status == "present":
        correction["amount"] = "1"
    api("POST", "/admin/lessons/" + old_lesson["id"] + "/attendance-corrections", correction, admin)
    audit = api("GET", "/admin/audit?table_name=attendances&page_size=100", token=admin)["items"]
    entry = next(item for item in audit
                 if str(item["user_id"]) == str(api("GET", "/me", token=admin)["id"])
                 and item["new_value"]
                 and item["new_value"].get("_reason") == correction["reason"])
    assert entry["changed_at"]
    # Исправление существующей отметки — UPDATE, первая отметка задним числом — INSERT.
    assert entry["action"] == ("UPDATE" if row["status"] else "INSERT")
    assert "full_name" not in entry["new_value"] and "email" not in entry["new_value"]

def test_ft17_product_photo_replacement(api, http_session):
    origin = os.environ["BS_E2E_URL"].rstrip("/")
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
        response = http_session.request(
            method,
            origin + "/api/v1" + path,
            data=b"".join(parts),
            headers={
                "Content-Type": "multipart/form-data; boundary=" + boundary,
                "Authorization": "Bearer " + token,
            },
            timeout=15,
            allow_redirects=False,
        )
        assert response.status_code == status
        return response.json()

    product = upload("POST", "/shop/products", png, {"name": "Photo " + uuid4().hex, "description": "Fixture",
                     "price": "8", "stock": "1", "on_sale": "false"}, 201)
    path = "/shop/products/" + product["id"] + "/photo"
    upload("PUT", path, b"invalid image", {}, 422)
    updated = upload("PUT", path, png, {}, 200)
    assert updated["photo_url"] != product["photo_url"]
    for url in (product["photo_url"], updated["photo_url"]):
        photo = http_session.get(origin + url, timeout=15, allow_redirects=False)
        assert photo.headers.get("Content-Type", "").split(";", 1)[0] == "image/png"
        assert photo.content == png


@pytest.fixture(scope="module")
def multipart_api(http_session):
    """Send multipart form requests through the shared HTTPS connection pool."""
    origin = os.environ["BS_E2E_URL"].rstrip("/")

    def request(method, path, fields, token, status=200):
        boundary = uuid4().hex
        parts = []
        for name, value in fields.items():
            parts.append(
                f"--{boundary}\r\n"
                f'Content-Disposition: form-data; name="{name}"\r\n\r\n'
                f"{value}\r\n".encode()
            )
        parts.append(f"--{boundary}--\r\n".encode())
        response = http_session.request(
            method,
            origin + "/api/v1" + path,
            data=b"".join(parts),
            headers={
                "Content-Type": "multipart/form-data; boundary=" + boundary,
                "Authorization": "Bearer " + token,
            },
            timeout=15,
            allow_redirects=False,
        )
        payload = response.content
        value = response.json() if payload else None
        code = value.get("error", {}).get("code") if isinstance(value, dict) else None
        assert response.status_code == status, (method, path, response.status_code, code)
        return value

    return request


def demo_password():
    return Path(os.environ["BS_E2E_PASSWORD_FILE"]).read_text().strip()


def demo_login(api, local, domain):
    return api(
        "POST",
        "/auth/login",
        {"email": local + "@" + domain, "password": demo_password()},
    )["token"]


def test_bp14_product_crud_and_stale_stock_rejection(api, multipart_api):
    """Create and update a product; stale stock updates must not overwrite data."""
    shop = demo_login(api, "morozova.sv", "staff.mai.demo")
    name = "pytest-product-" + uuid4().hex

    created = multipart_api(
        "POST",
        "/shop/products",
        {
            "name": name,
            "description": "Created by an automated acceptance test",
            "price": "3",
            "stock": "3",
            "on_sale": "true",
        },
        shop,
        status=201,
    )
    product_id = created["id"]
    assert created["name"] == name
    assert created["price"] == "3"
    assert created["stock"] == 3
    assert created["on_sale"] is True

    catalog = api("GET", "/shop/products?page_size=100", token=shop)["items"]
    assert any(item["id"] == product_id for item in catalog)

    updated_name = name + "-updated"
    updated = api(
        "PATCH",
        "/shop/products/" + product_id,
        {
            "name": updated_name,
            "description": "Updated by pytest",
            "price": "5",
            "stock": 4,
            "expected_stock": 3,
            "on_sale": True,
        },
        shop,
    )
    assert (updated["name"], updated["price"], updated["stock"]) == (updated_name, "5", 4)

    api(
        "PATCH",
        "/shop/products/" + product_id,
        {"name": "must-not-be-saved", "stock": 9, "expected_stock": 3},
        shop,
        status=409,
    )
    after_conflict = next(
        item for item in api("GET", "/shop/products", token=shop)["items"]
        if item["id"] == product_id
    )
    assert (after_conflict["name"], after_conflict["price"], after_conflict["stock"]) == (
        updated_name, "5", 4
    )

    student = demo_login(api, "ivanova.as", "student.mai.demo")

    api("PATCH", "/shop/products/" + product_id,
        {"name": "unauthorized"}, student, status=403)
    after_forbidden = next(
        item for item in api("GET", "/shop/products", token=shop)["items"]
        if item["id"] == product_id
    )
    assert after_forbidden["name"] == updated_name

    balance_before = int(api("GET", "/student/balance", token=student)["balance"])
    stock_before = after_forbidden["stock"]
    stale = api(
        "POST", "/student/orders",
        {"product_id": product_id, "expected_price": "3", "idempotency_key": str(uuid4())},
        student, status=409,
    )
    assert stale["error"]["code"] == "price_changed"
    assert int(api("GET", "/student/balance", token=student)["balance"]) == balance_before
    after_stale = next(
        item for item in api("GET", "/shop/products", token=shop)["items"]
        if item["id"] == product_id
    )
    assert after_stale["stock"] == stock_before

    hidden = api(
        "PATCH",
        "/shop/products/" + product_id,
        {"on_sale": False},
        shop,
    )
    assert hidden["on_sale"] is False
    showcase = api("GET", "/showcase", token=student)["items"]
    assert all(item["id"] != product_id for item in showcase)
    seed_catalog = api("GET", "/showcase", token=student)["items"]
    assert any(item["name"] == "Блокнот в клетку" and item["stock"] == 0 for item in seed_catalog)
    assert all(item["name"] != "Плакат «История авиации»" for item in seed_catalog)


def test_bp10_bp11_bp12_bp15_bp17_purchase_cancel_refunds_once(api):
    """A cancelled order restores both resources, including on an idempotent retry."""
    student = demo_login(api, "ivanova.as", "student.mai.demo")
    shop = demo_login(api, "morozova.sv", "staff.mai.demo")

    product = next(
        item for item in api("GET", "/shop/products", token=shop)["items"]
        if item["name"] == "Наклейка «Крылья МАИ»"
    )
    balance_before = int(api("GET", "/student/balance", token=student)["balance"])
    stock_before = product["stock"]
    price = int(product["price"])
    assert balance_before >= price
    assert stock_before > 0

    api(
        "POST",
        "/student/orders",
        {
            "product_id": product["id"],
            "expected_price": str(price + 1),
            "idempotency_key": str(uuid4()),
        },
        student,
        status=409,
    )
    assert int(api("GET", "/student/balance", token=student)["balance"]) == balance_before
    product_after_rejection = next(
        item for item in api("GET", "/shop/products", token=shop)["items"]
        if item["id"] == product["id"]
    )
    assert product_after_rejection["stock"] == stock_before

    order = api(
        "POST",
        "/student/orders",
        {
            "product_id": product["id"],
            "expected_price": str(price),
            "idempotency_key": str(uuid4()),
        },
        student,
        status=201,
    )
    order_id = order["order_id"]
    assert int(api("GET", "/student/balance", token=student)["balance"]) == balance_before - price

    cancel_key = str(uuid4())
    cancelled = api(
        "POST",
        f"/student/orders/{order_id}/cancel",
        {"idempotency_key": cancel_key},
        student,
    )
    assert cancelled["status"] == "cancelled"

    repeated = api(
        "POST",
        f"/student/orders/{order_id}/cancel",
        {"idempotency_key": cancel_key},
        student,
    )
    assert repeated["status"] == "cancelled"
    assert int(api("GET", "/student/balance", token=student)["balance"]) == balance_before
    bad_repeat_cancel = api(
        "POST", f"/student/orders/{order_id}/cancel",
        {"idempotency_key": str(uuid4())}, student, status=409,
    )
    assert bad_repeat_cancel["error"]["code"] == "order_bad_state"
    product_after_cancel = next(
        item for item in api("GET", "/shop/products", token=shop)["items"]
        if item["id"] == product["id"]
    )
    assert product_after_cancel["stock"] == stock_before

    another_student = demo_login(api, "alekseev.mi", "student.mai.demo")
    foreign_cancel = api(
        "POST", f"/student/orders/{order_id}/cancel",
        {"idempotency_key": str(uuid4())}, another_student, status=404,
    )
    assert foreign_cancel["error"]["code"] == "order_not_found"
    second_order = api(
        "POST", "/student/orders",
        {"product_id": product["id"], "expected_price": str(price), "idempotency_key": str(uuid4())},
        student, status=201,
    )
    api("POST", f"/shop/orders/{second_order['order_id']}/issue", token=shop)

    own_history = api("GET", "/student/orders", token=student)["items"]
    history_by_id = {row["id"]: row for row in own_history}
    assert history_by_id[order_id]["status"] == "cancelled"
    assert history_by_id[second_order["order_id"]]["status"] == "issued"
    assert history_by_id[order_id]["purchase_price"] == str(price)
    foreign_history = api("GET", "/student/orders", token=another_student)["items"]
    assert all(row["id"] not in {order_id, second_order["order_id"]} for row in foreign_history)

    issued_cancel = api(
        "POST", f"/student/orders/{second_order['order_id']}/cancel",
        {"idempotency_key": str(uuid4())}, student, status=409,
    )
    assert issued_cancel["error"]["code"] == "order_bad_state"
    assert api("GET", f"/student/orders/{second_order['order_id']}", token=student)["status"] == "issued"
    api("POST", f"/shop/orders/{second_order['order_id']}/return",
        {"idempotency_key": str(uuid4())}, shop)


def test_reports_matview_refresh_and_audit_action_filter(api):
    # Отчёты СУБД через API: функция semester_report, рейтинг групп (отчёт 01),
    # материализованное представление с сортировкой, пагинацией и пересчётом.
    admin = demo_login(api, "admin", "staff.mai.demo")
    student = demo_login(api, "ivanova.as", "student.mai.demo")
    today = datetime.now(ZoneInfo("Europe/Moscow")).date()
    period = f"starts_on={(today - timedelta(days=60)).isoformat()}&ends_on={(today + timedelta(days=1)).isoformat()}"

    semester = api("GET", "/admin/reports/semester?" + period, token=admin)
    assert semester["marks"] >= semester["present"] >= 0
    api("GET", "/admin/reports/semester", token=admin, status=422)
    api("GET", "/admin/reports/semester?" + period, token=student, status=403)

    ranking = api("GET", "/admin/reports/group-ranking?" + period + "&min_marks=1", token=admin)["items"]
    assert [row["place"] for row in ranking] == sorted(row["place"] for row in ranking)

    def moment(value):
        # Go и PostgreSQL по-разному пишут смещение и доли секунды, сравниваем моменты времени.
        return datetime.fromisoformat(value.replace("Z", "+00:00"))

    refreshed = moment(api("POST", "/admin/reports/attendance-monthly/refresh", token=admin)["refreshed_at"])
    monthly = api("GET", "/admin/reports/attendance-monthly?" + period + "&sort=rate_pct&order=desc&page_size=100",
                  token=admin)["items"]
    assert monthly and all(moment(row["refreshed_at"]) == refreshed for row in monthly)
    rates = [row["rate_pct"] for row in monthly]
    assert rates == sorted(rates, reverse=True)
    # Демо-набор даёт несколько групп за год, значит строк минимум две.
    assert len(monthly) >= 2, monthly
    page = api("GET", "/admin/reports/attendance-monthly?" + period + "&sort=rate_pct&order=desc&page=2&page_size=1",
               token=admin)
    assert page["page"] == 2 and page["items"] == [monthly[1]]
    api("GET", "/admin/reports/attendance-monthly?sort=student_name", token=admin, status=422)

    updates = api("GET", "/admin/audit?action=UPDATE&page_size=20", token=admin)["items"]
    assert updates and all(row["action"] == "UPDATE" for row in updates)
    api("GET", "/admin/audit?action=TRUNCATE", token=admin, status=422)
