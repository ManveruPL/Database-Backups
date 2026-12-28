#!/usr/bin/env bash
set -euo pipefail

SERVICE_USER="database-backups"
SERVICE_GROUP="database-backups"
DATA_DIR="/var/lib/database-backups"
SERVICE_NAME="database-backups.service"
CLI_BIN="/usr/bin/dbbackup-cli"
DESKTOP_SRC="/usr/share/applications/database-backups.desktop"

if ! getent group "${SERVICE_GROUP}" >/dev/null 2>&1; then
  if command -v groupadd >/dev/null 2>&1; then
    groupadd --system "${SERVICE_GROUP}"
  elif command -v addgroup >/dev/null 2>&1; then
    addgroup --system "${SERVICE_GROUP}"
  fi
fi

if ! getent passwd "${SERVICE_USER}" >/dev/null 2>&1; then
  if command -v useradd >/dev/null 2>&1; then
    useradd --system --gid "${SERVICE_GROUP}" --home-dir "${DATA_DIR}" --shell /usr/sbin/nologin --comment "Database Backups Scheduler" "${SERVICE_USER}"
  elif command -v adduser >/dev/null 2>&1; then
    adduser --system --ingroup "${SERVICE_GROUP}" --home "${DATA_DIR}" --no-create-home --shell /usr/sbin/nologin "${SERVICE_USER}"
  fi
fi

mkdir -p "${DATA_DIR}"
"${CLI_BIN}" vault init --dir "${DATA_DIR}" --mode 0660
chown -R "${SERVICE_USER}:${SERVICE_GROUP}" "${DATA_DIR}"
chmod 2770 "${DATA_DIR}"
for f in "${DATA_DIR}/vault.key" "${DATA_DIR}/backups.db" "${DATA_DIR}/backups.db-wal" "${DATA_DIR}/backups.db-shm"; do
  if [ -e "$f" ]; then
    chmod 0660 "$f"
  fi
done

ADDED_GROUP_USER=""
if [ -n "${SUDO_USER:-}" ] && [ "${SUDO_USER}" != "root" ] && id "${SUDO_USER}" >/dev/null 2>&1; then
  if ! id -nG "${SUDO_USER}" | tr ' ' '\n' | grep -qx "${SERVICE_GROUP}"; then
    usermod -aG "${SERVICE_GROUP}" "${SUDO_USER}" || true
    ADDED_GROUP_USER="${SUDO_USER}"
  fi

  USER_HOME="$(getent passwd "${SUDO_USER}" | cut -d: -f6)"
  USER_DESKTOP=""
  if command -v xdg-user-dir >/dev/null 2>&1; then
    USER_DESKTOP="$(su -s /bin/sh "${SUDO_USER}" -c 'xdg-user-dir DESKTOP' 2>/dev/null || true)"
  fi
  if [ -z "${USER_DESKTOP}" ] || [ ! -d "${USER_DESKTOP}" ]; then
    USER_DESKTOP="${USER_HOME}/Desktop"
  fi

  if [ -d "${USER_DESKTOP}" ] && [ -f "${DESKTOP_SRC}" ]; then
    cp -f "${DESKTOP_SRC}" "${USER_DESKTOP}/database-backups.desktop"
    chown "${SUDO_USER}:" "${USER_DESKTOP}/database-backups.desktop" || true
    chmod 0755 "${USER_DESKTOP}/database-backups.desktop" || true
    if command -v gio >/dev/null 2>&1; then
      su -s /bin/sh "${SUDO_USER}" -c "gio set '${USER_DESKTOP}/database-backups.desktop' metadata::trusted true" >/dev/null 2>&1 || true
    fi
  fi
fi

if [ -d /run/systemd/system ] && command -v systemctl >/dev/null 2>&1; then
  systemctl daemon-reload || true
  systemctl enable --now "${SERVICE_NAME}" || true
fi

if command -v update-desktop-database >/dev/null 2>&1; then
  update-desktop-database /usr/share/applications >/dev/null 2>&1 || true
fi
if command -v gtk-update-icon-cache >/dev/null 2>&1; then
  gtk-update-icon-cache -f -t /usr/share/icons/hicolor >/dev/null 2>&1 || true
fi

echo ""
echo "Database Backups installed successfully!"
echo "  UI app : database-backups (also in your application menu)"
echo "  CLI    : dbbackup-cli (already in PATH)"
echo "  Service: sudo systemctl status ${SERVICE_NAME}"
echo "  Data   : ${DATA_DIR}"
if [ -n "${ADDED_GROUP_USER}" ]; then
  echo "  Note   : ${ADDED_GROUP_USER} was added to group '${SERVICE_GROUP}'. Log out and back in once so the UI/CLI shares the service database."
fi
echo ""
