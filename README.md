# Database Backups

Cross-platform desktop application and CLI for fast, verified MySQL/MariaDB backups (ideal for WordPress sites), built with **Go + Wails v2 + React**.

## Highlights

- **Zero-corruption binary-safe pipelines**:
  - **SSH Stream (default)**: single non-PTY session running `mysqldump | gzip -<level> -c` with zero remote temp files.
  - **SSH Dump + SFTP (fallback)**: remote compressed `.sql.gz` downloaded over SFTP on the same SSH connection, with guaranteed temp file cleanup.
  - **Direct MySQL**: local `mysqldump`/`mariadb-dump` piped straight into Go's gzip writer.
- **Two-part integrity verification**: every `.part` file must pass gzip CRC32/ISIZE validation, be non-empty, **and** end with MySQL/MariaDB's `-- Dump completed on ` trailer before being atomically renamed to `.sql.gz`.
- **Backup size anomaly warnings**: configurable per-profile `%` threshold (default `20%`, `0` = disabled) comparing against recent verified backups (median baseline).
- **Failure & warning notifications**: SMTP email (`starttls`/`tls`/`none`), Google Workspace Chat (`cardsV2`), and Slack (Block Kit) webhooks with encrypted credentials.
- **Security by default**:
  - Passwords encrypted at rest with **AES-256-GCM** using a master key stored in the OS Keychain (Windows Credential Manager, macOS Keychain, Linux Secret Service), a shared service key file (`vault.key`) when installed as a system service, or Argon2id passphrase fallback (`DATABASE_BACKUPS_VAULT_PASSPHRASE` / `NETIVO_VAULT_PASSPHRASE`).
  - Passwords are never passed in `argv` / process command lines (delivered via SSH `stdin` or `MYSQL_PWD` env var).
  - SSH host key verification via `~/.ssh/known_hosts` + **TOFU** fingerprint pinning (never `InsecureIgnoreHostKey`).
- **Autonomous scheduling, retention & storage safety**:
  - Built-in `robfig/cron/v3` scheduler with bounded worker pool, sleep/wake jump detection, and startup missed-run catch-up.
  - Per-profile retention policies (`days`, `count`, `both`, and tiered `gfs` daily/weekly/monthly) with a `retention_min_keep` safety floor, periodic background cleanup sweep, dry-run preview, and `pruned_reason` audit tracking.
  - Cross-process per-profile lockfiles preventing overlapping GUI, CLI, and daemon runs.
  - Unmounted-drive guard, path-containment check, and free-space threshold warnings / optional hard-stop.
- **Backup verification & cross-server restore**:
  - **Level 1 offline deep verification**: streaming gzip CRC32/ISIZE, completion trailer, SQL structure counts, and `DEFINER`/MariaDB sandbox/`GTID_PURGED` detection without buffering multi-MB `INSERT` lines.
  - **Level 2 live sandbox test-restore**: temporary `netivo_test_<id>` DB on a saved profile or an ephemeral local Docker MySQL/MariaDB container with automatic teardown.
  - **Restore wizard & CLI**: restore any backup run or local `.sql.gz`/`.sql` file to the original profile, another saved profile, or an ad-hoc custom server (in-memory credentials only) with streaming compatibility filters, safety snapshot before overwrite, and typed DB-name confirmation.
- **Desktop UI + system tray + companion CLI**: both entrypoints share the exact same `internal/` Go engine and SQLite database.

## Installation

