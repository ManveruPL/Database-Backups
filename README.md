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
  - Passwords encrypted at rest with **AES-256-GCM** using a master key stored in the OS Keychain (Windows Credential Manager, macOS Keychain, Linux Secret Service) or Argon2id passphrase fallback (`NETIVO_VAULT_PASSPHRASE`).
  - Passwords are never passed in `argv` / process command lines (delivered via SSH `stdin` or `MYSQL_PWD` env var).
  - SSH host key verification via `~/.ssh/known_hosts` + **TOFU** fingerprint pinning (never `InsecureIgnoreHostKey`).
- **Autonomous scheduling & storage safety**:
  - Built-in `robfig/cron/v3` scheduler with bounded worker pool, sleep/wake jump detection, and startup missed-run catch-up.
  - Cross-process per-profile lockfiles preventing overlapping GUI and CLI backups.
  - Unmounted-drive guard, free-space threshold warnings / optional hard-stop, and keep-last-`N` retention pruning strictly by stored `backup_runs.file_path`.
- **Desktop UI + system tray + companion CLI**: both entrypoints share the exact same `internal/` Go engine and SQLite database.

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

To build and publish release archives (`windows/amd64`, `darwin/universal`, `linux/amd64`) with `SHA256SUMS.txt`:

```sh
git tag -a 0.1 -m "Database Backups 0.1"
git push origin 0.1
```

## License

GNU General Public License v3.0 (GPL-3.0) — see [LICENSE](LICENSE).
