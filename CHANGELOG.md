# Changelog

All notable changes to **Database Backups** are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/).

## [0.3.1] - 2026-12-29

### Documentation
- Added comprehensive maintained documentation suite under `docs/` (`README.md`, `architecture.md`, `security.md`, `retention.md`, `restore-and-verification.md`, `cli-reference.md`, and `development.md`).
- Archived completed design plans for v0.1–v0.3 under `docs/archive/` (`PLAN.md`, `RETENTION_PLAN.md`, `RESTORE_PLAN.md`) with an archive index (`docs/archive/README.md`).
- Added `AGENTS.md` and `CLAUDE.md` documenting package layout, security/engineering invariants, verification commands, and release checklist.
- Updated `README.md` with v0.2 retention and v0.3 verification/restore highlights, CLI examples, documentation links, and corrected the license line to GNU GPL v3.0.

## [0.3] - 2026-12-29

### Added
- **Two-level backup verification (`internal/restore`)**:
  - **Level 1 — Offline Deep Verification**: Streams `.sql.gz` and plain `.sql` files without writing uncompressed SQL to disk or buffering multi-MB `INSERT` lines (`bufio.Reader.ReadSlice('\n')`), validating gzip magic/CRC32/ISIZE trailers, `-- Dump completed on ` trailer, header/source DB metadata, table list & count, statement counts (`INSERT`, `VIEW`, `TRIGGER`, `ROUTINE`), and compatibility flags (`DEFINER=`, MariaDB sandbox header, `GTID_PURGED` / `SQL_LOG_BIN`).
  - **Level 2 — Live Sandbox Test-Restore**: Imports a verified dump into either an isolated temporary database (`netivo_test_<id>`) on a saved profile/server or an ephemeral local Docker container (`mysql:8.0`, `mysql:8.4`, `mariadb:10.11`, `mariadb:11.4`, or custom image), verifies imported table counts, and tears down the sandbox automatically (with optional keep-for-inspection toggle).
- **Cross-server database restore engine**:
  - Restore any unpruned successful backup run or arbitrary `.sql.gz` / `.sql` file on disk to the **Original Profile**, **Another Saved Profile**, or an ad-hoc **Custom Server** (custom credentials stay strictly in memory and are never persisted to SQLite).
  - Supports **SSH Stream**, **SSH + SFTP Upload**, and **Direct MySQL** transfer modes using remote `0600` temporary `--defaults-extra-file` option files (never mixing DB passwords into SQL stdin or `argv`) and portable POSIX FD 3 exit-status capture.
- **Streaming SQL compatibility filters**:
  - Strip `DEFINER=` clauses (including standalone `/*!50017 DEFINER=...*/` trigger comments) and rewrite `SQL SECURITY DEFINER` → `SQL SECURITY INVOKER`.
  - Strip MariaDB sandbox mode header (`/*!999999\- enable the sandbox mode */`).
  - Strip single- and multi-line `GTID_PURGED` / `SQL_LOG_BIN` statements for non-`SUPER` and shared-hosting accounts.
- **Pre-restore safeguards & audit trail**:
  - Categorized pre-flight target check (`ssh`, `tools`, `mysql` version/MariaDB detection, `target_db` existence & table count, compatibility hints).
  - Optional target preparation (`Create DB if missing`, `Drop existing tables/views`).
  - Optional **safety backup before overwrite** (runs before acquiring the restore profile lock; aborts restore if safety backup fails).
  - Cross-process profile lock integration, typed target database name confirmation, and explicit override (`force`) for invalid/truncated source files.
  - **SQLite schema migration v4** adding `restore_runs` audit logging with crash recovery in `RecoverStaleRuns`.
- **CLI restore & verification commands**:
  - `dbbackup-cli verify <file-or-run-id> [--live-profile <id-or-name>] [--docker-image <img:tag>] [--keep-test-db]`
  - `dbbackup-cli restore <file-or-run-id> (--to-profile ... | --db-host ... --db-name ... --db-user ...) [--mode ...] [--strip-definer] [--strip-sandbox] [--strip-gtid] [--create-db] [--drop-tables] [--safety-backup] [--yes]` (also supports `DBBACKUP_DB_PASS`, `DBBACKUP_SSH_PASS`, and `DBBACKUP_SSH_KEY_PASS` env vars).
  - `dbbackup-cli restore-history [--limit N]`
- **Desktop UI verification & restore workflows**:
  - **Verify / Restore File** button in the header for arbitrary backup files on disk.
  - **`BackupVerifyModal`** with Level 1 results, collapsible detected table list, Level 2 sandbox runner (Saved Profile temp DB or local Docker), live progress, and handoff into the restore wizard.
  - 3-step **`RestoreWizardModal`** (Source & Verify → Target Server + connection test → Compatibility Filters, Safeguards, typed DB confirmation & live progress/cancel).
  - Per-run **Verify** / **Restore** actions and a **Verify / Restore** history view toggle in Run History.
  - Wails IPC methods `InspectBackup`, `TestRestoreTarget`, `StartTestRestore`, `StartRestore`, `CancelRestore`, `GetRestoreHistory`, and live `restore:progress` / `restore:completed` events.
- **Docker integration tests** covering Level 1 inspection (including `DEFINER` views & triggers), Level 2 temp-DB sandbox verification and teardown, cross-user restore with special-character passwords across `ssh_stream` and `ssh_sftp`, byte-identical UTF-8/emoji/binary rows, and mid-restore cancellation cleanup.

