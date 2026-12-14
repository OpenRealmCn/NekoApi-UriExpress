#!/bin/sh
set -eu
cd "$(dirname "$0")/.."
if [ ! -e config.yaml ]; then
    cp config.example.yaml config.yaml
fi
if [ -e .env ]; then
    echo "已保留现有 .env。"
    exit 0
fi
umask 077
set -C
{
    while IFS= read -r line || [ -n "$line" ]; do
        case "$line" in
            MYSQL_PASSWORD=|MYSQL_ROOT_PASSWORD=|REDIS_PASSWORD=|GATEWAY_SECRET=|HMAC_SECRET=|INITIAL_ADMIN_PASSWORD=)
                printf '%s%s\n' "$line" "$(openssl rand -hex 32)" ;;
            *) printf '%s\n' "$line" ;;
        esac
    done < .env.example
} > .env
echo "已生成 .env。默认启动本地 MySQL 和 Redis。如需连接远端，请在启动前修改 .env 中对应的 MODE、地址和凭据。"
echo "请妥善保存 INITIAL_ADMIN_PASSWORD，并在 config.yaml 填写域名和开通条件。"
