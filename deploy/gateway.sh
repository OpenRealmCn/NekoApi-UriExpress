#!/bin/sh
set -eu
umask 077
# Default to the single host bridge address. Explicit gateway_ingress in
# config.yaml takes precedence, including [] to ignore all forwarded IPs.
GATEWAY_BRIDGE_IP=$(ip -4 route show default | awk 'NR == 1 {print $3}')
export GATEWAY_BRIDGE_IP
uriexpress -nginx > /etc/nginx/conf.d/default.conf
nginx -t
exec nginx -g 'daemon off;'
