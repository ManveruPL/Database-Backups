#!/usr/bin/env bash
set -euo pipefail

VERSION="${1:-0.3.1}"
REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
DIST_DIR="${REPO_ROOT}/dist"
STAGE_DIR="${DIST_DIR}/linux-stage"

cd "${REPO_ROOT}"
mkdir -p "${DIST_DIR}"
rm -rf "${STAGE_DIR}"
mkdir -p "${STAGE_DIR}"

if [ ! -f build/bin/database-backups ] || [ ! -f build/bin/dbbackup-cli ]; then
  echo "error: build/bin/database-backups and build/bin/dbbackup-cli must exist first" >&2
  exit 1
fi

chmod +x \
  build/linux/scripts/postinstall.sh \
  build/linux/scripts/preremove.sh \
  build/linux/scripts/postremove.sh \
  build/linux/install.sh \
  build/linux/uninstall.sh

if ! command -v nfpm >/dev/null 2>&1; then
  echo "error: nfpm not found. Install with: go install github.com/goreleaser/nfpm/v2/cmd/nfpm@latest" >&2
  exit 1
fi

DEB_FILE="${DIST_DIR}/database-backups-${VERSION}_amd64.deb"
RPM_FILE="${DIST_DIR}/database-backups-${VERSION}-1.x86_64.rpm"
TAR_FILE="${DIST_DIR}/database-backups-${VERSION}-linux-amd64.tar.gz"

echo "Building .deb package..."
VERSION="${VERSION}" nfpm package -f build/linux/nfpm.yaml -p deb -t "${DEB_FILE}"

echo "Building .rpm package..."
VERSION="${VERSION}" nfpm package -f build/linux/nfpm.yaml -p rpm -t "${RPM_FILE}"

echo "Building universal interactive tarball..."
cp build/bin/database-backups build/bin/dbbackup-cli "${STAGE_DIR}/"
cp build/linux/database-backups.desktop "${STAGE_DIR}/"
cp build/linux/database-backups.service "${STAGE_DIR}/"
cp build/linux/install.sh "${STAGE_DIR}/"
cp build/linux/uninstall.sh "${STAGE_DIR}/"
cp build/appicon.png "${STAGE_DIR}/database-backups.png"
cp LICENSE "${STAGE_DIR}/LICENSE"
chmod 0755 "${STAGE_DIR}/database-backups" "${STAGE_DIR}/dbbackup-cli" "${STAGE_DIR}/install.sh" "${STAGE_DIR}/uninstall.sh"
tar -czf "${TAR_FILE}" -C "${STAGE_DIR}" .
rm -rf "${STAGE_DIR}"

(
  cd "${DIST_DIR}"
  for f in "$(basename "${DEB_FILE}")" "$(basename "${RPM_FILE}")" "$(basename "${TAR_FILE}")"; do
    sha256sum "${f}" > "${f}.sha256"
  done
)

echo ""
echo "Linux artifacts created:"
ls -lh "${DEB_FILE}" "${RPM_FILE}" "${TAR_FILE}"
