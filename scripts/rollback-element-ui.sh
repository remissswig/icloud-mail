#!/bin/sh
# Restore the previous frontend configuration. Does not delete data or volumes.
set -eu
app_dir=${ICLOUD_MAIL_DIR:-/opt/icloud-mail}
record_dir=${1:-$(cat /opt/icloud-deploy-records/element-current)}
mode=${2:-apply}
case "$mode" in apply|--config-only) ;; *) echo 'Mode must be apply or --config-only' >&2; exit 2 ;; esac
test -f "$record_dir/env.before"
test -f "$app_dir/compose.yaml"
cp -p "$record_dir/env.before" "$app_dir/.env"
if test -f "$app_dir/compose.element.yaml"; then
  mv "$app_dir/compose.element.yaml" "$app_dir/compose.element.disabled-$(date -u +%Y%m%dT%H%M%SZ)"
fi
cmp "$record_dir/env.before" "$app_dir/.env"
if test "$mode" = --config-only; then
  echo 'Configuration restored; containers were not restarted.'
else
  cd "$app_dir"
  docker compose -f compose.yaml config --quiet
  docker compose -f compose.yaml up -d --no-deps --pull never --wait --wait-timeout 120 icloud-api
  echo 'Original frontend restored.'
fi
