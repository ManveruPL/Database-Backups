# Architecture

**Database Backups** is a single Go module monorepo containing two entrypoints — the **Wails v2 + React desktop app** and the **`dbbackup-cli` companion CLI** — that share the exact same `internal/` engine and SQLite database.

## System Overview

```mermaid
flowchart LR
    subgraph UI["Frontend (React + TS + Tailwind)"]
        Dash["Dashboard & Progress"]
        Form["Profile Form"]
        Hist["Run & Restore History"]
        Verify["Verify Modal & Restore Wizard"]
        Settings["Settings & Notifications"]
    end

    subgraph Entry["Entrypoints"]
        Wails["Wails v2 App + Systray (app.go)"]
        CLI["dbbackup-cli (cmd/dbbackup-cli)"]
    end

    subgraph Core["Shared Go Core (internal/)"]
        Sched["scheduler (robfig/cron/v3)"]
        Backup["backup engine"]
        Restore["restore engine & sandbox"]
        Retention["retention policy & disk guard"]
        Store["storage (modernc.org/sqlite)"]
        Crypto["crypto vault (AES-256-GCM)"]
        Notify["notify (SMTP / Google Chat / Slack)"]
    end

    Disk["Local Backup Drive (.sql.gz)"]
    Servers["MySQL / MariaDB Hosts (SSH / Direct)"]

    UI <--> Wails
    Wails --> Core
    CLI --> Core
    Sched --> Backup
    Sched --> Retention
    Backup --> Crypto
    Backup --> Store
    Backup --> Retention
    Backup --> Notify
    Backup --> Servers
    Backup --> Disk
    Restore --> Backup
    Restore --> Store
    Restore --> Servers
    Restore --> Disk
```

## Repository Layout

```text
db-backup/
├── main.go                    # Wails entrypoint, single-instance lock, --minimized handling
├── app.go                     # Wails-bound IPC methods & event emitters
├── wails.json                 # Wails v2 configuration & product metadata
├── cmd/dbbackup-cli/main.go   # Companion CLI (list, test, run, prune, verify, restore, daemon, ...)
├── internal/
│   ├── autostart/             # OS login autostart (Windows Run, macOS LaunchAgent, Linux .desktop)
│   ├── backup/                # Backup engine, SSH stream/SFTP, direct mysqldump, verifier, lockfiles
│   ├── crypto/                # AES-256-GCM vault (OS Keychain, vault.key, Argon2id passphrase)
│   ├── models/                # Shared DTOs & constants for Go and generated Wails TS bindings
│   ├── notify/                # Failure & warning notifications (SMTP, Google Chat, Slack)
│   ├── restore/               # Level 1 inspector, streaming filters, Level 2 sandbox, restore engine
│   ├── retention/             # Retention evaluator (days/count/both/gfs), safe pruner, disk guard
│   ├── scheduler/             # Cron scheduler, bounded worker pool, missed-run catch-up, cleanup sweep
│   ├── storage/               # SQLite store, schema migrations (v1–v4), profile/run/restore/export repos
│   ├── tray/                  # System tray integration (energye/systray)
│   └── version/               # Build-time version/commit/date metadata
├── frontend/
│   ├── src/App.tsx            # Top-level tabs, global file picker, event subscriptions
│   ├── src/components/        # Dashboard, forms, history, verify modal, restore wizard, settings
│   ├── src/lib/wails.ts       # Typed wrapper around Wails bindings & events
│   ├── src/lib/format.ts      # Byte, duration, timestamp, retention, and operation labels
│   └── src/wailsjs/           # Auto-generated Wails bindings (do not edit manually)
├── build/                     # Platform icons, manifests, NSIS / launchd / systemd installer assets
├── scripts/                   # Cross-platform packaging scripts (Windows, macOS, Linux)
├── testenv/                   # Docker Compose integration test stack (MySQL 8, OpenSSH, Mailpit)
└── docs/                      # Living documentation & archived implementation plans
```

