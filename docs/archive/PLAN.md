# Netivo DB Backup (v2) — Architectural & Implementation Plan

## 1. Overview & Goals

**Netivo DB Backup v2** is a lightweight, fast, cross-platform desktop application and CLI designed to replace the legacy Windows-only `Netivo DB Backups` (.NET 8 / WinUI 3) tool. Its primary job is creating reliable, verified backups of WordPress and general MySQL/MariaDB databases (with room for PostgreSQL later).

### Target Environment
- **Primary deployment**: Local desktop PC with a **4 TB backup drive** and **outbound-only internet access** (no inbound ports, no web server exposed, no remote access required).
- **Cross-platform support**: Builds and runs natively on **Windows**, **macOS**, and **Linux** from a single codebase.

### Core Goals
1. **Zero corruption**: Eliminate the Windows SSH/encoding/CRLF corruption issues that plagued piped dumps while ensuring every backup passes integrity verification before being marked successful.
2. **Speed & efficiency**: Compress dumps on the fly (5–10x smaller transfers and disk usage) without sacrificing reliability on flaky hosts.
3. **Security by default**: Never expose database passwords in process lists (`ps`), prevent shell injection, and encrypt credentials cross-platform without DPAPI/Windows Hello lock-in.
4. **Autonomous operation**: Built-in cron scheduler, system tray background mode, concurrent backups, run history, disk-space checks, and retention pruning.
5. **Lightweight footprint**: ~12–18 MB single binary, ~25–35 MB RAM idle, instant startup, zero external runtime dependencies.

---

## 2. Legacy App Audit & Key Fixes

Analysis of `F:\Projects\VS\Netivo DB Backups` showed a solid conceptual design (shared library + CLI runner + GUI, InnoDB-safe dump flags, SSH key/password auth intent), undermined by Windows lock-in, a slow transfer pipeline, and several critical bugs:

| Legacy Issue (`Netivo DB Backups`) | Impact | Fix in v2 |
| --- | --- | --- |
| WinUI 3 (`WindowsAppSDKSelfContained=true`), `ProtectedData` (DPAPI), and Windows Hello (`UserConsentVerifier`) | Large Windows-only binary; impossible to run on macOS/Linux | **Go + Wails v2 + React** with cross-platform **OS Keychain + AES-256-GCM** encryption |
| Uncompressed remote `.sql` dumped to `$HOME/tmp/`, SSH disconnect, second SFTP connection, download raw file, then delete | Very slow on large WP databases, wastes bandwidth, fails if remote disk space is tight | **Default**: binary-safe compressed SSH stream (`mysqldump \| gzip -c`) over a single non-PTY session. **Fallback**: compressed remote `.sql.gz` + SFTP download |
| Windows SSH tunnel/pipe encoding & CRLF corruption | Corrupted `.sql` dumps (especially WordPress `utf8mb4` text & emojis) | Raw non-PTY binary byte stream (no Windows shell redirection), explicit `--default-character-set=utf8mb4`, and mandatory **gzip CRC32 verification** |
| `BackupConfig.Host` saved but `-h` never passed to `mysqldump` or `mysql` | Breaks any site where MySQL is not on `localhost` | Always pass `-h <host>` and `-P <port>` (with proper defaults) |
| `CheckConnection` fails whenever `stderr` is non-empty | False-positive failures on benign MySQL warnings (`Using a password on the command line interface can be insecure.`) | Validate strictly by **exit code** and query output; report actionable categorized errors |
| Raw interpolation `-p'{dbPassword}'` in remote shell command | Breaks on special characters, shell-injection risk, exposes password in `ps` | Strict POSIX single-quote escaping + pass password via `MYSQL_PWD` env var (never in `argv`) |
| `UseSSH` toggle labels inverted; Direct (non-SSH) mode silently unimplemented | Clicking Run on non-SSH profiles does nothing | Clear `connection_mode` (`ssh` / `direct`) with full Direct MySQL implementation |
| Backups & connection tests run synchronously on UI thread | Freezes window with no progress or cancel option | Async Go goroutines with `context.Context` cancellation and Wails real-time progress events |
| `BackupRunner.csproj` pinned to old `BackupLib 1.3.3` | CLI runner out of sync with `BackupLib 1.4.4` and broken | Monorepo single Go module: GUI and CLI share the exact same `internal/` engine |
| `Status` and `NextRun` columns present, no scheduler or retention | Manual execution only; disk fills up over time | Built-in `robfig/cron/v3` scheduler + configurable per-profile retention pruning |
| Delete action removes config file by `config.Name` instead of `config.Id` | Leaves orphaned encrypted `.netivo` files on disk | Single SQLite database keyed by immutable UUID `id` with `ON DELETE CASCADE` |

