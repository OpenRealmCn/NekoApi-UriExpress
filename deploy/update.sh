#!/bin/sh
set -eu
cd -P "$(dirname "$0")/.."
if [ "$#" -ne 1 ] || [ -z "${1:-}" ]; then
    echo "请指定要更新的镜像。用法：sh deploy/update.sh ghcr.io/owner/uriexpress:latest" >&2
    exit 2
fi
requested=$1
case "$requested" in *[!a-z0-9./:@_-]*) echo "Invalid image name" >&2; exit 1;; esac
printf '%s\n' "$requested" | grep -Eq '^ghcr\.io/[a-z0-9_-]+/[a-z0-9_.-]+(:latest|:v[0-9]+\.[0-9]+\.[0-9]+|@sha256:[0-9a-f]{64})$' || {
    echo "Use a GHCR repository with :latest, :vX.Y.Z or @sha256:..." >&2; exit 1
}
check_owner() {
    if [ -L "$1" ] || [ "$(stat -c %u "$1")" != 0 ] || [ -n "$(find "$1" -maxdepth 0 -perm /022 -print)" ]; then
        echo "Unsafe deployment path: $1 (require root ownership, no symlinks or group/other writes)" >&2
        exit 1
    fi
}
dir=$PWD
while [ "$dir" != / ]; do
    check_owner "$dir"
    dir=$(dirname "$dir")
done
for path in deploy deploy/*.sh deploy/compose deploy/compose/*.yaml compose.yaml config.yaml .env; do
    check_owner "$path"
done
if [ -n "$(find .env -maxdepth 0 -perm /077 -print)" ]; then
    echo "Require a private .env (chmod 600)" >&2; exit 1
fi
command -v cosign >/dev/null || { echo "Install cosign to verify the release signature." >&2; exit 1; }
export COMPOSE_FILE=compose.yaml
exec 9>"/run/uriexpress-update.lock"
# Only a competing updater is a successful skip. Report flock errors to systemd.
flock -n -E 42 9 || {
    status=$?
    if [ "$status" -eq 42 ]; then
        echo "另一个更新任务正在运行，本次跳过，尚未检查镜像。"
        exit 0
    fi
    echo "无法获取更新锁（flock 退出码 $status）。" >&2
    exit "$status"
}
healthy_image() {
    container=$(docker compose ps --status running --quiet "$1")
    if [ -n "$container" ]; then
        docker inspect --format '{{if and .State.Running .State.Health (eq .State.Health.Status "healthy")}}{{.Image}}{{end}}' "$container"
    fi
}
repo=${requested%%[:@]*}
identity=$(printf '%s' "${repo#ghcr.io/}" | sed 's/[.]/[.]/g')
ref='v[0-9]+\.[0-9]+\.[0-9]+'
case "$requested" in
    *:v*) ref=$(printf '%s' "${requested##*:}" | sed 's/[.]/[.]/g') ;;
esac
# Pulling does not run the image. Verify the immutable digest returned by
# this pull, and never re-resolve the mutable tag between verify and start.
echo "正在拉取 $requested ..."
pull=$(docker pull "$requested") || {
    status=$?
    echo "镜像拉取失败，未启动部署：$requested" >&2
    exit "$status"
}
digest=$(printf '%s\n' "$pull" | sed -nE 's/^Digest: (sha256:[0-9a-f]{64})$/\1/p')
case "$requested" in
    *@*) digest=${requested##*@} ;;
esac
printf '%s\n' "$digest" | grep -Eq '^sha256:[0-9a-f]{64}$' || {
    echo "Cannot determine image digest" >&2; exit 1
}
export URIEXPRESS_IMAGE="$repo@$digest"
echo "正在验证镜像签名：$digest"
cosign verify --certificate-oidc-issuer https://token.actions.githubusercontent.com \
    --certificate-identity-regexp "(?i)^https://github\\.com/$identity/\\.github/workflows/release\\.yml@refs/tags/$ref\$" \
    "$URIEXPRESS_IMAGE" >/dev/null || {
        echo "镜像验签失败，未启动部署。请确认该版本由本仓库的 release.yml 签名发布。" >&2
        exit 1
    }
new=$(docker image inspect --format '{{.Id}}' "$URIEXPRESS_IMAGE")
old=$(healthy_image app)
gateway=$(healthy_image gateway)
if [ -n "$new" ] && [ "$new" = "$old" ] && [ "$new" = "$gateway" ]; then
    echo "app 和 gateway 均已健康运行目标镜像，无需更新：$URIEXPRESS_IMAGE"
    exit 0
fi
# Roll back only to a previously verified deployment of this repository.
if [ -n "$old" ] && [ "$old" = "$gateway" ]; then
    previous=$(docker inspect --format '{{.Config.Image}}' "$(docker compose ps -q app)")
    case "$previous" in
        "$repo"@sha256:*)
            if ! cosign verify --certificate-oidc-issuer https://token.actions.githubusercontent.com \
                --certificate-identity-regexp "(?i)^https://github\\.com/$identity/\\.github/workflows/release\\.yml@refs/tags/v[0-9]+\\.[0-9]+\\.[0-9]+\$" \
                "$previous" >/dev/null; then
                echo "Rollback image signature verification failed; leaving running services unchanged." >&2
                exit 1
            fi ;;
        *) old= ;;
    esac
else
    old=
fi
echo "正在部署 $URIEXPRESS_IMAGE 并等待健康检查 ..."
if docker compose up -d --no-build --wait --wait-timeout 180; then
    echo "UriExpress 更新完成，健康检查通过：$URIEXPRESS_IMAGE"
    exit 0
fi
echo "UriExpress did not become healthy. Check: docker compose logs --tail=30 app gateway" >&2
if [ -n "$old" ]; then
    echo "Update failed. Restoring the previous application image." >&2
    URIEXPRESS_IMAGE="$previous" docker compose up -d --no-build --pull never --wait --wait-timeout 180
fi
exit 1