## [0.2] - 2026-12-29

### Added
- **Per-profile retention policies** controlling how long verified backups are kept:
  - **By Age (`days`)** — delete backups older than `retention_days` (default for new profiles: `30` days).
  - **By Count (`count`)** — keep the last `retention_count` verified backups.
  - **Age & Count (`both`)** — remove backups exceeding either threshold.
  - **Tiered GFS (`gfs`)** — Grandfather-Father-Son retention across daily, ISO weekly, and monthly buckets.
  - **Minimum safety floor (`retention_min_keep`)** — always preserve the newest `N` verified backups (default `1`), even when all backups exceed `retention_days`.
  - Per-profile **automatic cleanup toggle** (`auto_cleanup`).
- **SQLite schema migration v3** adding retention policy columns to `profiles` and `pruned_reason` audit tracking to `backup_runs`, while preserving existing `retention_count = 0` profiles as keep-all (`auto_cleanup = 0`, `retention_mode = 'count'`).
- **Legacy v1 encrypted bundle compatibility** — importing older exported profile bundles assigns safe retention defaults matching migration v3.
- **Safe retention cleanup executor** (`internal/retention`):
  - Pure, clock-injected `EvaluateRetention` policy evaluator.
  - Unmounted drive/mount-root guard (skips unavailable volumes without marking files missing).
  - Path-containment guard rejecting deletions outside the profile's `local_dest`.
  - Cross-process lock integration so cleanup never races with an active backup.
  - Dry-run preview support and `missing_on_disk` / `retention_age` / `retention_count` / `retention_gfs` / `manual` prune reason tracking.
- **Periodic background cleanup sweep** in the scheduler (`auto_cleanup_sweep_enabled` default `true`, `cleanup_cron` default `30 4 * * *`) with atomic overlap protection.
- **CLI retention support**:
  - New `dbbackup-cli prune [--profile <id-or-name>] [--dry-run]` command with reclaimable byte summary and per-profile skip/error reporting.
  - New `profile add` flags: `--auto-cleanup`, `--retention-mode`, `--retention-days`, `--retention-count`, `--retention-min-keep`, and `--retention-gfs` (`daily,weekly,monthly`). Existing `--retention` remains supported as a backward-compatible alias.
- **Desktop UI retention controls**:
  - Dedicated retention section in the profile editor with age presets (`7d`, `14d`, `30d`, `90d`, `1 year`), count, GFS tier inputs, and minimum keep floor.
  - Compact retention summary badges in the dashboard table.
  - **Preview Cleanup** / **Clean Now** flow and prune reason badges/tooltips in Run History.
  - **Automatic Cleanup Sweep** schedule settings and a global **Manual Cleanup Sweep** card in Settings.
  - Wails IPC methods `PreviewPrune`, `RunPrune`, and the `retention:cleaned` live event.

### Changed
- Post-backup pruning in the backup engine now respects `auto_cleanup` and reports reclaimed bytes in progress events.
- New profiles default to `auto_cleanup = true`, `retention_mode = 'days'`, `retention_days = 30`, and `retention_min_keep = 1`.

## [0.1.2] - 2026-12-29

### Fixed
- Enforced single GUI instance and restored the existing window from the system tray on relaunch.
- Updated macOS Release workflow runner to `macos-latest`.
- Added NSSM 2.24 download mirror fallback and caching for Windows installer builds.
- Split autostart tests by OS build tags and fixed Linux `webkit2_41` tags and `go:embed` placeholder in CI.

## [0.1.1] - 2026-12-29

### Added
- Native cross-platform installers with background scheduler services and `dbbackup-cli` added to `PATH`:
  - **Windows (x64)**: NSIS wizard installer with bundled NSSM service (`DatabaseBackups`).
  - **macOS (Universal)**: `.pkg` installer with `launchd` daemon (`com.manverupl.databasebackups.daemon`).
  - **Linux (x64)**: `.deb`, `.rpm`, and interactive tarball installer with `systemd` unit (`database-backups.service`).
- Shared service vault/DB mode (`dbbackup-cli vault init`) and deferred GUI startup initialization.
- GitHub Actions Release workflow publishing installers, portable archives, and `SHA256SUMS.txt`.

### Changed
- Switched project license to GNU GPL v3.0.

## [0.1] - 2026-12-28

### Added
- Cross-platform MySQL/MariaDB backup utility with **SSH Stream**, **SSH Dump + SFTP**, and **Direct** transfer modes.
- Atomic `.part` → `.sql.gz` writes with gzip CRC32 integrity and SQL completion trailer verification.
- Encrypted credential vault using AES-256-GCM and OS Keychain, plus Argon2id encrypted profile export/import bundles.
- Cron scheduler with bounded worker pool, per-profile cross-process locking, and missed-run catch-up on startup/wake.
- Disk-space guard with mount-root checks and configurable hard-stop behavior.
- Backup size anomaly detection warnings compared against recent verified runs.
- Failure and warning notifications via **SMTP**, **Google Workspace Chat**, and **Slack** webhooks.
- Wails v2 + React desktop UI with system tray support, login autostart, dashboard, profile editor, connection tester, run history, and settings.
- Companion `dbbackup-cli` with `list`, `test`, `run`, `profile`, `history`, `daemon`, and `notify test` commands.
- Docker Compose integration testing environment (MySQL 8, OpenSSH, Mailpit).
