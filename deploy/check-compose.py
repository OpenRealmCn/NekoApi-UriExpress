"""Check the deployment matrix with Docker Compose, without a Docker daemon."""
import itertools
import json
import os
import subprocess
import sys

compose = sys.argv[1:] or ["docker", "compose"]
for mysql, redis in itertools.product(("local", "remote"), repeat=2):
    # Switching back to local services must ignore any leftover remote endpoint.
    env = dict(os.environ, MYSQL_MODE=mysql, REDIS_MODE=redis, NEWAPI_NETWORK="",
               MYSQL_ADDR="stale.internal:3306", REDIS_ADDR="stale.internal:6379")
    local = set()
    if mysql == "local":
        local.add("mysql")
    else:
        env.update(MYSQL_ADDR="db.internal:3306", MYSQL_ROOT_PASSWORD="", MYSQL_TLS="")
    if redis == "local":
        local.add("redis")
    else:
        env.update(REDIS_ADDR="cache.internal:6380", REDIS_PASSWORD="fixture-remote", REDIS_TLS="")
        rejected = subprocess.run([*compose, "config", "--quiet"], env=dict(env, REDIS_PASSWORD=""),
                                  capture_output=True, text=True)
        assert rejected.returncode and "REDIS_PASSWORD" in rejected.stderr

    for image in ("uriexpress:local", "ghcr.io/example/uriexpress:latest", "ghcr.io/example/uriexpress@sha256:" + "a"*64):
        env["URIEXPRESS_IMAGE"] = image
        config = json.loads(subprocess.check_output([*compose, "config", "--format", "json"], env=env))
        services = config["services"]
        assert set(services) == {"app", "gateway"} | local
        assert "newapi" not in config["networks"]
        assert services["app"]["image"] == services["gateway"]["image"] == image
        assert ("mysql-data" in config.get("volumes", {})) == ("mysql" in local)
        deps = services["app"].get("depends_on", {})
        assert set(deps) == local and all(d["condition"] == "service_healthy" for d in deps.values())
        settings = services["app"]["environment"]
        assert settings["GATEWAY_ONLY"] == "true" and not services["app"].get("ports")
        assert "MYSQL_ROOT_PASSWORD" not in settings
        assert settings["MYSQL_ADDR"] == ("mysql:3306" if mysql == "local" else env["MYSQL_ADDR"])
        assert settings["REDIS_ADDR"] == ("redis:6379" if redis == "local" else env["REDIS_ADDR"])
        if mysql == "remote":
            assert settings["MYSQL_TLS"] == "true"
        if redis == "remote":
            assert settings["REDIS_TLS"] == "true" and settings["REDIS_PASSWORD"] == env["REDIS_PASSWORD"]
    env["NEWAPI_NETWORK"] = "example-1panel-network"
    if redis == "remote":
        env.update(REDIS_ADDR="redis:6379", REDIS_USERNAME="default",
                   REDIS_PASSWORD="test-only$redis#password", REDIS_TLS="false")
    config = json.loads(subprocess.check_output([*compose, "config", "--format", "json"], env=env))
    network = config["networks"]["newapi"]
    assert network["external"] and network["name"] == env["NEWAPI_NETWORK"]
    for name, service in config["services"].items():
        assert set(service["networks"]) == ({"default"} if name in local else {"default", "newapi"})
    settings = config["services"]["app"]["environment"]
    if redis == "remote":
        for key in ("REDIS_ADDR", "REDIS_USERNAME", "REDIS_PASSWORD", "REDIS_TLS"):
            # Some Compose releases escape literal dollars when rendering config.
            assert settings[key] in (env[key], env[key].replace("$", "$$")), f"unexpected {key} in app"
    else:
        assert settings["REDIS_PASSWORD"] == config["services"]["redis"]["environment"]["REDISCLI_AUTH"]
    print(f"MySQL={mysql}, Redis={redis}: {', '.join(sorted(services))}; private/shared networks OK")
