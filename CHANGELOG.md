# Changelog

All notable changes to **Database Backups** are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/).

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
