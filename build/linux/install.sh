#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
PREFIX="/usr/local"
BIN_DIR="${PREFIX}/bin"
DESKTOP_DST="/usr/share/applications/database-backups.desktop"
ICON_DST="/usr/share/icons/hicolor/256x256/apps/database-backups.png"
SERVICE_NAME="database-backups.service"
SERVICE_DST="/etc/systemd/system/${SERVICE_NAME}"
SERVICE_USER="database-backups"
SERVICE_GROUP="database-backups"
DATA_DIR="/var/lib/database-backups"

ASSUME_YES=0
DO_DESKTOP=1
DO_SERVICE=1
DO_LAUNCH=1

for arg in "$@"; do
  case "$arg" in
    --yes|-y) ASSUME_YES=1 ;;
    --no-desktop) DO_DESKTOP=0 ;;
    --no-service) DO_SERVICE=0 ;;
    --no-launch) DO_LAUNCH=0 ;;
    --help|-h)
      echo "Usage: sudo ./install.sh [--yes] [--no-desktop] [--no-service] [--no-launch]"
      exit 0
      ;;
    *)
      echo "Unknown option: $arg" >&2
      exit 2
      ;;
  esac
done

if [ "$(id -u)" -ne 0 ]; then
  echo "Please run as root (e.g. sudo ./install.sh)." >&2
  exit 1
fi

ask_yn() {
  local prompt="$1"
  local default_val="$2"
  if [ "${ASSUME_YES}" -eq 1 ]; then
    [ "${default_val}" -eq 1 ] && return 0 || return 1
  fi
  if [ ! -t 0 ]; then
    [ "${default_val}" -eq 1 ] && return 0 || return 1
  fi
  local reply=""
  read -r -p "${prompt} [Y/n] " reply
  case "${reply}" in
    [nN]|[nN][oO]) return 1 ;;
    *) return 0 ;;
  esac
}

if [ "${ASSUME_YES}" -eq 0 ] && [ -t 0 ]; then
  if [ "${DO_DESKTOP}" -eq 1 ]; then
    ask_yn "Create a Desktop shortcut?" 1 || DO_DESKTOP=0
  fi
  if [ "${DO_SERVICE}" -eq 1 ]; then
    ask_yn "Install and start the systemd background scheduler service?" 1 || DO_SERVICE=0
  fi
  if [ "${DO_LAUNCH}" -eq 1 ]; then
    ask_yn "Launch Database Backups UI after installation?" 1 || DO_LAUNCH=0
  fi
fi

echo "Installing binaries to ${BIN_DIR}..."
install -d -m 0755 "${BIN_DIR}"
install -m 0755 "${SCRIPT_DIR}/database-backups" "${BIN_DIR}/database-backups"
install -m 0755 "${SCRIPT_DIR}/dbbackup-cli" "${BIN_DIR}/dbbackup-cli"
install -d -m 0755 "${PREFIX}/share/database-backups"
if [ -f "${SCRIPT_DIR}/uninstall.sh" ]; then
  install -m 0755 "${SCRIPT_DIR}/uninstall.sh" "${PREFIX}/share/database-backups/uninstall.sh"
fi
if [ -f "${SCRIPT_DIR}/LICENSE" ]; then
  install -m 0644 "${SCRIPT_DIR}/LICENSE" "${PREFIX}/share/database-backups/LICENSE"
fi

# Ensure /usr/local/bin is in PATH for login shells.
cat > /etc/profile.d/database-backups.sh <<'EOF'
case ":${PATH}:" in
  *:/usr/local/bin:*) ;;
  *) export PATH="/usr/local/bin:${PATH}" ;;
esac
EOF
chmod 0644 /etc/profile.d/database-backups.sh

echo "Installing desktop entry and icon..."
install -d -m 0755 "$(dirname "${DESKTOP_DST}")" "$(dirname "${ICON_DST}")"
sed "s|^Exec=.*|Exec=${BIN_DIR}/database-backups|" "${SCRIPT_DIR}/database-backups.desktop" > "${DESKTOP_DST}"
chmod 0644 "${DESKTOP_DST}"
install -m 0644 "${SCRIPT_DIR}/database-backups.png" "${ICON_DST}"

TARGET_USER="${SUDO_USER:-}"
if [ -n "${TARGET_USER}" ] && [ "${TARGET_USER}" != "root" ] && id "${TARGET_USER}" >/dev/null 2>&1; then
  USER_HOME="$(getent passwd "${TARGET_USER}" | cut -d: -f6)"
  USER_DESKTOP=""
  if command -v xdg-user-dir >/dev/null 2>&1; then
    USER_DESKTOP="$(su -s /bin/sh "${TARGET_USER}" -c 'xdg-user-dir DESKTOP' 2>/dev/null || true)"
  fi
  if [ -z "${USER_DESKTOP}" ] || [ ! -d "${USER_DESKTOP}" ]; then
    USER_DESKTOP="${USER_HOME}/Desktop"
  fi
fi

