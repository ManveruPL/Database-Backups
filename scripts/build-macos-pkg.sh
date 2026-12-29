#!/usr/bin/env bash
set -euo pipefail

VERSION="${1:-0.3.1}"
REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
DIST_DIR="${REPO_ROOT}/dist"
STAGE="${DIST_DIR}/macos-stage"
PKG_DIR="${STAGE}/pkgs"

cd "${REPO_ROOT}"
mkdir -p "${DIST_DIR}"
rm -rf "${STAGE}"
mkdir -p "${PKG_DIR}" \
  "${STAGE}/app/Applications" \
  "${STAGE}/app/usr/local/share/database-backups" \
  "${STAGE}/cli/usr/local/bin" \
  "${STAGE}/cli/etc/paths.d" \
  "${STAGE}/service/Library/LaunchDaemons"

if [ ! -d "build/bin/Database Backups.app" ] || [ ! -f "build/bin/dbbackup-cli" ]; then
  echo "error: build/bin/Database Backups.app and build/bin/dbbackup-cli must exist first" >&2
  exit 1
fi

chmod +x \
  build/darwin/installer/scripts/desktop-shortcut/postinstall \
  build/darwin/installer/scripts/service/postinstall \
  build/darwin/installer/scripts/open-app/postinstall \
  build/darwin/installer/uninstall.sh

# 1. Portable ZIP archive
ZIP_FILE="${DIST_DIR}/database-backups-${VERSION}-macos-universal.zip"
echo "Packaging portable archive: ${ZIP_FILE}"
(
  cd build/bin
  ditto -c -k --keepParent "Database Backups.app" "${ZIP_FILE}"
  zip -u "${ZIP_FILE}" dbbackup-cli
)
(cd "${DIST_DIR}" && shasum -a 256 "$(basename "${ZIP_FILE}")" > "$(basename "${ZIP_FILE}").sha256")

# 2. Component packages for macOS Installer (.pkg)
cp -R "build/bin/Database Backups.app" "${STAGE}/app/Applications/"
cp build/darwin/installer/uninstall.sh "${STAGE}/app/usr/local/share/database-backups/uninstall.sh"
chmod 0755 "${STAGE}/app/usr/local/share/database-backups/uninstall.sh"
pkgbuild \
  --root "${STAGE}/app" \
  --identifier com.manverupl.databasebackups.pkg.app \
  --version "${VERSION}" \
  --install-location / \
  "${PKG_DIR}/app.pkg"

cp build/bin/dbbackup-cli "${STAGE}/cli/usr/local/bin/dbbackup-cli"
chmod 0755 "${STAGE}/cli/usr/local/bin/dbbackup-cli"
printf "/usr/local/bin\n" > "${STAGE}/cli/etc/paths.d/database-backups"
chmod 0644 "${STAGE}/cli/etc/paths.d/database-backups"
pkgbuild \
  --root "${STAGE}/cli" \
  --identifier com.manverupl.databasebackups.pkg.cli \
  --version "${VERSION}" \
  --install-location / \
  "${PKG_DIR}/cli.pkg"

pkgbuild \
  --nopayload \
  --scripts build/darwin/installer/scripts/desktop-shortcut \
  --identifier com.manverupl.databasebackups.pkg.desktop \
  --version "${VERSION}" \
  "${PKG_DIR}/desktop-shortcut.pkg"

cp build/darwin/installer/com.manverupl.databasebackups.daemon.plist \
  "${STAGE}/service/Library/LaunchDaemons/com.manverupl.databasebackups.daemon.plist"
chmod 0644 "${STAGE}/service/Library/LaunchDaemons/com.manverupl.databasebackups.daemon.plist"
pkgbuild \
  --root "${STAGE}/service" \
  --scripts build/darwin/installer/scripts/service \
  --identifier com.manverupl.databasebackups.pkg.service \
  --version "${VERSION}" \
  --install-location / \
  "${PKG_DIR}/service.pkg"

pkgbuild \
  --nopayload \
  --scripts build/darwin/installer/scripts/open-app \
  --identifier com.manverupl.databasebackups.pkg.open \
  --version "${VERSION}" \
  "${PKG_DIR}/open-app.pkg"

# 3. Combined Installer wizard (.pkg)
sed "s/__VERSION__/${VERSION}/g" build/darwin/installer/distribution.xml > "${STAGE}/distribution.xml"
PKG_FILE="${DIST_DIR}/database-backups-${VERSION}-macos-universal.pkg"
echo "Building macOS universal installer: ${PKG_FILE}"
productbuild \
  --distribution "${STAGE}/distribution.xml" \
  --package-path "${PKG_DIR}" \
  --resources "${REPO_ROOT}" \
  "${PKG_FILE}"
(cd "${DIST_DIR}" && shasum -a 256 "$(basename "${PKG_FILE}")" > "$(basename "${PKG_FILE}").sha256")

rm -rf "${STAGE}"

echo ""
echo "macOS artifacts created:"
ls -lh "${PKG_FILE}" "${ZIP_FILE}"