---

## 3. Finalized Tech Stack

Why **Go + Wails v2 + React**? On a local PC, backup speed is I/O-bound (MySQL, internet bandwidth, gzip, disk). Go saturates the connection identically to Rust while offering far more battle-tested pure-Go SSH/SFTP libraries, no OpenSSL/C build issues on Windows, fast compilation (~1–2s), and simple concurrency for streaming pipes, parallel backups, and scheduling.

| Layer | Technology | Purpose |
| --- | --- | --- |
| **Core / Engine** | Go (1.22+) | Backup pipelines, streaming I/O, CLI, scheduler, concurrency |
| **SSH / SFTP** | `golang.org/x/crypto/ssh`, `github.com/pkg/sftp` | Pure-Go raw non-PTY SSH exec & SFTP fallback (password & private key + passphrase) |
| **Compression & Verification** | `github.com/klauspost/compress/gzip` (or stdlib `compress/gzip`) | Fast gzip streaming & CRC32 integrity verification |
| **Scheduler** | `github.com/robfig/cron/v3` | Cron-based background backup scheduling with next-run calculation |
| **Database** | `modernc.org/sqlite` | Pure-Go embedded SQLite (zero CGO) for profiles, history, and settings |
| **Secret Vault** | `github.com/zalando/go-keyring` + stdlib `crypto/aes` / `crypto/cipher` | OS Keychain master key storage + AES-256-GCM field encryption |
| **Desktop Shell** | Wails v2 (+ `energye/systray`) | Native OS WebView, IPC bindings/events, native file/folder pickers. *Note:* Wails v2 has no built-in system tray, so tray support uses `energye/systray` (with external-loop integration on macOS/Linux) — or Wails v3 as an option — validated via an early Phase 3 spike |
| **Frontend** | React + TypeScript + Vite + Tailwind CSS | Fast, clean, responsive desktop UI |
| **Frontend Quality & Formatting** | `oxlint`, `oxfmt`, `knip`, `react-doctor` | Fast linting, formatting, dead-code/unused-export detection, and React health checks |
| **Companion CLI** | Shared Go module (`cmd/dbbackup-cli`) | Scriptable subcommands: `run`, `test`, `list`, `daemon` |

---

## 4. Architecture & Proposed Repository Layout

Both the Wails desktop GUI and the companion CLI share the exact same `internal/` packages so behavior never drifts.

```mermaid
flowchart LR
    subgraph UI["Frontend (React + TS + Tailwind)"]
        Dash["Dashboard & Progress"]
        Form["Profile Form"]
        Hist["Run History"]
    end

    subgraph Entry["Entrypoints"]
        Wails["Wails v2 App + System Tray (app.go)"]
        CLI["Companion CLI (cmd/dbbackup-cli)"]
    end

    subgraph Core["Shared Go Core (internal/)"]
        Sched["Scheduler (robfig/cron) & Worker Pool"]
        Engine["Backup Engine"]
        Crypto["Crypto Vault (AES-256-GCM + OS Keychain)"]
        Store["SQLite Store (modernc.org/sqlite)"]
        Ret["Retention & Disk-Space Guard"]
    end

    subgraph Remote["Remote Targets (Outbound Only)"]
        SSHStream["SSH Non-PTY: mysqldump | gzip"]
        SSHSftp["SSH Dump .sql.gz + SFTP"]
        Direct["Local mysqldump (Direct MySQL)"]
    end

    Disk["Local 4 TB Drive (.sql.gz)"]

    UI <--> Wails
    Wails --> Core
    CLI --> Core
    Sched --> Engine
    Sched --> Ret
    Engine --> Crypto
    Engine --> Store
    Store --> Crypto
    Engine --> SSHStream
    Engine --> SSHSftp
    Engine --> Direct
    SSHStream -->|"Raw bytes -> .part -> CRC32 -> rename"| Disk
    SSHSftp -->|"SFTP -> .part -> CRC32 -> rename"| Disk
    Direct -->|"gzip.Writer -> .part -> CRC32 -> rename"| Disk
```

