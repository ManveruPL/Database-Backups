# Backup Testing & Restore Plan (Including Cross-Server Restore)

A standalone, codebase-grounded implementation plan for **testing backups** (offline deep verification + live sandbox test-restore) and **restoring backups** to the original server, another saved profile, or an ad-hoc custom server in **Netivo DB Backup**.

---

## 1. Goal & Existing Foundation

### Reusable Primitives Already in the Repo
- **Integrity verification**: `VerifyGzipSQLFile` ([internal/backup/verify.go](internal/backup/verify.go)) validates gzip CRC32/ISIZE, non-empty payload, and the `-- Dump completed on ` trailer.
- **SSH & host-key verification**: `DialSSH`, `RunSSHCommand`, `BuildHostKeyCallback` (`known_hosts` + TOFU SHA-256 pinning), and 30s keepalives ([internal/backup/ssh_client.go](internal/backup/ssh_client.go)).
- **POSIX quoting & pipeline exit-code capture**: `ShellQuote`, `ValidateSafeString`, and the portable FD 3/4 exit-status pattern ([internal/backup/shell.go](internal/backup/shell.go)).
- **Local MySQL client helpers**: `FindLocalMySQLBinary` and `envWithMySQLPassword` ([internal/backup/direct.go](internal/backup/direct.go)).
- **Cross-process profile locking**: `TryAcquireProfileLock` ([internal/backup/lock.go](internal/backup/lock.go)).
- **Local Docker integration environment**: MySQL + OpenSSH test containers in [testenv/](testenv/).

### Capabilities Added by This Plan
1. **Test Backups (2 levels)**:
   - **Level 1 — Offline Deep Verification**: Fast streaming integrity + SQL structure inspection without writing uncompressed SQL to disk or touching any database server.
   - **Level 2 — Live Sandbox Test-Restore**: Imports the backup into a temporary database (`netivo_test_<short_id>`) on a chosen server **or** an ephemeral local Docker MySQL/MariaDB container, verifies tables, and tears it down automatically.
2. **Restore Backups**:
   - Source: Any unpruned successful `backup_runs` record **or** any arbitrary local `.sql.gz` / `.sql` file (e.g., from the 4 TB archive drive).
   - Target: **Original profile**, **another saved profile** (e.g., staging/new server), or an **ad-hoc custom server** (Direct MySQL, SSH Stream, or SSH + SFTP upload).
   - Cross-server compatibility filters (`DEFINER`, MariaDB sandbox header, `GTID_PURGED`) and strong anti-accident safeguards (safety snapshot, profile lock, typed DB-name confirmation).

---

## 2. Database Schema Migration & Audit Trail (`internal/storage/`)

