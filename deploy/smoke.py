"""Run against an isolated compose deployment, never against a live account."""
import json
import urllib.request
from http.cookiejar import CookieJar
from pathlib import Path
from urllib.error import HTTPError

root = "http://127.0.0.1:8080"
env = dict(line.split("=", 1) for line in Path(".env").read_text().splitlines() if "=" in line)
client = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(CookieJar()))
assert client.open(root + "/healthz").status == 204
assert "UriExpress" in client.open(root).read().decode()
assert json.load(client.open(root + "/api/config"))["unit"] > 0
login = urllib.request.Request(root + "/api/admin/login", json.dumps({
    "username": env["INITIAL_ADMIN_USERNAME"], "password": env["INITIAL_ADMIN_PASSWORD"]
}).encode(), headers={"Content-Type": "application/json", "X-UriExpress": "1"})
assert client.open(login).status == 204
for path, status in [("/internal/auth", 404), ("/" + "a" * 32 + "/v1/models", 401)]:
    try:
        client.open(root + path)
        raise AssertionError("unexpected access")
    except HTTPError as exc:
        assert exc.code == status, exc.code
