#!/bin/sh
set -eu
cd -P "$(dirname "$0")/.."
image=${1:?usage: sudo sh deploy/enable-updates.sh ghcr.io/owner/uriexpress:latest}
case "$image" in *[!a-z0-9./@:_-]*) echo "Invalid image name" >&2; exit 1;; esac
case "$PWD" in *[!a-zA-Z0-9./_-]*) echo "Use a simple deployment path such as /opt/uriexpress" >&2; exit 1;; esac
sh deploy/update.sh "$image"
cat >/etc/systemd/system/uriexpress-update.service <<EOF
[Unit]
Description=Update UriExpress containers
After=docker.service network-online.target
Requires=docker.service

[Service]
Type=oneshot
WorkingDirectory=$PWD
ExecStart=/bin/sh $PWD/deploy/update.sh $image
TimeoutStartSec=15min
EOF
cat >/etc/systemd/system/uriexpress-update.timer <<'EOF'
[Unit]
Description=Check for UriExpress image updates

[Timer]
OnBootSec=5min
OnUnitActiveSec=5min
RandomizedDelaySec=20s

[Install]
WantedBy=timers.target
EOF
systemctl daemon-reload
systemctl enable --now uriexpress-update.timer
systemctl is-active uriexpress-update.timer
