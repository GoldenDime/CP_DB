"""Register a fictional student through the browser and the local Mailpit inbox."""
import argparse
import re
import secrets
import time
from urllib.parse import urlparse
import uuid
from playwright.sync_api import sync_playwright
from browser_smoke import Cabinet


def mail_code(http, base, recipient):
    for _ in range(25):
        result = http.get(base + "/api/v1/search", params={"query": "to:" + recipient}).json()
        if result["messages"]:
            message_id = result["messages"][0]["ID"]
            message = http.get(f"{base}/api/v1/message/{message_id}").json()
            code = re.search(r"(?<!\d)(\d{6})(?!\d)", message["Text"])
            if code:
                return code.group(1)
        time.sleep(0.2)
    raise AssertionError("The registration email did not reach Mailpit")


def run(browser, options):
    client = Cabinet(browser, options.url, {"width": 1280, "height": 900})
    page = client.page
    page.goto(options.url, wait_until="networkidle")
    client.click("Создать аккаунт")
    label = page.get_by_text("Согласен на обработку персональных данных", exact=True)
    label.wait_for(state="attached")
    email = f"ui-{uuid.uuid4().hex[:12]}@student.mai.demo"
    client.field("Почта", email)
    client.tap(label)
    sent = client.action("/auth/register/code", lambda: client.click("Получить код"))
    assert sent.status == 200
    code = mail_code(client.context.request, options.mailpit, email)
    client.field("Шестизначный код", code)
    client.field("ФИО", "Test Student")
    client.field("Пароль", secrets.token_urlsafe(24))

    with page.expect_response(lambda r: urlparse(r.url).path.endswith("/faculties")) as directory:
        registered = client.action("/auth/register", lambda: client.click("Создать аккаунт"))
    assert registered.status == 201
    faculty = directory.value.json()["items"][0]
    client.click("Выберите факультет")
    groups_reply = client.action("/groups", lambda: client.tap(page.get_by_text(faculty["name"], exact=True).last))
    group = groups_reply.json()["items"][0]
    client.click("Выберите курс")
    client.tap(page.get_by_text(str(group["course"]), exact=True).last)
    client.click("Выберите группу")
    client.tap(page.get_by_text(group["number"], exact=True).last)
    page.get_by_role("button", name="Выберите группу", exact=True).wait_for(state="detached")
    page.get_by_role("button", name=group["number"], exact=True).wait_for(state="attached")

    with page.expect_response(lambda r: urlparse(r.url).path.endswith("/student/balance")) as balance:
        enrollment = client.action("/me/student", lambda: client.click("Подтвердить группу"))
    assert enrollment.status == 201
    data = balance.value.json()
    assert data["balance"] == data["available"] == data["debt"] == "0"
    page.get_by_text("Мои баллы", exact=True).wait_for(state="attached")
    client.close()
    print("Consent, email code, registration, group selection and a zero balance passed.")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--url", default="https://localhost")
    parser.add_argument("--mailpit", default="http://localhost:8025")
    options = parser.parse_args()
    if any(urlparse(url).hostname not in ("localhost", "127.0.0.1") for url in (options.url, options.mailpit)):
        parser.error("Use a local demonstration instance and its Mailpit")
    with sync_playwright() as pw:
        browser = pw.chromium.launch(channel="chrome", headless=True, args=["--enable-unsafe-swiftshader"])
        try:
            run(browser, options)
        finally:
            browser.close()


if __name__ == "__main__":
    main()