Add migration `version: 4` in [internal/storage/db.go](internal/storage/db.go) *(after existing `version: 2` for `size_change_warn_percent` / `warning_message` and `RETENTION_PLAN.md`'s `version: 3`; use `version: 3` if implemented before `RETENTION_PLAN.md`)*:

```sql
CREATE TABLE IF NOT EXISTS restore_runs (
	id TEXT PRIMARY KEY,
	operation TEXT NOT NULL CHECK (operation IN ('verify_file','test_restore','restore')),
	source_run_id TEXT NOT NULL DEFAULT '',
	source_profile_id TEXT NOT NULL DEFAULT '',
	source_file_path TEXT NOT NULL,
	target_profile_id TEXT NOT NULL DEFAULT '',
	target_label TEXT NOT NULL DEFAULT '',
	target_transfer_mode TEXT NOT NULL DEFAULT '',
	status TEXT NOT NULL CHECK (status IN ('running','success','failed','cancelled')),
	trigger TEXT NOT NULL CHECK (trigger IN ('manual','cli')),
	safety_backup_run_id TEXT NOT NULL DEFAULT '',
	bytes_processed INTEGER NOT NULL DEFAULT 0,
	tables_count INTEGER NOT NULL DEFAULT 0,
	warnings_json TEXT NOT NULL DEFAULT '[]',
	error_message TEXT NOT NULL DEFAULT '',
	started_at TEXT NOT NULL,
	finished_at TEXT NOT NULL DEFAULT '',
	duration_ms INTEGER NOT NULL DEFAULT 0
);

CREATE INDEX IF NOT EXISTS idx_restore_runs_started
	ON restore_runs(started_at DESC);
```

### Audit & Security Rules
- **Startup recovery**: Extend `Store.RecoverStaleRuns` in [internal/storage/db.go](internal/storage/db.go) to also mark leftover `status = 'running'` rows in `restore_runs` as `'failed'` with an interrupted message.
- **No persisted ad-hoc credentials**: Credentials entered for an ad-hoc custom restore target live strictly in memory for the duration of the check/restore/test-restore and are **never** written to SQLite. Only `target_label` (e.g., `user@host:3306/db (via ssh_stream)`) is stored in `restore_runs`.

---

## 3. Backup Testing Design (2 Levels)

### Level 1 — Offline Deep Verification (`internal/restore/inspect.go`)
Single-pass streaming check on `.sql.gz` (detected via gzip magic bytes `0x1f 0x8b` or `.gz` extension) or plain `.sql` without extracting to disk:
- Verifies gzip CRC32 & ISIZE trailers via `gzip.NewReader` (reusing the same `tailWriter` logic from `verify.go`).
- Verifies non-empty payload and presence of MySQL/MariaDB's `-- Dump completed on ` trailer.
- Streams through a chunk-safe SQL scanner (no `bufio.Scanner` 64 KB limit — multi-MB WordPress `INSERT` lines are handled cleanly) to collect:
  - `compressedBytes`, `uncompressedBytes`
  - Dump header metadata (client/server version comment, source DB name if present)
  - Detected table list & count (`CREATE TABLE ...`)
  - Statement counts (`INSERT`, `VIEW`, `TRIGGER`, `ROUTINE` / `PROCEDURE` / `FUNCTION`)
  - **Compatibility warnings** flagged automatically:
    - `hasDefiner` (`DEFINER=` clauses present — may fail on shared hosting or different DB user)
    - `hasMariaDBSandbox` (`/*!999999\- enable the sandbox mode */` — rejected by MySQL 8/9 clients)
    - `hasGTIDPurged` (`SET @@GLOBAL.GTID_PURGED` / `SESSION.SQL_LOG_BIN` — may require `SUPER`/`BINLOG_ADMIN`)

### Level 2 — Live Sandbox Test-Restore (`internal/restore/sandbox.go`)
Proves the dump is actually importable by a real MySQL/MariaDB engine:
1. **Temp DB on target server** (e.g., staging/local saved profile or custom server):
   - Generates an isolated database name: `netivo_test_<8-char-hex>`.
   - Refuses to proceed if a database with that name already exists.
   - Creates it with `CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci`.
   - Runs the standard restore pipeline (`direct`, `ssh_stream`, or `ssh_sftp`) targeting only that temp database (with cross-server filters applied automatically).
   - Queries `SHOW TABLE STATUS` / `information_schema.TABLES` to verify table count matches Level 1 inspection and collect basic sanity stats.
   - Unconditionally executes `DROP DATABASE IF EXISTS netivo_test_<id>` in a `defer` cleanup block (unless `opts.KeepTestDB == true` for manual inspection).
2. **Optional ephemeral local Docker container**:
   - When Docker is installed and running locally, spin up a temporary container (e.g., `mysql:8.0` or `mariadb:10.11`, user-selectable) bound to `127.0.0.1` on an ephemeral port with a random root password.
   - Wait for readiness, stream the backup directly into it, verify table count and sample integrity, and unconditionally remove the container (`docker rm -f`) in a `defer` block.
   - Zero risk to any live or staging database server.

---

## 4. Restore Architecture & Pipelines (`internal/restore/`)

Create a dedicated `internal/restore/` package that imports exported helpers from `internal/backup/` (avoiding circular dependencies and keeping backup execution clean):

```text
internal/restore/
├── inspect.go         # Level 1 streaming gzip + SQL structure/warning inspector
├── filter.go          # Chunk/line-safe streaming compatibility filters
├── tester.go          # Categorized restore-target pre-flight checker
├── cnf.go             # Remote 0600 temp --defaults-extra-file creation & cleanup
├── direct.go          # Direct local mysql/mariadb stdin restore
├── ssh_stream.go      # SSH non-PTY streaming gunzip | mysql restore
├── ssh_sftp.go        # SFTP upload + remote gunzip | mysql restore
├── sandbox.go         # Level 2 temp-DB & ephemeral Docker test-restore
├── engine.go          # Orchestrator, safety snapshot, locking, audit logging
├── inspect_test.go
├── filter_test.go
└── engine_test.go
```

### Critical SSH Password Handling Difference vs. Backup
During **backup**, `mysqldump` ignores stdin, so `MYSQL_PWD` is safely sent on line 1 of `session.StdinPipe()` and consumed via `IFS= read -r MYSQL_PWD`.
During **restore**, `mysql` / `mariadb` reads the SQL payload itself from stdin — reading a password line first in `/bin/sh` risks buffering ahead into the binary/gzip stream.

**Solution (`internal/restore/cnf.go`)**:
- Never pass the DB password in `argv` or mix it into `session.StdinPipe()`.
- Create a temporary `0600` MySQL defaults file on the remote host via SFTP (or `umask 077` `mktemp` written over a dedicated setup session before the restore session):
  ```ini
  [client]
  password="<escaped>"
  ```
  *(properly escaping backslashes and quotes per MySQL option-file rules; reject NUL/CR/LF).*
- Pass `--defaults-extra-file=<remote_cnf>` to `mysql`/`mariadb`.
- Guarantee removal via **both** a remote `trap 'rm -f "$cnf"' EXIT` inside the shell command **and** a Go `defer` cleanup call using a fresh short-timeout context.

### Three Restore Transfer Modes

1. **SSH Stream (`ssh_stream`, default for remote targets)**:
   - Open one SSH connection via `backup.DialSSH` (`known_hosts` + TOFU host key verification + 30s keepalive).
   - Probe remote `mysql` / `mariadb` and `gunzip` (or `gzip -d`).
   - Create remote `0600` defaults file (`--defaults-extra-file`).
   - Stream the source `.sql.gz` (or re-gzipped output from `filter.go` when any filter is enabled, or gzip-wrapped plain `.sql`) directly into `session.StdinPipe()` running:
     ```sh
     trap 'rm -f "$cnf"' EXIT
     gunzip -c | "$CLI" --defaults-extra-file="$cnf" --default-character-set=utf8mb4 -h <host> -P <port> -u <user> <db>
     ```
     using the same portable POSIX FD exit-status capture pattern from `internal/backup/shell.go` so failures in **either** `gunzip` or `mysql` fail the restore immediately.

2. **SSH + SFTP Upload (`ssh_sftp`, fallback for unstable links or huge dumps)**:
   - Open SSH connection, probe remote tools, resolve writable remote temp dir (`ssh_remote_tmp` or `$HOME/tmp`), and create the `0600` defaults file.
   - Upload the `.sql.gz` file (or locally filtered temp `.sql.gz`) over SFTP with live upload progress.
   - Verify uploaded remote file size matches local byte count.
   - Run `gunzip -c <remote_file> | "$CLI" --defaults-extra-file="$cnf" --default-character-set=utf8mb4 ...` with POSIX exit-status capture.
   - Unconditionally remove **both** `<remote_file>` and `<remote_cnf>` in `trap` and Go `defer`.

3. **Direct MySQL (`direct`)**:
   - Locate local `mysql`/`mariadb` via `backup.FindLocalMySQLBinary()`.
   - Run `exec.CommandContext` with `MYSQL_PWD` in `cmd.Env` (`backup.envWithMySQLPassword`) and slice args (zero shell involvement):
     `--default-character-set=utf8mb4 -h <host> -P <port> -u <user> <db>`.
   - Stream `gzip.NewReader` (or plain `.sql` reader) → optional `filter.go` reader → progress counter → `cmd.StdinPipe()`.
   - Abort promptly on `ctx.Done()` and capture bounded `stderr` for clear error messages.

### Cross-Server Compatibility Filters (`internal/restore/filter.go`)
Implemented as a streaming `io.Reader` over arbitrarily long lines (never `bufio.Scanner`, which fails at 64 KB on typical multi-MB WordPress `INSERT` lines):
- **Strip `DEFINER` clauses** *(auto-checked when restoring to a different server/user or when `hasDefiner` is detected)*: removes `` DEFINER=`user`@`host` `` / `DEFINER=user@host` and rewrites `SQL SECURITY DEFINER` → `SQL SECURITY INVOKER`.
- **Strip MariaDB sandbox mode line** *(auto-checked when `hasMariaDBSandbox` is detected and target is MySQL)*: strips leading `/*!999999\- enable the sandbox mode */`.
- **Strip `GTID_PURGED` / `SQL_LOG_BIN`**: strips `SET @@GLOBAL.GTID_PURGED=...;` and `SET @@SESSION.SQL_LOG_BIN=...;` statements when targeting non-SUPER shared hosting or MariaDB.

### Pre-Restore Safeguards & Target Preparation
1. **Categorized target pre-flight check (`internal/restore/tester.go`)**:
   - Step 1: SSH connectivity & host-key verification (if SSH mode).
   - Step 2: Remote/local `mysql`/`mariadb` + `gunzip` availability and server version detection (`MySQL` vs `MariaDB`).
   - Step 3: MySQL authentication & connectivity (`SELECT 1;`).
   - Step 4: Target database status — checks whether target DB exists and counts existing tables (`information_schema.TABLES`).
   - Step 5: Optional compatibility warnings (e.g., MariaDB dump → MySQL target, non-empty target DB).
2. **Target preparation options**:
   - `CreateDBIfMissing`: executes `CREATE DATABASE IF NOT EXISTS <db> CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;`.
   - `DropExistingTables`: disables foreign key checks, drops existing tables/views in the target DB (never dropping the DB itself, which often fails on shared hosting), then re-enables foreign key checks.
3. **Safety snapshot before overwrite**:
   - Default **ON** when restoring onto an existing non-empty **saved profile**.
   - Runs `backup.Engine.RunBackup(ctx, targetProfileID, ...)` first, aborts the restore if the safety backup fails, and stores `safety_backup_run_id` in `restore_runs`.
4. **Concurrency locking**:
   - Acquires `backup.TryAcquireProfileLock` when restoring onto a saved profile so scheduled backups cannot collide with an active restore.
5. **Explicit confirmation**:
   - UI requires typing the exact **target database name** before enabling **Start Restore**.
   - CLI requires `--yes` (or prompts interactively on TTY).

---

## 5. Models, CLI, Wails IPC & React UI

### Models (`internal/models/types.go`)
- `RestoreOperation` constants: `verify_file`, `test_restore`, `restore`.
- `RestoreTargetMode` constants: `original`, `profile`, `custom`.
- `RestoreTarget` (target mode, optional `TargetProfileID`, custom DB/SSH fields matching `Profile` without persisting secrets) + in-memory `RestoreTargetSecrets`.
- `RestoreOptions` (`TransferMode`, `StripDefiner`, `StripMariaDBSandbox`, `StripGTID`, `CreateDBIfMissing`, `DropExistingTables`, `TakeSafetyBackup`, `KeepTestDB`, `DockerImage`, `ConfirmDBName`).
- `RestoreRequest` (`SourceRunID`, `SourceFilePath`, `Target`, `TargetSecrets`, `Options`).
- `BackupInspectResult` (`FilePath`, `IsGzip`, `CompressedBytes`, `UncompressedBytes`, `TrailerFound`, `SourceHeader`, `TableCount`, `Tables`, `InsertCount`, `ViewCount`, `TriggerCount`, `RoutineCount`, `HasDefiner`, `HasMariaDBSandbox`, `HasGTIDPurged`, `Warnings`, `Valid`, `Error`).
- `RestoreTargetCheckResult` (`Success`, `TargetExists`, `ExistingTables`, `ServerVersion`, `IsMariaDB`, `HostKeyFP`, `Steps`).
- `RestoreProgressEvent` (`RestoreID`, `Operation`, `Stage`, `BytesProcessed`, `TotalBytes`, `BytesPerSecond`, `Message`).
- `RestoreRun` (mirrors `restore_runs` table).

### CLI (`cmd/dbbackup-cli/main.go`)
```text
dbbackup-cli verify <file-or-run-id> [--live-profile <id-or-name>] [--docker-image <img:tag>] [--keep-test-db]
dbbackup-cli restore <file-or-run-id> (--to-profile <id-or-name> | --db-host <h> --db-name <d> --db-user <u> [--db-pass <p>] [--db-port 3306] [--ssh-host <h> --ssh-user <u> --ssh-port 22 --ssh-pass <p> | --ssh-key <path>]) [--mode ssh_stream|ssh_sftp|direct] [--strip-definer] [--strip-sandbox] [--strip-gtid] [--create-db] [--drop-tables] [--safety-backup] [--yes]
dbbackup-cli restore-history [--limit N]
```
*(Consider supporting reading custom DB/SSH passwords from env vars or interactive hidden prompt in addition to flags so secrets stay out of shell history.)*

### Wails IPC (`app.go` & `frontend/src/lib/wails.ts`)
- `InspectBackup(runID string, filePath string) (*models.BackupInspectResult, error)`
- `TestRestoreTarget(req models.RestoreRequest) (*models.RestoreTargetCheckResult, error)`
- `StartTestRestore(req models.RestoreRequest) (string, error)` (returns `restoreID`, runs async)
- `StartRestore(req models.RestoreRequest) (string, error)` (returns `restoreID`, runs async)
- `CancelRestore(restoreID string) bool`
- `GetRestoreHistory(limit int) ([]models.RestoreRun, error)`
- Events: `restore:progress` (`RestoreProgressEvent`) and `restore:completed` (`RestoreRun`).

### React UI (`frontend/src/components/`)
1. **`RunHistoryModal.tsx`**:
   - Add **Verify** and **Restore** action buttons on unpruned successful backup runs (`status === 'success' && !prunedAt`).
   - Add optional toggle/tab inside History to view `restore_runs` alongside `backup_runs`.
2. **`App.tsx`**:
   - Add a **"Verify / Restore File"** button in the header (using `api.pickFile`) to verify or restore any `.sql.gz` / `.sql` file on disk (even after reinstalling the app or moving drives).
3. **`BackupVerifyModal.tsx`**:
   - **Level 1**: Runs `InspectBackup` on open and displays status badge, compressed/uncompressed sizes, dump header, table count (expandable table list), statement counts, and detected compatibility warnings.
   - **Level 2**: Selector for **Saved Profile temp DB** or **Local Docker container** (image selector), **Keep test DB for inspection** toggle, **Run Test Restore** button, live progress bar, and verified table-count result.
4. **`RestoreWizardModal.tsx`** (3-step wizard):
   - **Step 1 — Source & Verify**: Shows selected backup run/file, auto-runs Level 1 inspection, and blocks proceeding if corrupt unless overridden.
   - **Step 2 — Target Server**: Radio selector for **Original Profile**, **Another Saved Profile**, or **Custom Server** (DB + optional SSH password/key fields + Transfer Mode `ssh_stream` / `ssh_sftp` / `direct`) with an inline **Test Target Connection** button showing existing DB/table count and server version.
   - **Step 3 — Compatibility, Safeguards & Execute**: Auto-toggled filter checkboxes (`Strip DEFINER`, `Strip MariaDB sandbox`, `Strip GTID_PURGED`), `Create DB if missing`, `Drop existing tables`, **Take safety backup before overwrite** (default ON for non-empty saved profiles), **typed target DB name confirmation**, live `RestoreProgressEvent` progress bar, and **Cancel** button.

---

## 6. Implementation Order & Verification Checklist

### Recommended Order
1. **Models & Storage**: `internal/models/types.go`, `restore_runs` migration & `RecoverStaleRuns` update in `internal/storage/db.go`, plus `internal/storage/restores.go`.
2. **Offline Inspector & Streaming Filter**: `internal/restore/inspect.go`, `internal/restore/filter.go`, and unit tests.
3. **Target Helpers & Restore Executors**: `internal/restore/cnf.go`, `internal/restore/tester.go`, `internal/restore/direct.go`, `internal/restore/ssh_stream.go`, `internal/restore/ssh_sftp.go`, `internal/restore/sandbox.go`, `internal/restore/engine.go`.
4. **CLI & Docker Integration Tests**: `cmd/dbbackup-cli/main.go` commands + cross-server restore tests extending [testenv/](testenv/).
5. **Wails IPC & React UI**: `app.go`, regenerated `frontend/src/wailsjs/`, `frontend/src/lib/wails.ts`, `BackupVerifyModal.tsx`, `RestoreWizardModal.tsx`, `RunHistoryModal.tsx`, `App.tsx`.

### Verification Checklist
- **Unit Tests (`go test -race ./...`)**:
  - `internal/restore/inspect_test.go`: Valid `.sql.gz` and plain `.sql`, truncated gzip, missing `-- Dump completed on ` trailer, table/view/trigger/routine extraction, and detection of `DEFINER=`, MariaDB sandbox header, and `GTID_PURGED`.
  - `internal/restore/filter_test.go`: Streaming removal of `DEFINER` (views/triggers/routines + `SQL SECURITY INVOKER` rewrite), MariaDB sandbox line, `GTID_PURGED`/`SQL_LOG_BIN`, plus a **>1 MB single-line `INSERT`** proving no buffer overflow or data truncation.
  - `internal/restore/cnf_test.go`: Escaping of special characters (`"`, `\`, `#`, `;`, spaces) in MySQL option files and rejection of NUL/CR/LF.
  - `internal/restore/engine_test.go`: Safety-backup abort guard (if safety backup fails, restore never runs), profile lock collision rejection, and `restore_runs` audit/recovery persistence.
- **Docker Integration Tests (`testenv/`)**:
  - Seed MySQL with WordPress-style `utf8mb4` tables (Polish diacritics + 4-byte emojis) plus a `DEFINER` view and trigger.
  - Backup → Level 1 inspect → Level 2 temp-DB test-restore (confirm temp DB is dropped after check).
  - Restore across all 3 modes (`ssh_stream`, `ssh_sftp`, `direct`) to a **different database and non-privileged user** with `--strip-definer`, asserting byte-identical `utf8mb4`/emoji rows.
  - Cancel mid-restore and confirm remote temp `.sql.gz` and `.cnf` files are cleaned up.
  - Restore with a password containing special characters (`' " $ ! & ;`).
- **Build & Frontend Checks**:
  - `go test -race ./...`
  - `go build -o dbbackup-cli ./cmd/dbbackup-cli`
  - `cd frontend && npx oxlint && npx oxfmt --check && npx knip && npx react-doctor && npx tsc --noEmit && npm run build`
  - `wails build`
