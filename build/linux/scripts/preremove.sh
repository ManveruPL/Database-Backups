#!/usr/bin/env bash
set -euo pipefail

SERVICE_NAME="database-backups.service"
DO_REMOVE=0

case "${1:-}" in
  remove|purge|0)
    DO_REMOVE=1
    ;;
esac

if [ "${DO_REMOVE}" -eq 1 ] && [ -d /run/systemd/system ] && command -v systemctl >/dev/null 2>&1; then
  systemctl disable --now "${SERVICE_NAME}" >/dev/null 2>&1 || true
fi
