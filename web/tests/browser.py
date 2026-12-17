import base64
import os
import sys
from pathlib import Path
from urllib.parse import urlsplit

from playwright.sync_api import sync_playwright

url = sys.argv[1]
with sync_playwright() as runner:
    browser = runner.chromium.launch(headless=True, executable_path=os.getenv("TEST_CHROMIUM"))
    context = browser.new_context(viewport={"width": 1440, "height": 960}, locale="zh-CN")
    page = context.new_page()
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
        page.goto(url)
        page.get_by_role("button", name="验证账户").wait_for()
        page.evaluate("document.fonts.ready")
        assert not page.locator('a[href="/admin"]').count()
        assert page.locator(".tier-table tbody tr").count() == 1
        assert page.evaluate("document.fonts.check('16px \"Noto Sans SC Variable\"', '会员')")
        assert page.evaluate("document.documentElement.scrollWidth <= window.innerWidth")
        page.locator('.scene[data-running="true"]').wait_for()
        assert page.locator(".journey").evaluate("el => getComputedStyle(el).animationName") == "glide"
        if folder := os.environ.get("BROWSER_SCREENSHOTS"):
            Path(folder).mkdir(parents=True, exist_ok=True)
            page.evaluate("Promise.all(document.getAnimations().filter(a => a.animationName === 'welcome').map(a => a.finished))")
            page.screenshot(path=Path(folder) / f"home-{width}.png", full_page=True)
    def button(name):
        page.get_by_role("button", name=name, exact=True).click()

    button("暂停列车动画")
    assert page.locator(".journey").evaluate("el => getComputedStyle(el).animationPlayState") == "paused"
    button("播放列车动画")
    page.evaluate("window.scrollTo(0, document.body.scrollHeight)")
    page.locator('.scene[data-running="false"]').wait_for()
    page.evaluate("window.scrollTo(0, 0)")
    page.locator('.scene[data-running="true"]').wait_for()
    page.emulate_media(reduced_motion="reduce")
    assert page.locator(".journey").evaluate("el => getComputedStyle(el).animationName") == "none"
    button("切换主题")
    assert page.locator(".frame.dark").count() == 1
    assert page.locator(".primary").evaluate("el => getComputedStyle(el).transitionDuration") == "0s"
    button("切换主题")
    page.emulate_media(reduced_motion="no-preference")

    # Simulate a public HTTP ingress without sending requests to a real domain.
    entry = browser.new_page()
    def serve_local(route):
        path = route.request.url.split("/", 3)[3]
        if path == "api/config/stream":
            route.fulfill(status=204)
            return
        route.fulfill(response=entry.request.get(url + "/" + path))

    entry.route("http://fast.example.com/**", serve_local)
    entry.route("https://fast.example.com/**", serve_local)
    entry.goto("http://fast.example.com/admin")
    entry.wait_for_url("https://fast.example.com/admin", timeout=5000)
    entry.get_by_role("button", name="登录").wait_for(timeout=5000)
    entry.close()

    page.get_by_label("API 密钥").fill("sk-userBBBB")
    button("验证账户")
    page.get_by_text("暂未达到开通条件").wait_for()
    page.get_by_role("link", name="重新验证账户").click()
    page.get_by_label("API 密钥").fill("sk-nologAAA")
    button("验证账户")
    page.get_by_text("暂时无法确认密钥所属的账户", exact=False).wait_for()
    page.get_by_label("API 密钥").fill("sk-unusedKey")
    button("验证账户")
    page.get_by_role("dialog").get_by_text("fixture-mini").wait_for()
    assert not page.get_by_role("button", name="确认自动激活").is_enabled()
    button("暂不激活")
    page.get_by_role("dialog").wait_for(state="hidden")
    button("验证账户")
    page.get_by_role("checkbox", name="我已阅读条款", exact=False).check()
    if folder:
        page.screenshot(path=Path(folder) / "activation.png", animations="disabled")
    button("确认自动激活")
    page.wait_for_url("**/dashboard")
    page.get_by_role("heading", name="VIP 1").wait_for()
    button("退出登录")
    page.wait_for_url(url + "/")
    page.get_by_label("API 密钥").fill("sk-userAAAA")
    button("验证账户")
    page.wait_for_url("**/dashboard")
    page.get_by_role("heading", name="VIP 1").wait_for()
    old = page.locator(".copybox code").inner_text()
    page.locator(".balances").get_by_text("$37.5", exact=True).wait_for()
    page.locator(".balances").get_by_text("$252.5", exact=True).wait_for()
    if folder:
        page.screenshot(path=Path(folder) / "dashboard.png", full_page=True)
    assert old.endswith("/") and len(urlsplit(old).path.strip("/")) == 32
    button("复制")
    page.get_by_text("已复制").wait_for()
    assert page.evaluate("window.testCopy") == old
    # Open the copied path on the isolated server, never on the public origin.
    guide = browser.new_page()
    guide.goto(url + urlsplit(old).path)
    assert guide.url == url + "/docs"
    guide.get_by_role("heading", name="接入指南").wait_for(timeout=5000)
    assert "${BASE_URL%/}/v1/models" in guide.locator("article").inner_text()
    guide.close()
    button("重置链接")
    button("确认重置")
    page.get_by_text("旧链接已失效", exact=False).wait_for()
    assert page.locator(".copybox code").inner_text() != old
    assert page.get_by_role("button", name="重置链接").is_disabled()
    page.set_viewport_size({"width": 1280, "height": 900})
    page.goto(url + "/admin")
    page.locator('input[name="username"]').fill("admin")
    page.locator('input[name="password"]').fill("password-test")
    # A proxy or browser may discard the session cookie after a successful POST.
    assert page.get_by_role("alert").count() == 0
    page.route("**/api/admin/login", lambda route: route.fulfill(status=204), times=1)
    button("登录")
    page.get_by_role("alert").filter(has_text="未能保持登录状态").wait_for()
    page.locator('input[name="username"]').fill("admin")
    page.locator('input[name="password"]').fill("password-test")
    button("登录")
    page.get_by_role("tab", name="系统设置").click()
    page.get_by_role("button", name="添加等级").wait_for()
    relay = page.get_by_label("加速上游")
    lookup = page.get_by_label("New API 站点")
    original_lookup = lookup.input_value()
    relay.fill("http://new-api:3000/v1")
    page.get_by_text("在 config.yaml 顶层设置", exact=False).wait_for()
    assert relay.get_attribute("aria-invalid") == "true"
    assert lookup.input_value() == original_lookup
    # Model a server restart with a newly approved Docker service.
    def enable_direct(route):
        response = route.fetch()
        settings = response.json()
        settings["internal_http_origin"] = "http://nekoapi:3000"
        route.fulfill(response=response, json=settings)

    page.route("**/api/admin/settings", enable_direct, times=1)
    button("撤销修改")
    button("仅转发走内网")
    assert relay.input_value() == "http://nekoapi:3000/v1"
    assert lookup.input_value() == original_lookup
    button("查询和转发都走内网")
    assert lookup.input_value() == "http://nekoapi:3000"
    button("撤销修改")
    page.get_by_role("button", name="添加等级").wait_for()
    assert lookup.input_value() == original_lookup
    dashboard = page.context.new_page()
    dashboard.set_default_timeout(5000)
    dashboard.goto(url + "/dashboard")
    dashboard.get_by_role("heading", name="VIP 1").wait_for()
    home = page.context.new_page()
    home.set_default_timeout(5000)
    home.on("pageerror", lambda exc: errors.append(str(exc)))
    home.set_viewport_size({"width": 1440, "height": 960})
    home.goto(url)
    home.get_by_label("API 密钥").fill("keep-input")
    # Generate a tiny original test logo without contacting any image host.
    logo = page.evaluate("""() => {
        const c = document.createElement('canvas')
        c.width = c.height = 320
        const p = c.getContext('2d')
        p.fillStyle = '#047065'
        p.beginPath(); p.roundRect(0,0,320,320,84); p.fill()
        p.strokeStyle = '#fff'; p.lineWidth = 38; p.lineCap = p.lineJoin = 'round'
        p.beginPath(); p.moveTo(72,217); p.lineTo(113,100)
        p.lineTo(204,219); p.lineTo(249,98); p.stroke()
        return c.toDataURL().split(',')[1]
    }""")
    page.get_by_label("站点名称").fill("Neko API")
    page.get_by_label("站点公告").fill("香港加速线路已开放，原有专属地址可继续使用。")
    button("使用 #047065")
    page.locator('input[type="file"]').set_input_files({
        "name": "logo.png", "mimeType": "image/png", "buffer": base64.b64decode(logo)
    })
    page.locator(".brand-preview img").wait_for()
    assert home.locator("nav .logo").inner_text() == "UriExpress"
    button("添加等级")
    first = page.get_by_role("group", name="VIP 1")
    second = page.get_by_role("group", name="VIP 2")
    second.get_by_label("最低累计消费").fill("100")
    second.get_by_label("每分钟请求上限").fill("240")
    second.get_by_label("每日请求上限").fill("10000")
    second.get_by_label("链接总数").fill("2")
    second.get_by_label("自定义前缀名额").fill("1")
    v2 = page.get_by_role("group", name="/v2", exact=True)
    v2.locator("input[type=checkbox]").check()
    v2.get_by_label("每账户每分钟上限").fill("40")
    page.get_by_role("group", name="/api", exact=True).locator("input[type=checkbox]").check()
    page.get_by_label("允许免密钥访问公开接口").check()
    reads = page.get_by_role("group", name="公开接口", exact=True)
    reads.get_by_label("站点公告", exact=False).uncheck()
    assert reads.get_by_label("站点状态", exact=False).is_checked()
    assert page.get_by_label("余额查询仅按 IP 限流").is_checked()
    page.get_by_label("每个 IP 每分钟查询上限").fill("45")
    page.get_by_label("公开响应缓存（秒）").fill("20")
    docs = page.context.new_page()
    docs.goto(url + "/docs")
    docs.get_by_role("heading", name="接入指南").wait_for()
    assert not docs.get_by_role("heading", name="查询余额").count()
    page.get_by_label("当前管理员密码").fill("password-test")
    button("保存并应用")
    page.get_by_text("逐级递增", exact=False).wait_for()
    first.get_by_label("最低累计消费").fill("80")
    page.get_by_label("当前管理员密码").fill("password-test")
    button("保存并应用")
    page.get_by_text("设置已保存", exact=False).wait_for()
    docs.get_by_role("heading", name="查询余额").wait_for(timeout=5000)
    assert docs.locator("pre").filter(has_text="/api/status").inner_text() == 'curl "${BASE_URL%/}/api/status"'
    assert "Authorization: Bearer" in docs.locator("pre").filter(has_text="/api/usage/token/").inner_text()
    assert "每个 IP 每分钟最多 45 次" in docs.locator("article").inner_text()
    assert "/api/notice" not in docs.locator("article").inner_text()
    dashboard.get_by_role("heading", name="VIP 2").wait_for()
    assert dashboard.locator(".allowance").inner_text().find("10,000") >= 0
    dashboard.get_by_role("button", name="新增链接").click()
    dashboard.get_by_role("dialog").get_by_role("button", name="自定义前缀").click()
    dashboard.get_by_label("专属前缀").fill("myapp")
    dashboard.get_by_role("button", name="生成链接").click()
    dashboard.get_by_text("新链接已生成", exact=False).wait_for()
    assert dashboard.get_by_role("button", name="/v2", exact=True).count() == 0
    assert dashboard.get_by_role("button", name="/v1", exact=True).count() == 0
    assert dashboard.locator(".copybox code").nth(1).inner_text().endswith("/myapp/")
    assert dashboard.get_by_role("button", name="新增链接").is_disabled()
    dashboard.get_by_text("本分钟 0 / 40", exact=False).wait_for()
    dashboard.set_viewport_size({"width": 390, "height": 844})
    assert dashboard.evaluate("document.documentElement.scrollWidth <= window.innerWidth")
    if folder:
        dashboard.screenshot(path=Path(folder) / "links-mobile.png", full_page=True)
    dashboard.set_viewport_size({"width": 1280, "height": 900})
    dashboard.locator(".link-item").nth(1).get_by_role("button", name="重置链接").click()
    dashboard.get_by_label("专属前缀").fill("work-app")
    dashboard.get_by_role("button", name="确认重置").click()
    dashboard.get_by_text("旧链接已失效", exact=False).wait_for()
    assert dashboard.locator(".copybox code").nth(1).inner_text().endswith("/work-app/")
    home.locator("nav .logo").filter(has_text="Neko API").wait_for()
    home.locator("nav .logo img").evaluate("el => el.decode()")
    assert home.locator("nav .logo img").evaluate("el => el.naturalWidth") == 192
    assert home.title().startswith("Neko API")
    assert home.get_by_label("API 密钥").input_value() == "keep-input"
    home.get_by_label("API 密钥").fill("")
    home.locator("input").first.blur()
    assert home.locator(".primary").evaluate("el => getComputedStyle(el).backgroundColor") == "rgb(4, 112, 101)"
    home.get_by_text("香港加速线路已开放", exact=False).wait_for()
    if folder:
        home.evaluate("document.fonts.ready")
        home.evaluate("Promise.all(document.getAnimations().filter(a => a.animationName === 'welcome').map(a => a.finished))")
        home.screenshot(path=Path(folder) / "brand-home.png", full_page=True)
        home.get_by_role("button", name="切换主题").click()
        home.set_viewport_size({"width": 390, "height": 844})
        home.screenshot(path=Path(folder) / "brand-mobile-dark.png", full_page=True)
        dashboard.evaluate("document.fonts.ready")
        dashboard.screenshot(path=Path(folder) / "member.png", full_page=True)
        dashboard.locator(".balances").screenshot(path=Path(folder) / "balance.png", animations="disabled")
        page.set_viewport_size({"width": 1280, "height": 1200})
        page.locator(".read-settings").evaluate("el => el.scrollIntoView({block: 'center'})")
        page.locator(".read-settings").screenshot(path=Path(folder) / "read-settings.png", animations="disabled")
        page.set_viewport_size({"width": 1280, "height": 900})
        page.evaluate("window.scrollTo(0, 0)")
        page.screenshot(path=Path(folder) / "settings.png", full_page=True)
    home.get_by_role("button", name="关闭公告").click()
    assert not home.locator(".announcement").count()
    page.set_viewport_size({"width": 390, "height": 844})
    assert page.evaluate("document.documentElement.scrollWidth <= window.innerWidth")
    button("恢复文件配置")
    page.get_by_role("dialog").get_by_label("当前管理员密码").fill("password-test")
    button("确认恢复")
    docs.get_by_role("heading", name="查询余额").wait_for(state="hidden", timeout=5000)
    docs.close()
    dashboard.get_by_role("heading", name="VIP 1").wait_for()
    dashboard.get_by_text("超出名额 · 已暂停").wait_for()
    dashboard.locator(".link-item").filter(has_text="已暂停").get_by_role("button", name="删除", exact=True).click()
    dashboard.get_by_role("button", name="确认删除").click()
    dashboard.get_by_text("已删除链接", exact=False).wait_for()
    home.locator("nav .logo").filter(has_text="UriExpress").wait_for()
    assert not home.locator("nav .logo img").count()
    home.close()
    dashboard.close()
    page.set_viewport_size({"width": 1280, "height": 900})
    page.get_by_role("tab", name="账户管理").click()
    page.get_by_role("row").filter(has_text="41").get_by_text("管理").first.click()
    button("停用")
    button("确认停用")
    page.get_by_text("已停用", exact=True).wait_for()
    button("修改密码")
    page.locator('input[name="current_password"]').fill("password-test")
    page.locator('input[name="new_password"]').fill("changed-test-password")
    page.locator('input[name="confirm"]').fill("changed-test-password")
    button("保存并重新登录")
    page.get_by_role("button", name="登录", exact=True).wait_for()
    page.locator('input[name="username"]').fill("admin")
    page.locator('input[name="password"]').fill("changed-test-password")
    button("登录")
    page.get_by_role("tab", name="账户管理").wait_for()
    page.goto(url + "/dashboard")
    page.get_by_text("该账户的加速服务已停用", exact=False).wait_for()
    assert not errors, errors
    browser.close()