### Proposed Directory Structure

```text
db-backup/
├── PLAN.md
├── go.mod
├── go.sum
├── main.go                       # Wails entrypoint & system tray setup
├── app.go                        # Wails-bound methods & event emitters
├── wails.json                    # Wails project configuration
├── cmd/
│   └── dbbackup-cli/
│       └── main.go               # CLI: run, test, list, daemon
├── internal/
│   ├── backup/
│   │   ├── engine.go             # Orchestrator, progress tracking, atomic .part -> .sql.gz
│   │   ├── ssh_stream.go         # Mode 1: non-PTY binary-safe SSH stream
│   │   ├── ssh_sftp.go           # Mode 2: remote compressed dump + SFTP fallback
│   │   ├── direct.go             # Mode 3: local mysqldump -> gzip
│   │   ├── tester.go             # Categorized SSH / mysqldump / MySQL connection test
│   │   ├── verify.go             # Gzip CRC32 stream integrity verifier
│   │   └── shell.go              # Strict POSIX single-quote escaping & command builders
│   ├── crypto/
│   │   └── vault.go              # OS Keychain master key + AES-256-GCM encrypt/decrypt
│   ├── storage/
│   │   ├── db.go                 # SQLite initialization & migrations
│   │   ├── profiles.go           # Profile CRUD (with transparent secret encryption)
│   │   ├── runs.go               # Backup run history queries
│   │   └── settings.go           # Global app settings (concurrency, min free GB, etc.)
│   ├── scheduler/
│   │   └── scheduler.go          # robfig/cron wrapper + bounded worker pool
│   ├── retention/
│   │   ├── prune.go              # Keep-last-N successful backup pruning
│   │   └── disk.go               # Cross-platform free disk space check
│   └── models/
│       └── types.go              # Shared DTOs for Go & Wails TS bindings
└── frontend/
    ├── package.json
    ├── tsconfig.json
    ├── vite.config.ts
    └── src/
        ├── App.tsx
        ├── main.tsx
        ├── components/
        │   ├── ProfileTable.tsx
        │   ├── ProfileForm.tsx
        │   ├── RunHistoryModal.tsx
        │   ├── ProgressBar.tsx
        │   └── SettingsView.tsx
        └── lib/
            └── format.ts         # Byte size, duration, timestamp helpers
```

---

## 5. Data Model & Security Design

### SQLite Schema

Database location follows OS conventions:
- Windows: `%LOCALAPPDATA%\NetivoBackup\netivo.db`
- macOS: `~/Library/Application Support/NetivoBackup/netivo.db`
- Linux: `~/.config/netivo-backup/netivo.db`

#### `profiles`
| Column | Type | Notes |
| --- | --- | --- |
| `id` | `TEXT PRIMARY KEY` | Immutable UUID v4 |
| `name` | `TEXT NOT NULL UNIQUE` | Display name |
| `enabled` | `INTEGER NOT NULL DEFAULT 1` | `1` = scheduled/active, `0` = paused |
| `db_engine` | `TEXT NOT NULL DEFAULT 'mysql'` | `mysql` (extensible to `postgres`) |
| `db_host` | `TEXT NOT NULL DEFAULT '127.0.0.1'` | Passed via `-h` |
| `db_port` | `INTEGER NOT NULL DEFAULT 3306` | Passed via `-P` |
| `db_name` | `TEXT NOT NULL` | Target database |
| `db_user` | `TEXT NOT NULL` | Database username |
| `db_password_enc` | `BLOB` | AES-256-GCM encrypted password |
| `transfer_mode` | `TEXT NOT NULL DEFAULT 'ssh_stream'` | Single column with `CHECK (transfer_mode IN ('ssh_stream','ssh_sftp','direct'))` so modes cannot drift |
| `ssh_host` | `TEXT` | SSH server hostname/IP |
| `ssh_port` | `INTEGER DEFAULT 22` | SSH port |
| `ssh_user` | `TEXT` | SSH username |
| `ssh_auth_type` | `TEXT` | `'password'` or `'key'` |
| `ssh_password_enc` | `BLOB` | AES-256-GCM encrypted SSH password |
| `ssh_key_path` | `TEXT` | Path to private key file |
| `ssh_key_passphrase_enc` | `BLOB` | AES-256-GCM encrypted key passphrase |
| `ssh_host_key_fingerprint` | `TEXT` | Pinned SHA-256 host key fingerprint for TOFU verification |
| `ssh_remote_tmp` | `TEXT` | Optional custom remote temp directory for `ssh_sftp` |
| `local_dest` | `TEXT NOT NULL` | Target folder on local disk (e.g., `D:\Backups\site-a`) |
| `gzip_level` | `INTEGER NOT NULL DEFAULT 3` | Gzip compression level `1–9` (default `3`; always gzip-compressed for speed + CRC32 integrity) |
| `dump_routines` | `INTEGER NOT NULL DEFAULT 0` | Include `--routines` (off by default for shared-host `SHOW_ROUTINE` / `mysql.proc` compatibility) |
| `dump_triggers` | `INTEGER NOT NULL DEFAULT 1` | Include `--triggers` |
| `dump_events` | `INTEGER NOT NULL DEFAULT 0` | Include `--events` |
| `cron_expr` | `TEXT` | Optional cron schedule (e.g., `0 3 * * *`) |
| `run_missed_on_startup` | `INTEGER NOT NULL DEFAULT 1` | Run overdue scheduled backup on app startup/wake |
| `retention_count` | `INTEGER NOT NULL DEFAULT 14` | Keep last `N` verified successful backups (`0` = keep all) |
| `timeout_seconds` | `INTEGER NOT NULL DEFAULT 1800` | Per-backup cancellation timeout |
| `created_at` | `TEXT NOT NULL` | RFC3339 timestamp |
| `updated_at` | `TEXT NOT NULL` | RFC3339 timestamp |

