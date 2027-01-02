#!/bin/bash
set -euo pipefail
record=${1:?Usage: rollback-task-center.sh /opt/icloud-deploy-records/task-center-RECORD [--check]}
case "$record" in /opt/icloud-deploy-records/task-center-*) ;; *) printf 'Unexpected deployment record path\n' >&2; exit 1 ;; esac
test -f "$record/env.before.private"
test -f "$record/compose.element.before.yaml"
test -s "$record/backup-path"
image=$(cat "$record/image.before")
docker image inspect "$image" >/dev/null
cd /opt/icloud-mail
if [ "${2:-}" = --check ]; then
  printf 'Rollback inputs and previous image available; no deployment changes made.\n'
  exit 0
fi
install -m 0600 "$record/env.before.private" .env
install -m 0644 "$record/compose.element.before.yaml" compose.element.yaml
docker compose config --quiet
docker compose up -d --pull never --wait --wait-timeout 180
printf 'Previous application and frontend restored; account data and task tables retained.\n'
