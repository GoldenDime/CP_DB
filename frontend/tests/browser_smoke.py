"""Exercise the three connected cabinets in separate Chrome sessions on a seeded local demo."""
import argparse
from pathlib import Path
import re
from urllib.parse import urlparse
from playwright.sync_api import sync_playwright


class Cabinet:
    def __init__(self, browser, base, size):
        self.base = base
        self.context = browser.new_context(ignore_https_errors=True, viewport=size, locale="ru-RU")
        self.page = self.context.new_page()
        self.page.set_default_timeout(12000)
        self.errors = []
        self.page.on("pageerror", lambda error: self.errors.append(str(error)))

    def open(self, email, password):
        self.page.bring_to_front()
        self.page.goto(self.base, wait_until="networkidle")
        self.field("Почта", email)
        self.field("Пароль", password)
        response = self.action("/auth/login", lambda: self.click("Войти"))
        assert response.status == 200, f"Login failed: HTTP {response.status}"

    def tap(self, element):
        # Compose mirrors its canvas controls in the accessibility tree. Click the
        # corresponding visible control so this test also exercises pointer input.
        element.wait_for(state="attached")
        for _ in range(12):
            box = element.bounding_box()
            if box:
                x = box["x"] + box["width"] / 2
                y = box["y"] + box["height"] / 2
                height = self.page.viewport_size["height"]
                if 8 < y < height - 8 and box["height"] > 0:
                    self.page.mouse.click(x, y)
                    return
                self.page.mouse.move(self.page.viewport_size["width"] / 2, height / 2)
                self.page.mouse.wheel(0, 360 if y > height / 2 else -360)
            else:
                self.page.mouse.wheel(0, 360)
            self.page.wait_for_timeout(100)
        raise AssertionError("A control is outside the visible viewport")

    def click(self, name):
        self.tap(self.page.get_by_role("button", name=name, exact=True).first)

    def field(self, label, value):
        self.tap(self.page.get_by_role("textbox", name=label, exact=True))
        self.page.keyboard.type(value, delay=20)
        self.page.evaluate("() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve)))")

    def action(self, suffix, fn):
        with self.page.expect_response(lambda r: urlparse(r.url).path.endswith(suffix)) as response:
            fn()
        return response.value

    def close(self):
        self.context.close()
        assert not self.errors, f"Browser reported {len(self.errors)} uncaught errors"


def run(browser, options, password):
    student = Cabinet(browser, options.url, {"width": 1280, "height": 900})
    teacher = Cabinet(browser, options.url, {"width": 360, "height": 800})
    shop = Cabinet(browser, options.url, {"width": 1280, "height": 900})
    student.open(options.student, password)
    student.page.get_by_text("Мои баллы", exact=True).wait_for(state="attached")
    student.click("Перейти в магазин")
    student.click("Выбрать товар")
    buy = student.page.get_by_role("button", name=re.compile(r"^Купить за "))
    placed = student.action("/student/orders", lambda: student.tap(buy))
    assert placed.status in (200, 201), f"Purchase failed: HTTP {placed.status}"
    order = placed.json()
    assert order["status"] == "placed" and len(order["pickup_code"]) == 6
    print("Student signed in and bought one unit.")

    shop.open(options.shop, password)
    shop.page.get_by_role("button", name="Найти заказ", exact=True).wait_for(state="attached")
    shop.field("Код заказа", order["pickup_code"])
    lookup = shop.action("/by-code/" + order["pickup_code"], lambda: shop.click("Найти заказ"))
    assert lookup.status == 200 and lookup.json()["can_issue"]
    issued = shop.action("/issue", lambda: shop.click("Выдать заказ"))
    assert issued.status == 200 and issued.json()["status"] == "issued"
    shop.click("Принять возврат")
    shop.page.get_by_text("Принять возврат?", exact=True).wait_for(state="attached")
    confirmation = shop.page.get_by_role("button", name="Принять возврат", exact=True).last
    returned = shop.action("/return", lambda: shop.tap(confirmation))
    assert returned.status == 200 and returned.json()["status"] == "returned"
    student.page.bring_to_front()
    student.page.reload(wait_until="networkidle")
    student.page.get_by_text("Возвращён", exact=True).wait_for(state="attached")
    print("Shop issued and returned the order. The student saw the returned state after a reload.")

    teacher.open(options.teacher, password)
    teacher.page.get_by_text("Моё расписание", exact=True).wait_for(state="attached")
    roster = teacher.action("/attendance", lambda: teacher.click("Открыть ведомость"))
    assert roster.status == 200 and isinstance(roster.json()["marks"], list)
    teacher.page.get_by_text("Ведомость посещаемости", exact=True).wait_for(state="attached")
    print(f"Teacher opened a roster on a 360 px viewport ({len(roster.json()['marks'])} rows).")
    for session in (student, teacher, shop):
        session.close()


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--url", default="https://localhost")
    parser.add_argument("--password-file", type=Path, required=True)
    parser.add_argument("--student", default="ivanova.as@student.mai.demo")
    parser.add_argument("--teacher", default="petrov.iv@staff.mai.demo")
    parser.add_argument("--shop", default="morozova.sv@staff.mai.demo")
    options = parser.parse_args()
    if urlparse(options.url).hostname not in ("localhost", "127.0.0.1"):
        parser.error("Use a local seeded demonstration instance")
    with sync_playwright() as pw:
        browser = pw.chromium.launch(channel="chrome", headless=True, args=["--enable-unsafe-swiftshader"])
        try:
            run(browser, options, options.password_file.read_text().strip())
        finally:
            browser.close()


if __name__ == "__main__":
    main()
