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
  echo "Please run as root (e.g. sudo /usr/local/share/database-backups/uninstall.sh)." >&2
  exit 1
fi

LABEL="com.manverupl.databasebackups.daemon"
PLIST="/Library/LaunchDaemons/${LABEL}.plist"

launchctl bootout "system/${LABEL}" >/dev/null 2>&1 || launchctl unload -w "${PLIST}" >/dev/null 2>&1 || true
rm -f "${PLIST}"
rm -rf "/Applications/Database Backups.app"
rm -f /usr/local/bin/dbbackup-cli
rm -f /etc/paths.d/database-backups
rm -rf /usr/local/share/database-backups

CONSOLE_USER="$(stat -f "%Su" /dev/console 2>/dev/null || true)"
if [ -n "${CONSOLE_USER}" ] && [ "${CONSOLE_USER}" != "root" ] && [ "${CONSOLE_USER}" != "loginwindow" ]; then
  USER_HOME="$(dscl . -read "/Users/${CONSOLE_USER}" NFSHomeDirectory 2>/dev/null | awk '{print $2}' || true)"
  if [ -n "${USER_HOME}" ] && [ -L "${USER_HOME}/Desktop/Database Backups" ]; then
    rm -f "${USER_HOME}/Desktop/Database Backups"
  fi
fi

if [ "${PURGE}" -eq 1 ]; then
  rm -rf "/Library/Application Support/DatabaseBackups" "/Library/Logs/DatabaseBackups"
  echo "Database Backups and all shared service data removed."
else
  echo "Database Backups removed. Data in /Library/Application Support/DatabaseBackups was preserved (pass --purge to delete)."
fi