if [ "${DO_DESKTOP}" -eq 1 ] && [ -n "${USER_DESKTOP:-}" ] && [ -d "${USER_DESKTOP}" ]; then
  echo "Creating Desktop shortcut at ${USER_DESKTOP}/database-backups.desktop..."
  cp -f "${DESKTOP_DST}" "${USER_DESKTOP}/database-backups.desktop"
  chown "${TARGET_USER}:" "${USER_DESKTOP}/database-backups.desktop" || true
  chmod 0755 "${USER_DESKTOP}/database-backups.desktop" || true
  if command -v gio >/dev/null 2>&1; then
    su -s /bin/sh "${TARGET_USER}" -c "gio set '${USER_DESKTOP}/database-backups.desktop' metadata::trusted true" >/dev/null 2>&1 || true
  fi
fi

ADDED_GROUP_USER=""
if [ "${DO_SERVICE}" -eq 1 ]; then
  echo "Setting up systemd scheduler service (${SERVICE_NAME})..."
  if ! getent group "${SERVICE_GROUP}" >/dev/null 2>&1; then
    groupadd --system "${SERVICE_GROUP}" 2>/dev/null || addgroup --system "${SERVICE_GROUP}"
  fi
  if ! getent passwd "${SERVICE_USER}" >/dev/null 2>&1; then
    useradd --system --gid "${SERVICE_GROUP}" --home-dir "${DATA_DIR}" --shell /usr/sbin/nologin --comment "Database Backups Scheduler" "${SERVICE_USER}" 2>/dev/null \
      || adduser --system --ingroup "${SERVICE_GROUP}" --home "${DATA_DIR}" --no-create-home --shell /usr/sbin/nologin "${SERVICE_USER}"
  fi

  mkdir -p "${DATA_DIR}"
  "${BIN_DIR}/dbbackup-cli" vault init --dir "${DATA_DIR}" --mode 0660
  chown -R "${SERVICE_USER}:${SERVICE_GROUP}" "${DATA_DIR}"
  chmod 2770 "${DATA_DIR}"
  for f in "${DATA_DIR}/vault.key" "${DATA_DIR}/backups.db" "${DATA_DIR}/backups.db-wal" "${DATA_DIR}/backups.db-shm"; do
    if [ -e "$f" ]; then
      chmod 0660 "$f"
    fi
  done

  if [ -n "${TARGET_USER}" ] && [ "${TARGET_USER}" != "root" ] && id "${TARGET_USER}" >/dev/null 2>&1; then
    if ! id -nG "${TARGET_USER}" | tr ' ' '\n' | grep -qx "${SERVICE_GROUP}"; then
      usermod -aG "${SERVICE_GROUP}" "${TARGET_USER}" || true
      ADDED_GROUP_USER="${TARGET_USER}"
    fi
  fi

  sed "s|^ExecStart=.*|ExecStart=${BIN_DIR}/dbbackup-cli --db ${DATA_DIR}/backups.db daemon|" "${SCRIPT_DIR}/database-backups.service" > "${SERVICE_DST}"
  chmod 0644 "${SERVICE_DST}"

  if [ -d /run/systemd/system ] && command -v systemctl >/dev/null 2>&1; then
    systemctl daemon-reload
    systemctl enable --now "${SERVICE_NAME}"
  else
    echo "Warning: systemd is not active; unit file installed at ${SERVICE_DST} but not started."
  fi
fi

if command -v update-desktop-database >/dev/null 2>&1; then
  update-desktop-database /usr/share/applications >/dev/null 2>&1 || true
fi
if command -v gtk-update-icon-cache >/dev/null 2>&1; then
  gtk-update-icon-cache -f -t /usr/share/icons/hicolor >/dev/null 2>&1 || true
fi

if [ "${DO_LAUNCH}" -eq 1 ] && [ -n "${TARGET_USER}" ] && [ "${TARGET_USER}" != "root" ]; then
  if [ -n "${DISPLAY:-}" ] || [ -n "${WAYLAND_DISPLAY:-}" ]; then
    echo "Launching Database Backups UI..."
    su -s /bin/sh "${TARGET_USER}" -c "DISPLAY='${DISPLAY:-}' WAYLAND_DISPLAY='${WAYLAND_DISPLAY:-}' XDG_RUNTIME_DIR='${XDG_RUNTIME_DIR:-/run/user/$(id -u "${TARGET_USER}")}' nohup '${BIN_DIR}/database-backups' >/dev/null 2>&1 &" || true
  fi
fi

echo ""
echo "Database Backups installation complete!"
echo "  UI app    : database-backups"
echo "  CLI       : dbbackup-cli (installed in ${BIN_DIR}, added to PATH)"
if [ "${DO_SERVICE}" -eq 1 ]; then
  echo "  Service   : sudo systemctl status ${SERVICE_NAME}"
  echo "  Data dir  : ${DATA_DIR}"
fi
if [ -n "${ADDED_GROUP_USER}" ]; then
  echo "  Note      : ${ADDED_GROUP_USER} was added to group '${SERVICE_GROUP}'. Log out and back in once to share the service database."
fi
echo "  Uninstall : sudo ${PREFIX}/share/database-backups/uninstall.sh"