#### `backup_runs`
| Column | Type | Notes |
| --- | --- | --- |
| `id` | `TEXT PRIMARY KEY` | UUID v4 |
| `profile_id` | `TEXT NOT NULL REFERENCES profiles(id) ON DELETE CASCADE` | Owning profile |
| `status` | `TEXT NOT NULL` | `'running'`, `'success'`, `'failed'`, `'cancelled'` |
| `trigger` | `TEXT NOT NULL` | `'manual'`, `'schedule'`, `'cli'` |
| `transfer_mode` | `TEXT NOT NULL` | Mode used for this run |
| `file_path` | `TEXT` | Final `.sql.gz` path (when successful) |
| `bytes_written` | `INTEGER NOT NULL DEFAULT 0` | Final compressed file size |
| `crc_verified` | `INTEGER NOT NULL DEFAULT 0` | `1` if gzip CRC32 integrity check passed |
| `error_message` | `TEXT` | Structured/actionable failure reason |
| `started_at` | `TEXT NOT NULL` | RFC3339 start timestamp |
| `finished_at` | `TEXT` | RFC3339 end timestamp |
| `duration_ms` | `INTEGER` | Total runtime in milliseconds |
| `pruned_at` | `TEXT` | RFC3339 timestamp when intentionally deleted by retention (distinguishes pruned vs. missing files) |

#### `settings`
| Column | Type | Notes |
| --- | --- | --- |
| `key` | `TEXT PRIMARY KEY` | Setting identifier (e.g., `max_concurrent_jobs`, `min_free_disk_gb`, `start_minimized`) |
| `value` | `TEXT NOT NULL` | JSON-encoded value |

#### SQLite PRAGMAs & Concurrency
- Enable on **every** database connection:
  - `PRAGMA foreign_keys = ON` (required per connection so `ON DELETE CASCADE` fires)
  - `PRAGMA journal_mode = WAL` (safe concurrent reads/writes between GUI and CLI)
  - `PRAGMA busy_timeout = 5000` (avoid transient `SQLITE_BUSY` errors)
- **Cross-process profile locking**: Use a per-profile lockfile so a manual CLI run and a scheduled GUI run can never execute the same profile simultaneously.
- **Startup recovery**: On app/daemon startup, sweep any stale `status = 'running'` rows in `backup_runs` (left by a crash or power loss) and mark them `'failed'` with an interrupted message.

### Secret Management (Cross-Platform Vault)
1. On first launch, generate a cryptographically random **256-bit master key** (`crypto/rand`).
2. Store the master key in the OS Keychain via `go-keyring`:
   - **Windows**: Windows Credential Manager
   - **macOS**: macOS Keychain
   - **Linux**: Secret Service (GNOME Keyring / KWallet)
   - **Fallback** (for headless/keychain-less environments): optional user passphrase derived with Argon2id / scrypt.