Pre-built installers are published on the [GitHub Releases](https://github.com/ManveruPL/Database-Backups/releases) page. Every installer gives you:

1. **Desktop UI** with optional Desktop shortcut and launch-after-install option
2. **`dbbackup-cli`** added to your system `PATH`
3. **Background scheduler service** started automatically on boot so backups run even when the UI is closed

### Windows (x64)
Download `database-backups-<version>-windows-amd64-setup.exe` and run the NSIS wizard (requires Administrator).
- **CLI in PATH**: adds install folder (default `C:\Program Files\Database Backups`) to Machine `PATH`.
- **Service**: bundles [NSSM](https://nssm.cc) and registers `DatabaseBackups` (`SERVICE_AUTO_START`).
- **Shared data & logs**: `%ProgramData%\DatabaseBackups\backups.db` and `%ProgramData%\DatabaseBackups\logs\`.

### macOS (Universal — Apple Silicon & Intel)
Download `database-backups-<version>-macos-universal.pkg` and run the macOS Installer wizard.
- **CLI in PATH**: installs `/usr/local/bin/dbbackup-cli` and registers `/etc/paths.d/database-backups`.
- **Service**: installs `com.manverupl.databasebackups.daemon` via `launchd`.
- **Shared data & logs**: `/Library/Application Support/DatabaseBackups/backups.db` and `/Library/Logs/DatabaseBackups/`.
- **Uninstall**: `sudo /usr/local/share/database-backups/uninstall.sh` (add `--purge` to delete data).

### Linux (amd64)
- **Debian / Ubuntu**: `sudo apt install ./database-backups-<version>_amd64.deb`
- **Fedora / RHEL / openSUSE**: `sudo dnf install ./database-backups-<version>-1.x86_64.rpm`
- **Any Linux distro (interactive installer)**:
  ```sh
  tar -xzf database-backups-<version>-linux-amd64.tar.gz
  sudo ./install.sh
  ```
- **CLI in PATH**: `/usr/bin/dbbackup-cli` (`.deb`/`.rpm`) or `/usr/local/bin/dbbackup-cli` (tarball).
- **Service**: `systemd` unit `database-backups.service` (`sudo systemctl status database-backups.service`).
- **Shared data**: `/var/lib/database-backups/backups.db` (shared via the `database-backups` group; log out/in once after install if added to the group).

## CLI Usage

```sh
# Add a backup profile
dbbackup-cli profile add \
  --name "Production WP" \
  --mode ssh_stream \
  --db-host 127.0.0.1 --db-name wp_prod --db-user wp_user --db-pass "secret" \
  --ssh-host example.com --ssh-user backup --ssh-auth key --ssh-key ~/.ssh/id_ed25519 \
  --dest "D:\Backups" \
  --cron "0 3 * * *" \
  --retention 14 \
  --size-warn-pct 20

# Inspect profiles, test connections, run backups, view history
dbbackup-cli list
dbbackup-cli test "Production WP"
dbbackup-cli run "Production WP"
dbbackup-cli run --all
dbbackup-cli history "Production WP" --limit 20

# Preview or execute retention cleanup
dbbackup-cli prune --dry-run
dbbackup-cli prune --profile "Production WP"

# Verify a backup offline (Level 1) or in an ephemeral Docker sandbox (Level 2)
dbbackup-cli verify /path/to/backup.sql.gz
dbbackup-cli verify /path/to/backup.sql.gz --docker-image mysql:8.0

# Restore a backup to another profile (with compatibility filters & safety backup)
dbbackup-cli restore /path/to/backup.sql.gz \
  --to-profile "Staging" --strip-definer --drop-tables --safety-backup
dbbackup-cli restore-history --limit 20

# Test notification channels
dbbackup-cli notify test --channel all

# Headless scheduler daemon (optional, instead of the desktop tray app)
dbbackup-cli daemon

# Print version metadata
dbbackup-cli version
```

Use `--db <path>` to target a custom SQLite database file, and set `NETIVO_VAULT_PASSPHRASE` in headless environments without an OS keychain.

## Building from Source

### Prerequisites
- Go 1.22+ (tested with Go 1.27.5)
- Node.js 20+ and npm
- [Wails v2 CLI](https://wails.io): `go install github.com/wailsapp/wails/v2/cmd/wails@latest`
- **Linux only**: `sudo apt-get install -y libgtk-3-dev libwebkit2gtk-4.1-dev libayatana-appindicator3-dev pkg-config`

### Checks & Builds

```sh
# Go verification
go mod verify
go vet ./...
go test -count=1 ./...

# Frontend quality checks & build
cd frontend
npx oxlint
npx oxfmt --check src
npx knip
npx react-doctor --yes
npx tsc --noEmit
npm run build
cd ..

# Build companion CLI
go build -o dbbackup-cli ./cmd/dbbackup-cli

# Build native desktop app (outputs to build/bin/database-backups)
wails build
```

## Releases

GitHub Actions workflows live in [.github/workflows/ci.yml](.github/workflows/ci.yml) and [.github/workflows/release.yml](.github/workflows/release.yml).

To build and publish installers and portable archives for Windows (`.exe`/`.zip`), macOS (`.pkg`/`.zip`), and Linux (`.deb`/`.rpm`/`.tar.gz`) with `SHA256SUMS.txt`:

```sh
git tag -a 0.1 -m "Database Backups 0.1"
git push origin 0.1
```

## Documentation

- [docs/README.md](docs/README.md) — Documentation hub
- [Architecture](docs/architecture.md) — Monorepo layout, SQLite schema (v1–v4), locking, and Wails IPC
- [Security](docs/security.md) — Vault encryption, password isolation, TOFU SSH pinning, and safeguards
- [Retention & Cleanup](docs/retention.md) — `days`, `count`, `both`, and `gfs` policies and background sweep
- [Verification & Restore](docs/restore-and-verification.md) — Two-level verification, sandbox restore, and cross-server filters
- [CLI Reference](docs/cli-reference.md) — Full `dbbackup-cli` command and environment variable reference
- [Development Guide](docs/development.md) — Local builds, Docker integration tests, and release checklist
- [Archived Plans](docs/archive/README.md) — Historical implementation plans for v0.1–v0.3

## License

GNU General Public License v3.0 — see [LICENSE](LICENSE).
