#!/bin/sh
set -eu
umask 077
uriexpress -nginx > /etc/nginx/conf.d/default.conf
nginx -t
exec nginx -g 'daemon off;'