3. Encrypt every secret field (`db_password_enc`, `ssh_password_enc`, `ssh_key_passphrase_enc`) with **AES-256-GCM** using a unique random 12-byte nonce per write. Store `nonce || ciphertext || tag` in SQLite.
4. Decrypted passwords exist in memory only while executing a backup or connection test, and are never logged or returned verbatim to the UI unless explicitly edited.
5. **Encrypted profile export/import**: Support exporting/importing profiles to a portable Argon2id + AES-256-GCM encrypted file (e.g., stored alongside backups on the 4 TB drive) so an OS drive failure never loses saved site credentials. An optional Windows-only importer can migrate legacy `.netivo` files.

### Safe Remote Command Execution
- **SSH Host Key Verification**: Verify remote host keys against `~/.ssh/known_hosts` (`ssh/knownhosts`) with **Trust On First Use (TOFU)** pinning in `profiles.ssh_host_key_fingerprint`. Alert the user immediately if a fingerprint changes; never use `InsecureIgnoreHostKey()`.
- **Never allocate a PTY** on SSH exec sessions (prevents terminal line-ending translation and control-character corruption).
- **Strict POSIX escaping**: Escape every dynamic argument (`db_host`, `db_user`, `db_name`, temp paths) using POSIX single-quote escaping (`'` → `'\''`).
- **No passwords in `argv` or `/proc/<pid>/cmdline`**: Inline `MYSQL_PWD='...' mysqldump ...` inside `/bin/sh -c` still leaks the password in the shell process's `cmdline` on multi-tenant hosts without `hidepid`. Instead, pass the password over `session.StdinPipe()` (`IFS= read -r MYSQL_PWD; export MYSQL_PWD; ...`, since `mysqldump` ignores stdin) **or** write a `umask 077` `mktemp` `--defaults-extra-file` cleaned up via `trap 'rm -f "$f"' EXIT`.
- **Avoid swallowing pipeline errors**: When running `mysqldump ... | gzip -<level> -c`, check exit status properly using `set -o pipefail` (or `bash -c`/`sh` status capture file when remote `/bin/sh` is `dash` without `pipefail`) so a failing `mysqldump` never silently produces an empty valid `.sql.gz`.

---

## 6. Backup Pipelines & Reliability

### File Naming, Verification & Atomic Writes
- Output path pattern: `<local_dest>/<sanitized-profile-name>/<sanitized-db-name>_<YYYY-MM-DD_HH-mm-ss>.sql.gz`
- All modes stream into `<filename>.part` first.
- Only after **(1) remote/local command exit code == 0** and **(2) local integrity verification passes** is the `.part` file atomically renamed to `.sql.gz`.
- **Two-part integrity check (`internal/backup/verify.go`)**: Because `gzip -c` can still close cleanly with a valid CRC32 if `mysqldump` dies mid-dump, `verify.go` validates:
  1. Full gzip CRC32 & ISIZE trailer check via `gzip.NewReader` streamed to `io.Discard`.
  2. `uncompressed_bytes > 0` **and** the last ~512 bytes of the decompressed stream contain MySQL/MariaDB's `-- Dump completed on ` trailer.
- On failure or cancellation, the `.part` file is deleted so corrupted partial files never pollute the 4 TB backup drive or trick retention pruning.

### MySQL / WordPress Compatibility & SSH Keepalives
- **Safe default flags**: Always include `--default-character-set=utf8mb4 --single-transaction --quick --lock-tables=false --no-tablespaces --hex-blob` (`--no-tablespaces` prevents `PROCESS privilege` errors on MySQL 8.0.21+ / 5.7.31+; `--hex-blob` protects binary/serialized WP data).
- **Per-profile optional flags**: `--routines`, `--triggers`, and `--events` are configurable per profile (`--routines` off by default to avoid `SHOW_ROUTINE` / `mysql.proc` permission failures on shared cPanel/Plesk hosts).
- **Client/server version probing**: Probe `mysqldump --version` (falling back to `mariadb-dump` when `mysqldump` is absent on newer Debian/Ubuntu hosts) to conditionally pass MySQL 8-only flags like `--column-statistics=0` and `--set-gtid-purged=OFF` (rejected by MariaDB dump clients).
- **Configurable compression level**: Use `gzip -<gzip_level> -c` (default `-3`; `-1` recommended on CPU-throttled shared hosting — often 3–5× faster with nearly identical ratio on SQL text).
- **Explicit SSH keepalives**: `golang.org/x/crypto/ssh` does not send keepalives automatically; run a ticker goroutine sending `keepalive@openssh.com` every ~30s plus dial/handshake timeouts so firewalls never silently hang long dumps.

