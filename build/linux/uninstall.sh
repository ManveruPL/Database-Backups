#!/usr/bin/env bash
set -euo pipefail

PURGE=0
for arg in "$@"; do
  case "$arg" in
    --purge) PURGE=1 ;;
    --help|-h)
      echo "Usage: sudo ./uninstall.sh [--purge]"
      exit 0
      ;;
    *)
      echo "Unknown option: $arg" >&2
      exit 2
      ;;
  esac
done

if [ "$(id -u)" -ne 0 ]; then
  echo "Please run as root (e.g. sudo ./uninstall.sh)." >&2
  exit 1
fi

SERVICE_NAME="database-backups.service"
if [ -d /run/systemd/system ] && command -v systemctl >/dev/null 2>&1; then
  systemctl disable --now "${SERVICE_NAME}" >/dev/null 2>&1 || true
fi
rm -f "/etc/systemd/system/${SERVICE_NAME}"
if [ -d /run/systemd/system ] && command -v systemctl >/dev/null 2>&1; then
  systemctl daemon-reload >/dev/null 2>&1 || true
fi

rm -f /usr/local/bin/database-backups
rm -f /usr/local/bin/dbbackup-cli
rm -f /etc/profile.d/database-backups.sh
rm -f /usr/share/applications/database-backups.desktop
rm -f /usr/share/icons/hicolor/256x256/apps/database-backups.png
rm -rf /usr/local/share/database-backups

if [ -n "${SUDO_USER:-}" ] && [ "${SUDO_USER}" != "root" ] && id "${SUDO_USER}" >/dev/null 2>&1; then
  USER_HOME="$(getent passwd "${SUDO_USER}" | cut -d: -f6)"
  rm -f "${USER_HOME}/Desktop/database-backups.desktop"
fi

if [ "${PURGE}" -eq 1 ]; then
  rm -rf /var/lib/database-backups
  echo "Database Backups and all data in /var/lib/database-backups removed."
else
  echo "Database Backups removed. Data in /var/lib/database-backups was preserved (pass --purge to delete)."
fi

if command -v update-desktop-database >/dev/null 2>&1; then
  update-desktop-database /usr/share/applications >/dev/null 2>&1 || true
fi
if command -v gtk-update-icon-cache >/dev/null 2>&1; then
  gtk-update-icon-cache -f -t /usr/share/icons/hicolor >/dev/null 2>&1 || true
fi
