"""Check the deployment matrix with Docker Compose, without a Docker daemon."""
import itertools
import json
import os
import subprocess
import sys

compose = sys.argv[1:] or ["docker", "compose"]
for mysql, redis in itertools.product(("local", "remote"), repeat=2):
    env = dict(os.environ, MYSQL_MODE=mysql, REDIS_MODE=redis, NEWAPI_NETWORK="")
    local = set()
    if mysql == "local":
        local.add("mysql")
    else:
        env.update(MYSQL_ADDR="db.internal:3306", MYSQL_ROOT_PASSWORD="", MYSQL_TLS="true")
    if redis == "local":
        local.add("redis")
    else:
        env.update(REDIS_ADDR="cache.internal:6380", REDIS_PASSWORD="", REDIS_TLS="true")

    for image in ("uriexpress:local", "ghcr.io/example/uriexpress:latest", "uriexpress:previous"):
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
        assert "MYSQL_ROOT_PASSWORD" not in settings
        assert settings["MYSQL_ADDR"] == ("mysql:3306" if mysql == "local" else env["MYSQL_ADDR"])
        assert settings["REDIS_ADDR"] == ("redis:6379" if redis == "local" else env["REDIS_ADDR"])
        if mysql == "remote":
            assert settings["MYSQL_TLS"] == "true"
        if redis == "remote":
            assert settings["REDIS_TLS"] == "true" and not settings["REDIS_PASSWORD"]
    env["NEWAPI_NETWORK"] = "example-1panel-network"
    config = json.loads(subprocess.check_output([*compose, "config", "--format", "json"], env=env))
    network = config["networks"]["newapi"]
    assert network["external"] and network["name"] == env["NEWAPI_NETWORK"]
    for name, service in config["services"].items():
        assert set(service["networks"]) == ({"default"} if name in local else {"default", "newapi"})
    print(f"MySQL={mysql}, Redis={redis}: {', '.join(sorted(services))}; private/shared networks OK")
