# Development Guide

## Prerequisites

- **Go** 1.22+ (repo module targets Go 1.27.5)
- **Node.js** 20+ and `npm`
- **Wails v2 CLI**:
  ```sh
  go install github.com/wailsapp/wails/v2/cmd/wails@latest
  ```
- **Linux only** (desktop build / `go vet`/`go test` on root):
  ```sh
  sudo apt-get install -y libgtk-3-dev libwebkit2gtk-4.1-dev libayatana-appindicator3-dev pkg-config
  ```
- **Docker** (optional, required for integration tests and local Docker sandbox test-restores)

## Common Commands

### Go Verification & CLI Build
```sh
# Linux (with CGO + webkit2_41 tag, matching CI)
go vet -tags webkit2_41 ./...
go test -tags webkit2_41 -race -count=1 ./...

# Windows (without CGO/gcc, -race is unavailable)
go vet ./...
go test -count=1 ./...

# Build companion CLI
go build -o dbbackup-cli ./cmd/dbbackup-cli
```

### Wails Bindings & Desktop Build
Whenever you modify exported methods on `App` (`app.go`) or DTOs in `internal/models/types.go`, regenerate the TypeScript bindings before checking the frontend:

```sh
wails generate module
wails build
```

On Windows, if `%GOPATH%\bin` is not in `PATH`, invoke `C:\Users\<user>\go\bin\wails.exe`.

### Frontend Quality Suite & Build
```sh
cd frontend
npx oxlint
npx oxfmt --check src    # use --write src to format
npx knip
npx react-doctor --yes
npx tsc --noEmit
npm run build
```

## Docker Integration Tests (`testenv/`)

The isolated Docker Compose stack provides MySQL 8 source & restore servers, OpenSSH (with `mariadb-dump`/`mysql`/`sftp`), and Mailpit SMTP:

```powershell
# Start test stack
docker compose -f testenv/docker-compose.yml up -d --build --wait

# Run backup & restore integration tests
go test -v -tags=integration -count=1 ./internal/restore/... ./internal/backup/...

# Optional end-to-end CLI smoke test
pwsh -File testenv\run-usage-tests.ps1

# Tear down and remove volumes/networks
docker compose -f testenv/docker-compose.yml down -v
```

See [testenv/README.md](../testenv/README.md) for service ports and test credentials.

## Releasing a New Version

1. Bump the version in all 8 locations:
   - `internal/version/version.go` (`Version = "X.Y"`)
   - `wails.json` (`productVersion: "X.Y.0"`)
   - `frontend/package.json` (`version: "X.Y.0"`)
   - `frontend/package-lock.json` (root `version` and `packages[""].version`)
   - `build/windows/installer/database-backups.nsi` (`APP_VERSION` and `VIProductVersion`)
   - `scripts/build-windows-installer.ps1` (`$Version`)
   - `scripts/build-linux-packages.sh` (`VERSION`)
   - `scripts/build-macos-pkg.sh` (`VERSION`)
2. Add release notes at the top of [CHANGELOG.md](../CHANGELOG.md).
3. Run `go vet ./... && go test ./...` (and frontend checks if UI changed).
4. Commit, create an annotated tag, and push (tags matching `[0-9]*` or `v*` trigger [.github/workflows/release.yml](../.github/workflows/release.yml)):
   ```sh
   git commit -m "chore: bump version to X.Y and update CHANGELOG.md"
   git tag -a X.Y -m "Release X.Y: <summary>"
   git push origin master X.Y
   ```
