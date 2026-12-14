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
            *=) printf '%s%s\n' "$line" "$(openssl rand -hex 32)" ;;
            *) printf '%s\n' "$line" ;;
        esac
    done < .env.example
} > .env
echo "已生成 .env。请妥善保存 INITIAL_ADMIN_PASSWORD，并在 config.yaml 填写域名和开通条件。"
