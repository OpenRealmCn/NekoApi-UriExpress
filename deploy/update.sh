#!/bin/sh
set -eu
cd "$(dirname "$0")/.."
export URIEXPRESS_IMAGE="${1:?usage: sh deploy/update.sh ghcr.io/owner/uriexpress:latest}"
exec 9>"/run/lock/uriexpress-update.lock"
flock -n 9 || exit 0
running=$(docker compose ps --quiet app)
old=
if [ -n "$running" ]; then
    old=$(docker inspect --format '{{.Image}}' "$running")
fi
docker pull "$URIEXPRESS_IMAGE"
new=$(docker image inspect --format '{{.Id}}' "$URIEXPRESS_IMAGE")
if [ "$new" = "$old" ] && [ "$(docker compose ps --status running -q gateway)" ]; then
    exit 0
fi
if [ -n "$old" ]; then docker tag "$old" uriexpress:previous; fi
if docker compose up -d --no-build --wait --wait-timeout 180; then
    echo "UriExpress is ready: $new"
    exit 0
fi
if [ -n "$old" ]; then
    echo "Update failed. Restoring the previous application image." >&2
    URIEXPRESS_IMAGE=uriexpress:previous docker compose up -d --no-build --wait --wait-timeout 180
fi
exit 1