### Mode 1 (Default) — Binary-Safe SSH Stream
Designed to be fast, lightweight on remote servers, and immune to Windows encoding/CRLF corruption:
1. Open **one** SSH connection (host key verified, dial/handshake timeout + 30s keepalive goroutine).
2. Execute (no PTY) a binary-safe command returning raw gzip bytes on `stdout`, sending the DB password over `session.StdinPipe()` (or `umask 077` `mktemp` `--defaults-extra-file`):
   ```sh
   mysqldump --default-character-set=utf8mb4 --single-transaction --quick --lock-tables=false --no-tablespaces --hex-blob -h <host> -P <port> -u <user> <db> | gzip -<level> -c
   ```
   *(plus optional `--routines`/`--triggers`/`--events` and version-probed MySQL 8 flags; `mysqldump` exit code verified via `PIPESTATUS` / temp exit-status capture, with `stderr` captured separately for diagnostics).*
3. Stream raw bytes directly from Go `session.StdoutPipe()` into a local `os.File` (`.part`), wrapped with a progress counter emitting live byte counts and speed.
4. Verify the `.part` file with `internal/backup/verify.go` (gzip CRC32/ISIZE + non-empty + `-- Dump completed on ` trailer).
5. Atomically rename `.part` → `.sql.gz`.

### Mode 2 (Fallback) — Remote Compressed Dump + SFTP
Designed for unstable connections or shared hosts that kill long-running SSH stdout pipes:
1. Connect over SSH (host key verified, keepalive enabled) and determine a writable remote temp directory (custom `ssh_remote_tmp`, or `$HOME/tmp` fallback, created if missing).
2. Execute compressed dump remotely (passing the DB password via stdin or `umask 077` `mktemp` defaults file):
   ```sh
   mysqldump --default-character-set=utf8mb4 --single-transaction --quick --lock-tables=false --no-tablespaces --hex-blob -h <host> -P <port> -u <user> <db> | gzip -<level> -c > <remote_tmp>/<filename>.sql.gz
   ```
3. Verify remote exit code (`0`) and non-zero file size.
4. Download `<remote_tmp>/<filename>.sql.gz` over SFTP (reusing the same SSH client connection) into local `<filename>.sql.gz.part`, reporting live progress.
5. Verify local `.part` file via `internal/backup/verify.go` (gzip CRC32/ISIZE + non-empty + `-- Dump completed on ` trailer).
6. Atomically rename `.part` → `.sql.gz`.
7. Always delete the remote temp file in a `defer` cleanup block (even if download fails or is cancelled).

### Mode 3 — Direct MySQL
For local databases or VPN/firewall-allowlisted remote MySQL servers:
1. Locate local `mysqldump` or `mariadb-dump` binary (from `PATH` or user-configured path in Settings) and probe its version for MySQL 8 vs MariaDB flags.
2. Run `exec.CommandContext` with `MYSQL_PWD` set in `cmd.Env` and arguments passed as a slice (zero shell involvement):
   `--default-character-set=utf8mb4 --single-transaction --quick --lock-tables=false --no-tablespaces --hex-blob -h <host> -P <port> -u <user> <db>` (plus configured/probed flags).
3. Stream `stdout` through Go's `gzip.Writer` (at `gzip_level`) straight into `<filename>.sql.gz.part`.
4. Check process exit code, close gzip writer, run `verify.go` (CRC32 + `-- Dump completed on ` trailer), and atomically rename to `.sql.gz`.

### Categorized Connection Testing
`internal/backup/tester.go` tests steps sequentially and returns structured results instead of raw `stderr` dumps:
1. **SSH connectivity & auth** (if SSH mode) — distinguishes host unreachable, port closed, auth rejected, bad key/passphrase.
2. **Remote tools check** (if SSH mode) — verifies `mysqldump` and `gzip` exist in remote `PATH` (or local `mysqldump` for Direct mode).
3. **MySQL connectivity & query check** — runs `SELECT 1;` against `<db>` with `-h <host> -P <port> -u <user>` and `MYSQL_PWD`; checks **exit status == 0** and trimmed output contains `1` (ignores benign password-on-CLI stderr warnings).
4. **Local destination check** — verifies `local_dest` exists (or can be created) and is writable.

