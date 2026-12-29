# Backup Verification & Restore

Version `0.3` adds two-level backup verification and cross-server database restore across both the Desktop UI and `dbbackup-cli`.

## Two-Level Backup Verification

### Level 1 — Offline Deep Verification (`internal/restore/inspect.go`)
A fast single-pass streaming check that never writes uncompressed SQL to disk and never touches a database server:
- Detects gzip format via magic bytes `0x1f 0x8b` (also accepts plain `.sql` files).
- Validates gzip CRC32 & ISIZE trailers via `klauspost/compress/gzip`.
- Streams lines via `bufio.Reader.ReadSlice('\n')` (no 64 KB `bufio.Scanner` limit, so multi-MB WordPress `INSERT` lines are handled cleanly).
- Checks non-empty payload and presence of MySQL/MariaDB's `-- Dump completed on ` trailer.
- Extracts dump header, source DB name, table list/count (excluding mysqldump's `/*!50001 CREATE TABLE` view placeholders), and counts for `INSERT`, `VIEW`, `TRIGGER`, and `PROCEDURE`/`FUNCTION` statements.
- Automatically flags compatibility warnings:
  - `hasDefiner` (`DEFINER=` clauses present)
  - `hasMariaDBSandbox` (`/*!999999\- enable the sandbox mode */`)
  - `hasGTIDPurged` (`SET @@GLOBAL.GTID_PURGED` / `SET @@SESSION.SQL_LOG_BIN`)

### Level 2 — Live Sandbox Test-Restore (`internal/restore/sandbox.go`)
Proves a backup is actually importable by a real MySQL/MariaDB engine:
1. **Saved Profile / Server Temp DB**:
   - Generates an isolated database named `netivo_test_<8-hex>` (refuses to proceed if it already exists).
   - Creates it with `utf8mb4` / `utf8mb4_unicode_ci`.
   - Imports the dump with cross-server filters auto-enabled (`StripDefiner`, `StripGTID`, and `StripMariaDBSandbox` when the target is not MariaDB).
   - Queries `information_schema.TABLES` to verify table counts match Level 1 inspection.
   - Drops the temporary database unconditionally in a `defer` block (unless **Keep test DB** / `--keep-test-db` is set).
2. **Ephemeral Local Docker Container**:
   - Launches a temporary container (e.g., `mysql:8.0`, `mysql:8.4`, `mariadb:10.11`, `mariadb:11.4`, or custom image) bound to `127.0.0.1:0:3306` with a random root password.
   - Waits for readiness (up to 90s), streams filtered SQL into the container via `docker exec`, verifies table count, and removes the container (`docker rm -f`) in a `defer` block.

## Cross-Server Restore

### Sources & Targets
- **Source**: Any unpruned successful `backup_runs` record or any local `.sql.gz` / `.sql` file on disk (even after reinstalling the app or moving archive drives).
- **Target**:
  - **Original Profile** (from the source backup run)
  - **Another Saved Profile** (e.g., staging or replacement server)
  - **Custom Server** (ad-hoc DB + optional SSH credentials kept strictly in memory and never saved to SQLite)

### Transfer Modes
- **`ssh_stream`** (default for remote targets): Streams `.sql.gz` (or re-gzipped filtered SQL) directly into `gunzip -c | mysql --defaults-extra-file=...` over a single non-PTY SSH session with POSIX FD 3 exit-status capture.
- **`ssh_sftp`**: Uploads the `.sql.gz` (or locally filtered temp archive) over SFTP, verifies exact remote byte count, runs `gunzip -c <file> | mysql`, and removes both the remote archive and `.cnf` file on exit/cancel.
- **`direct`**: Pipes decompressed (and optionally filtered) SQL directly into the local `mysql`/`mariadb` client with `MYSQL_PWD` in `cmd.Env`.

### Streaming Compatibility Filters (`internal/restore/filter.go`)
- **Strip `DEFINER`** (`--strip-definer`): Removes standalone `/*!50017 DEFINER=...*/` comments (used by mysqldump triggers), strips inline `DEFINER=...` clauses, and rewrites `SQL SECURITY DEFINER` → `SQL SECURITY INVOKER`.
- **Strip MariaDB sandbox** (`--strip-sandbox`): Removes leading `/*!999999\- enable the sandbox mode */` lines rejected by MySQL 8/9 clients.
- **Strip GTID / binlog** (`--strip-gtid`): Removes single- and multi-line `SET @@GLOBAL.GTID_PURGED=...;`, `SET @@SESSION.SQL_LOG_BIN=...;`, and `SET @MYSQLDUMP_TEMP_LOG_BIN = @@SESSION.SQL_LOG_BIN;`.

All filters stream chunk-by-chunk so arbitrarily large single-line `INSERT` statements pass through verbatim without buffering or truncation.

### Safeguards & Audit Trail
1. **Pre-flight target check** (`TestRestoreTarget`): Checks SSH, client tools, MySQL auth/version (`MySQL` vs `MariaDB`), target DB existence and existing table count, and compatibility hints.
2. **Target preparation**: Optional `CreateDBIfMissing` and `DropExistingTables` (drops existing views/tables with `FOREIGN_KEY_CHECKS=0` without dropping the database itself).
3. **Safety backup before overwrite**: Default ON for non-empty saved profiles; runs `backup.Engine.RunBackup` **before** acquiring the restore profile lock and aborts the restore if the safety backup fails.
4. **Confirmation**: UI requires typing the exact target database name; CLI requires `--yes` or interactive exact DB-name confirmation.
5. **Invalid-file override**: Restoring a file that failed Level 1 checks is blocked unless explicitly overridden (`force: true` in UI Step 1).
6. **Audit trail**: Every `verify_file`, `test_restore`, and `restore` operation is logged to `restore_runs` in SQLite (viewable in the UI under **History → Verify / Restore** and via `dbbackup-cli restore-history`).
