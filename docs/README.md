# Documentation

Welcome to the documentation for **Database Backups** (v0.3) — a cross-platform MySQL/MariaDB backup, verification, retention, and restore utility built with **Go + Wails v2 + React**.

## Guides

| Guide | Topics |
| --- | --- |
| [architecture.md](architecture.md) | Monorepo layout, shared `internal/` packages, SQLite schema (v1–v4), concurrency/locking, and Wails IPC events |
| [security.md](security.md) | Credential vault (OS Keychain / shared service key / Argon2id), password transport, SSH host-key pinning, and filesystem safeguards |
| [retention.md](retention.md) | Per-profile retention policies (`days`, `count`, `both`, `gfs`), safety floor, background sweep, dry-run previews, and prune audit reasons |
| [restore-and-verification.md](restore-and-verification.md) | Level 1 offline verification, Level 2 sandbox test-restore (temp DB & Docker), cross-server restore, and compatibility filters |
| [cli-reference.md](cli-reference.md) | Complete `dbbackup-cli` command, flag, and environment variable reference |
| [development.md](development.md) | Prerequisites, test/lint/build commands, Docker integration tests (`testenv/`), and release checklist |

## Historical Records

Completed design plans are preserved under [archive/](archive/README.md):
- [archive/PLAN.md](archive/PLAN.md) (`0.1`)
- [archive/RETENTION_PLAN.md](archive/RETENTION_PLAN.md) (`0.2`)
- [archive/RESTORE_PLAN.md](archive/RESTORE_PLAN.md) (`0.3`)
