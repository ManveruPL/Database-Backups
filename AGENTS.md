# AGENTS.md

Instructions for AI coding agents working in **Database Backups** (`github.com/ManveruPL/Database-Backups`, currently v0.3).

## Project Summary

Cross-platform MySQL/MariaDB backup, verification, retention, and cross-server restore utility (Go + Wails v2 + React + SQLite). Two entrypoints share the exact same `internal/` core:
- Desktop GUI + system tray: `main.go`, `app.go`, `frontend/`
- Companion CLI / headless daemon: `cmd/dbbackup-cli/main.go`

## Package Map

| Path | Responsibility |
| --- | --- |
| `internal/models/` | Shared Go DTOs and constants (source of truth for Wails TS bindings) |
| `internal/crypto/` | AES-256-GCM vault (shared `vault.key`, Argon2id passphrase fallback, or OS Keychain) |
| `internal/storage/` | Pure-Go SQLite (`modernc.org/sqlite`), migrations v1–v4, profile/run/restore/settings/export repos |
| `internal/backup/` | Backup orchestrator, `ssh_stream` / `ssh_sftp` / `direct`, SSH client/TOFU, POSIX helpers, CRC+trailer verifier, cross-process lockfiles |
| `internal/retention/` | Pure `EvaluateRetention` (`days`/`count`/`both`/`gfs`), safe pruner, mount-root & disk-space guard |
| `internal/restore/` | Level 1 offline inspector, chunk-safe SQL compatibility filters, remote `0600` `.cnf` helper, Level 2 temp-DB/Docker sandbox, restore engine |
| `internal/scheduler/` | `robfig/cron/v3` scheduler, bounded worker pool, missed-run catch-up, periodic cleanup sweep |
| `internal/notify/` | SMTP, Google Workspace Chat (`cardsV2`), and Slack webhook failure/warning alerts |
| `internal/autostart/` | OS login autostart (Windows Registry `Run`, macOS LaunchAgent, Linux `.desktop`) |
| `internal/tray/` | System tray integration (`energye/systray`) |
| `internal/version/` | Build-time version/commit/date metadata |
| `frontend/src/` | React 19 + TypeScript + Vite + Tailwind v4 UI (`src/wailsjs/` is auto-generated) |
| `testenv/` | Docker Compose integration test stack (MySQL 8 source & restore, OpenSSH, Mailpit) |
| `docs/` | Maintained documentation ([docs/README.md](docs/README.md)); archived plans in `docs/archive/` |

## Non-Negotiable Engineering & Security Invariants

1. **Never put DB or SSH passwords in `argv` or logs.**
   - Backups (`ssh_stream`/`ssh_sftp`): pass `MYSQL_PWD` over `session.StdinPipe()` line 1 (`mysqldump` ignores stdin).
   - Restores (`ssh_stream`/`ssh_sftp`): write a remote `0600` `--defaults-extra-file` (`internal/restore/cnf.go`) cleaned up by both shell `trap 'rm -f ...' EXIT` and Go `defer`.
   - Direct mode: pass `MYSQL_PWD` in `cmd.Env` via `backup.EnvWithMySQLPassword`.
   - Ad-hoc custom restore target secrets (`models.RestoreTargetSecrets`) stay strictly in memory — never persist them to SQLite.
2. **Never use `ssh.InsecureIgnoreHostKey()`.** Always use `backup.BuildHostKeyCallback` (`~/.ssh/known_hosts` + TOFU SHA-256 pinning). Never pin fingerprints for custom ad-hoc restore targets.
3. **Never use `bufio.Scanner` on SQL dumps.** WordPress `INSERT` lines routinely exceed 64 KB. Stream with `bufio.Reader.ReadSlice('\n')` in both `internal/restore/inspect.go` and `internal/restore/filter.go`.
4. **Never hold `backup.TryAcquireProfileLock` across `backup.Engine.RunBackup`.** In `internal/restore/engine.go`, any requested safety backup **must** run *before* acquiring the restore profile lock to prevent self-deadlock.
5. **Redirect `mysql` stdout to `>/dev/null` inside POSIX FD 3 pipelines** (`internal/restore/ssh_stream.go`, `internal/restore/ssh_sftp.go`) so query output never corrupts `$st` exit-status parsing.
6. **Preserve SQLite & filesystem safety guards:**
   - Keep `PRAGMA foreign_keys = ON`, `journal_mode = WAL`, and `busy_timeout = 5000` on every connection.
   - Keep `retention.CheckDestinationRoot` (unmounted-drive guard) and path-containment checks intact.
   - Append new schema changes as numbered entries in `migrations` inside `internal/storage/db.go` — never rewrite applied migrations.
   - Extend `Store.RecoverStaleRuns` if adding new long-running job tables.
7. **Sync Wails bindings after IPC/DTO changes.** Whenever exported methods in `app.go` or structs in `internal/models/types.go` change, run `wails generate module` and update `frontend/src/lib/wails.ts`. Never hand-edit `frontend/src/wailsjs/`.
8. **Respect `go.mod` dependency acyclicity:** `internal/restore` may import `internal/backup`; `internal/retention` and `internal/scheduler` stay decoupled via callbacks (e.g., `TryLock`).

## Verification Commands

```sh
# Go (Linux CI — CGO + webkit2_41 + race detector)
go vet -tags webkit2_41 ./...
go test -tags webkit2_41 -race -count=1 ./...

# Go (Windows — CGO_ENABLED=0, no gcc for -race)
go vet ./...
go test -count=1 ./...

# Companion CLI
go build -o dbbackup-cli ./cmd/dbbackup-cli

# Frontend (all must pass)
cd frontend && npx oxlint && npx oxfmt --check src && npx knip && npx react-doctor --yes && npx tsc --noEmit && npm run build

# Wails bindings & desktop build (on Windows: C:\Users\<user>\go\bin\wails.exe if not in PATH)
wails generate module
wails build

# Docker integration tests
docker compose -f testenv/docker-compose.yml up -d --build --wait
go test -v -tags=integration -count=1 ./internal/restore/... ./internal/backup/...
docker compose -f testenv/docker-compose.yml down -v
```

## Release Checklist

When asked to release version `X.Y`:
1. Bump version in all 8 files:
   - `internal/version/version.go` (`X.Y`)
   - `wails.json` (`X.Y.0`)
   - `frontend/package.json` (`X.Y.0`)
   - `frontend/package-lock.json` (root + `packages[""]`, `X.Y.0`)
   - `build/windows/installer/database-backups.nsi` (`APP_VERSION "X.Y"`, `VIProductVersion "X.Y.0.0"`)
   - `scripts/build-windows-installer.ps1`, `scripts/build-linux-packages.sh`, `scripts/build-macos-pkg.sh` (`X.Y`)
2. Add release notes under `## [X.Y] - YYYY-MM-DD` in `CHANGELOG.md`.
3. Run verification tests, commit `chore: bump version to X.Y and update CHANGELOG.md`, tag `git tag -a X.Y -m "Release X.Y: ..."`, and push only when requested.

## Further Reading

- [docs/architecture.md](docs/architecture.md)
- [docs/security.md](docs/security.md)
- [docs/retention.md](docs/retention.md)
- [docs/restore-and-verification.md](docs/restore-and-verification.md)
- [docs/cli-reference.md](docs/cli-reference.md)
- [docs/development.md](docs/development.md)
- [docs/archive/README.md](docs/archive/README.md) (historical plans for v0.1–v0.3)
