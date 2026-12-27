"""Run against an isolated compose deployment, never against a live account."""
import json
import os
import subprocess
import urllib.request
from http.cookiejar import CookieJar
from pathlib import Path
from urllib.error import HTTPError
from urllib.parse import urlsplit

address = subprocess.check_output(["docker", "compose", "port", "gateway", "8081"], text=True).strip()
root = f"http://{address}"
env = dict(line.split("=", 1) for line in Path(".env").read_text().splitlines() if "=" in line)
client = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(CookieJar()))
assert client.open(root + "/healthz").status == 204
assert "UriExpress" in client.open(root).read().decode()
public = json.load(client.open(root + "/api/config"))
assert public["unit"] > 0 and len(public["tiers"]) == 1
assert "internal_http_origin" not in public and "uri-ci-new-api" not in str(public)
login = urllib.request.Request(root + "/api/admin/login", json.dumps({
    "username": env["INITIAL_ADMIN_USERNAME"], "password": env["INITIAL_ADMIN_PASSWORD"]
}).encode(), headers={"Content-Type": "application/json", "X-UriExpress": "1"})
assert client.open(login).status == 204


def save(**changes):
    request = urllib.request.Request(root + "/api/admin/settings", json.dumps(changes).encode(),
                                    headers={"Content-Type": "application/json", "X-UriExpress": "1"})
    return json.load(client.open(request))


info = json.load(client.open(root + "/api/admin/settings"))
values = info["values"]
values["tiers"].append({"minimum": public["minimum"] + 1, "rpm": 300, "daily_limit": 10000,
                        "link_limit": 3, "custom_limit": 2, "discount": 0})
applied = save(revision=info["revision"], values=values)
assert json.load(client.open(root + "/api/config"))["tiers"] == values["tiers"]
restored = save(revision=applied["revision"], restore=True)
assert not restored["custom"] and restored["values"]["tiers"] == public["tiers"]
base = "/" + "a" * 32 + "/v1"
for path in (base, base + "/", "/myapp/"):
    assert json.load(client.open(root + path))["docs"] == "/docs"
    browser = urllib.request.Request(root + path + "?example=1", headers={"Accept": "text/html"})
    assert client.open(browser).geturl() == root + "/docs"
for path, status in [("/internal/auth", 404), ("/admin/v1", 404), (base + "/models", 401),
                     (base + "/models?key=sk-testFixture", 400)]:
    try:
        client.open(root + path)
        raise AssertionError("unexpected access")
    except HTTPError as exc:
        assert exc.code == status, exc.code

if os.getenv("NEWAPI_NETWORK") == "uriexpress-origin-ci":
    direct = restored["internal_http_origin"]
    assert direct == "http://uri-ci-new-api:3000"
    values = restored["values"]
    values.update(newapi_url=direct, accelerated_url=direct + "/v1")
    values["tiers"][0].update(link_limit=2, custom_limit=1)
    for rule in values["forwarding"]:
        if rule["path"] == "/v2":
            rule.update(enabled=True, daily_limit=1)
    applied = save(revision=restored["revision"], values=values, password=env["INITIAL_ADMIN_PASSWORD"])
    assert "uri-ci-new-api" not in client.open(root + "/api/config").read().decode()
    # Exercise both the Go lookup and Nginx relay, through the assigned path.
    key = "sk-testFixture"
    login = urllib.request.Request(root + "/api/user/login", json.dumps({"key": key}).encode(),
                                   headers={"Content-Type": "application/json", "X-UriExpress": "1"})
    assert client.open(login).status == 204
    profile = json.load(client.open(root + "/api/user/me"))["profile"]
    prefix = root + urlsplit(profile["base_url"]).path
    assert prefix.endswith("/")
    endpoint = prefix + "v1"
    auth = {"Authorization": "Bearer " + key}
    add_link = urllib.request.Request(root + "/api/user/links", b'{"prefix":"myapp"}',
                                     headers={"Content-Type": "application/json", "X-UriExpress": "1"})
    links = json.load(client.open(add_link))["profile"]["links"]
    assert len(links) == 2 and links[1]["base_url"].endswith("/myapp/")
    assert client.open(urllib.request.Request(root + "/myapp/models", headers=auth)).status == 200
    assert json.load(client.open(urllib.request.Request(root + "/myapp/v2/models", headers=auth))) == {"version": 2}
    try:
        client.open(urllib.request.Request(prefix + "v2/models", headers=auth))
        raise AssertionError("path limit not shared across links")
    except HTTPError as exc:
        assert exc.code == 429 and exc.headers["Retry-After"]
    response = client.open(urllib.request.Request(endpoint + "/models", headers=auth))
    assert "sandbox" in response.headers["Content-Security-Policy"]
    assert response.headers["X-Content-Type-Options"] == "nosniff"
    assert not response.headers.get("Set-Cookie")
    models = json.load(response)
    assert models == {"data": [{"id": "fixture-model"}]}
    stream = client.open(urllib.request.Request(endpoint + "/chat/completions", b'{"stream":true}' + b' ' * 8192, headers=auth))
    assert stream.headers.get_content_type() == "text/event-stream"
    assert stream.read() == b"data: fixture\n\ndata: [DONE]\n\n"
    download = client.open(urllib.request.Request(endpoint + "/files/fixture", headers=auth))
    assert download.headers["Content-Disposition"] == "attachment"
    assert not download.headers.get("Set-Cookie")
    assert download.headers.get_content_type() == "text/html"
    save(revision=applied["revision"], restore=True, password=env["INITIAL_ADMIN_PASSWORD"])
