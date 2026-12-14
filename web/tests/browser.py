import os
import sys
from pathlib import Path

from playwright.sync_api import sync_playwright

url = sys.argv[1]
with sync_playwright() as runner:
    browser = runner.chromium.launch(headless=True, executable_path=os.getenv("TEST_CHROMIUM"))
    page = browser.new_page(viewport={"width": 1440, "height": 960})
    page.add_init_script("""
        Object.defineProperty(navigator, "clipboard", {value: {
          writeText: async value => { window.testCopy = value }
        }})
    """)
    page.set_default_timeout(5000)
    errors = []
    page.on("pageerror", lambda exc: errors.append(str(exc)))
    for width, height in [(1440, 960), (390, 844)]:
        page.set_viewport_size({"width": width, "height": height})
        page.goto(url, wait_until="networkidle")
        assert page.evaluate("document.documentElement.scrollWidth <= window.innerWidth")
        if folder := os.environ.get("BROWSER_SCREENSHOTS"):
            Path(folder).mkdir(parents=True, exist_ok=True)
            page.screenshot(path=Path(folder) / f"home-{width}.png", full_page=True)
    def button(name):
        page.get_by_role("button", name=name, exact=True).click()

    page.get_by_label("API 密钥").fill("sk-userBBBB")
    button("验证账户")
    page.get_by_text("暂未达到开通条件").wait_for()
    page.get_by_role("link", name="重新验证账户").click()
    page.get_by_label("API 密钥").fill("sk-nologAAA")
    button("验证账户")
    page.get_by_text("暂时无法确认密钥所属的账户", exact=False).wait_for()
    page.get_by_label("API 密钥").fill("sk-userAAAA")
    button("验证账户")
    page.wait_for_url("**/dashboard")
    old = page.locator(".copybox code").inner_text()
    if folder:
        page.screenshot(path=Path(folder) / "dashboard.png", full_page=True)
    assert old.endswith("/v1")
    button("复制")
    page.get_by_text("已复制").wait_for()
    assert page.evaluate("window.testCopy") == old
    button("重置地址")
    button("确认重置")
    page.get_by_text("下次可重置时间", exact=False).wait_for()
    assert old != page.locator(".copybox code").inner_text()
    page.set_viewport_size({"width": 1280, "height": 900})
    page.goto(url + "/admin", wait_until="networkidle")
    page.locator('input[name="username"]').fill("admin")
    page.locator('input[name="password"]').fill("password-test")
    button("登录")
    page.get_by_role("row").filter(has_text="41").get_by_text("管理").first.click()
    button("停用")
    button("确认停用")
    page.get_by_text("已停用", exact=True).wait_for()
    page.goto(url + "/dashboard", wait_until="networkidle")
    page.get_by_text("该账户的加速服务已停用", exact=False).wait_for()
    assert not errors, errors
    browser.close()