### 4 TB Disk & Retention Strategy
- **Unmounted drive guard**: Before calling `os.MkdirAll(local_dest)`, verify that the target volume/mount root actually exists so a disconnected 4 TB drive never causes backups to silently fill the OS drive (especially under macOS/Linux `/Volumes` or `/mnt`).
- **Pre-flight disk check**: Before starting a run, check available space on the target drive against `min_free_disk_gb` (default: 20 GB warning / configurable hard stop).
- **Safe pruning by DB path**: After a backup finishes with `status = 'success'` and `crc_verified = 1`, query unpruned successful `backup_runs` for that profile ordered newest-first, delete files beyond `retention_count` using the stored `backup_runs.file_path` (not folder globbing, so renaming a profile never orphans old backups), and record `pruned_at`. Never prune if the latest backup failed.

---

## 7. Phased Implementation Roadmap

### Phase 1 — Foundation, Storage, Crypto & Core Engine (MVP + CLI)
- Initialize Go module and directory layout (`internal/`, `cmd/dbbackup-cli/`).
- Implement `internal/crypto/vault.go` (OS Keychain + AES-256-GCM).
- Implement `internal/storage/` (SQLite schema with `PRAGMA foreign_keys = ON`, `journal_mode = WAL`, `busy_timeout = 5000`, migrations, startup stale-`'running'` recovery sweep, profile/run/settings repositories).
- Implement `internal/backup/`:
  - `shell.go` (POSIX quoting, stdin/`defaults-extra-file` password passing, `mysqldump`/`mariadb-dump` version probing, pipeline exit-status handling)
  - `verify.go` (gzip CRC32/ISIZE + non-empty + `-- Dump completed on ` trailer verifier)
  - `ssh_stream.go`, `ssh_sftp.go`, `direct.go` (with `known_hosts` + TOFU host key verification and 30s SSH keepalive goroutine)
  - `tester.go` (categorized connection tester, checking `routines`/flag compatibility)
  - `engine.go` (orchestrator + atomic `.part` handling + progress callback)
- Implement `cmd/dbbackup-cli` (`list`, `test <profile>`, `run <profile|--all>`).

**Milestone**: Fully working, verified, scriptable CLI backup engine producing CRC32- and trailer-verified `.sql.gz` backups across all 3 modes.

### Phase 2 — Scheduler, Concurrency & Retention
- Implement `internal/scheduler/scheduler.go` using `robfig/cron/v3` with a bounded worker pool (`max_concurrent_jobs`, default `3`).
- Prevent overlapping runs of the same profile across both GUI and CLI via a **per-profile cross-process lockfile** (plus in-process guard).
- Add **missed-schedule catch-up** on startup/wake (`run_missed_on_startup`: compares last successful run against the previous scheduled fire time).
- Add `context.Context` cancellation and per-profile timeout enforcement.
- Implement `internal/retention/prune.go` (pruning by `backup_runs.file_path`, recording `pruned_at`) and `internal/retention/disk.go` (unmounted drive guard + free disk space check).
- Add `daemon` subcommand to CLI for optional headless/cron-only usage.

**Milestone**: Automated scheduled backups with safe parallel execution, history logging, disk-space/unmounted-drive guards, and retention cleanup.