## SQLite Storage & Migrations

Database path resolution (`storage.DefaultDBPath()`):
1. `DATABASE_BACKUPS_DB` environment variable (or CLI `--db <path>`).
2. Shared system service DB when `<SystemDataDir>/.service-mode` exists and `vault.key` is readable:
   - Windows: `%ProgramData%\DatabaseBackups\backups.db`
   - macOS: `/Library/Application Support/DatabaseBackups/backups.db`
   - Linux: `/var/lib/database-backups/backups.db`
3. Per-user OS app data directory:
   - Windows: `%LOCALAPPDATA%\DatabaseBackups\backups.db`
   - macOS: `~/Library/Application Support/DatabaseBackups/backups.db`
   - Linux: `~/.config/database-backups/backups.db`

Every connection enables:
- `PRAGMA foreign_keys = ON`
- `PRAGMA journal_mode = WAL`
- `PRAGMA busy_timeout = 5000`

### Schema Versions (`internal/storage/db.go`)
- **v1**: `profiles`, `backup_runs` (with `ON DELETE CASCADE`), `settings`, `idx_backup_runs_profile_started`.
- **v2**: `profiles.size_change_warn_percent`, `backup_runs.warning_message`.
- **v3**: `profiles.{auto_cleanup, retention_mode, retention_days, retention_min_keep, retention_gfs_json}`, `backup_runs.pruned_reason` (preserving existing `retention_count = 0` profiles with `auto_cleanup = 0`).
- **v4**: `restore_runs` and `idx_restore_runs_started` for auditing `verify_file`, `test_restore`, and `restore` operations.

### Crash Recovery
On startup, `Store.RecoverStaleRuns` sweeps leftover `status = 'running'` rows in **both** `backup_runs` and `restore_runs`, marking them `'failed'` with an interrupted message and setting `finished_at`.

## Concurrency & Locking

- **Scheduler worker pool**: Bounded by `settings.max_concurrent_jobs` (default `3`), supporting per-profile cancellation and timeouts (`timeout_seconds`).
- **Cross-process lockfiles**: `backup.TryAcquireProfileLock(store.LockDir(), profileID)` prevents overlapping backups, restores, or retention cleanups on the same profile across GUI, CLI, and background daemon processes.
- **Safety-backup lock order**: `restore.Engine.RunRestoreWithID` executes any requested safety backup **before** acquiring the restore profile lock, because `backup.Engine.RunBackup` acquires that lock itself.

## Wails IPC Contract (`app.go` ↔ `frontend/src/lib/wails.ts`)

### Bound Methods
- **Profiles & Dashboard**: `GetDashboard`, `GetProfile`, `SaveProfile`, `DeleteProfile`, `ToggleProfileEnabled`, `ResetHostKeyFingerprint`, `TestConnection`
- **Backup Execution**: `RunBackup`, `RunAllDue`, `CancelBackup`, `GetHistory`
- **Retention**: `PreviewPrune`, `RunPrune`, `CheckDiskStatus`
- **Verify & Restore**: `InspectBackup`, `TestRestoreTarget`, `StartTestRestore`, `StartRestore`, `CancelRestore`, `GetRestoreHistory`
- **Settings, Bundles & Alerts**: `GetSettings`, `SaveSettings`, `ExportProfilesDialog`, `ImportProfilesDialog`, `GetNotificationSettings`, `SaveNotificationSettings`, `TestNotification`
- **System / UI**: `PickFolder`, `PickFile`, `OpenFolder`, `GetVersion`, `Quit`

### Events
- `backup:progress` (`models.ProgressEvent`)
- `backup:completed` (`models.BackupCompletedEvent`)
- `schedule:updated` (`boolean`)
- `retention:cleaned` (`models.PruneSummary`)
- `restore:progress` (`models.RestoreProgressEvent`)
- `restore:completed` (`models.RestoreRun`)