### Phase 3 — React + Wails v2 Desktop UI & System Tray
- **Early spike**: Verify Wails v2 system tray integration with `energye/systray` (including external-loop behavior on macOS/Linux) before building the full UI.
- Scaffold Wails v2 project with React + TypeScript + Vite + Tailwind CSS in `frontend/`, and configure `oxlint`, `oxfmt`, `knip`, and `react-doctor` scripts in `frontend/package.json`.
- Wire `app.go` methods (CRUD, async `TestConnection`, `RunBackup`, `CancelBackup`, `GetHistory`, `PickFolder`, `PickFile`, `OpenFolder`, encrypted profile export/import, settings) and emit real-time Wails events (`backup:progress`, `backup:completed`, `schedule:updated`).
- Build UI views:
  - **Dashboard (`ProfileTable`)**: Status badge, DB/Host, transfer mode, last run, last size, next run, live progress bar, quick actions (Run Now / Cancel / Edit / History / Open Folder / Delete).
  - **Profile Form (`ProfileForm`)**: Clean layout with Transfer Mode selector (`ssh_stream` / `ssh_sftp` / `direct`), Password vs. Key selector, TOFU host key fingerprint display/reset, gzip level & dump-flag toggles (`routines`/`triggers`/`events`), native pickers, cron presets + missed-run toggle, retention input, and inline async **Test Connection** breakdown.
  - **Run History (`RunHistoryModal`)**: Filterable log with status, trigger, duration, size, CRC/trailer badge, pruned badge (`pruned_at`), and error details.
  - **Settings (`SettingsView`)**: Concurrency limit, minimum free disk warning, `mysqldump` path override, start-minimized toggle, opt-in **Start on OS Login** toggle (Windows Registry `Run` / macOS LaunchAgent / Linux `.desktop`), and encrypted profile export/import.
- Add **System Tray** integration: minimize-to-tray on window close so the scheduler runs quietly in the background, tooltip with next scheduled run, menu actions (Open Window, Run All Due, Quit).

**Milestone**: Complete native cross-platform desktop application replacing `Netivo DB Backups`.

### Phase 4 — Cross-Platform Packaging & Optional Extensions
- Add GitHub Actions build matrix for **Windows (`x64`)**, **macOS (`universal`/`arm64`)**, and **Linux (`x64`)**.
- Add app icons, versioning, and release artifacts.
- Optional future extensions (out of scope for MVP):
  - **Legacy v1 importer** (one-time Windows tool to import DPAPI-encrypted `.netivo` configs).
  - **PostgreSQL** support (`pg_dump` adapter alongside MySQL).
  - **Failure notifications** (Discord/Slack webhook or SMTP email).
  - **Offsite secondary sync** (S3 / Backblaze B2 / Wasabi) for 3-2-1 backups.
  - **Restore helper** (decompress & verify / pipe into target DB with confirmation guard).

---

## 8. Verification & Testing Plan

### Unit Tests (`go test ./...`)
- **`internal/backup/shell_test.go`**: Verify POSIX escaping handles single quotes, double quotes, spaces, `$`, backticks, semicolons, and newlines without breaking commands or allowing injection.
- **`internal/crypto/vault_test.go`**: Verify AES-256-GCM round-trip encryption, unique nonces per write, tamper detection, and wrong-key rejection.
- **`internal/backup/verify_test.go`**: Confirm valid `.sql.gz` ending with `-- Dump completed on ` passes, truncated gzip files fail, single-bit flipped files fail CRC32 check, empty non-gzip files fail, and valid gzip archives containing truncated SQL (missing `-- Dump completed on ` trailer) fail.
- **`internal/backup/ssh_hostkey_test.go`**: Verify TOFU pins a first-seen host key fingerprint and rejects connections when the presented fingerprint changes.
- **`internal/retention/prune_test.go`**: Verify keep-last-`N` deletes only oldest verified backups, respects `0` (unlimited), and never prunes after a failed run.
- **`internal/storage/`**: In-memory SQLite CRUD tests and `ON DELETE CASCADE` cleanup of `backup_runs`.

### Integration Tests (Local Docker)
- Spin up a local MySQL 8 container (seeded with WordPress-style `utf8mb4` tables including Polish diacritics and 4-byte emojis) and an OpenSSH sidecar container.
- Run all 3 backup modes (`ssh_stream`, `ssh_sftp`, `direct`) on Windows.
- Verify:
  1. Exit code `0`, `crc_verified = 1`, no `.part` or remote temp files left behind.
  2. Restoring the `.sql.gz` into a clean MySQL container produces byte-identical UTF-8/emoji rows.
  3. Killing the SSH connection mid-stream marks the run `failed`, deletes the `.part` file, and cleans up remote temp files on `ssh_sftp`.
  4. Special characters in DB password (`' " $ ! & ;`) work seamlessly without breaking shell commands.

### Build & Frontend Checks
- Go unit tests: `go test -race ./...`
- Frontend validation, formatting & build: `cd frontend && npx oxlint && npx oxfmt --check && npx knip && npx react-doctor && npx tsc --noEmit && npm run build`
- Desktop binary build: `wails build`
- CLI binary build: `go build -o dbbackup-cli ./cmd/dbbackup-cli`
