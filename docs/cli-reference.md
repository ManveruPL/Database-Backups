# CLI Reference (`dbbackup-cli`)

`dbbackup-cli` shares the exact same `internal/` engine, vault, and SQLite database as the desktop UI.

## Global Options

```text
dbbackup-cli [--db <path>] <command> [options]
```

- `--db <path>`: Override the SQLite database path (also controllable via `DATABASE_BACKUPS_DB`).

## Environment Variables

| Variable | Purpose |
| --- | --- |
| `DATABASE_BACKUPS_DB` | Default SQLite database path override |
| `DATABASE_BACKUPS_VAULT_PASSPHRASE` / `NETIVO_VAULT_PASSPHRASE` | Argon2id vault passphrase for headless environments without an OS keychain |
| `DBBACKUP_DB_PASS` | Custom restore target DB password fallback (keeps secrets out of shell history) |
| `DBBACKUP_SSH_PASS` | Custom restore target SSH password fallback |
| `DBBACKUP_SSH_KEY_PASS` | Custom restore target SSH key passphrase fallback |

## Commands

### Profiles & Backups
```sh
# List all profiles
dbbackup-cli list

# Add a profile
dbbackup-cli profile add \
  --name "Production WP" \
  --mode ssh_stream \
  --db-host 127.0.0.1 --db-port 3306 --db-name wp_prod --db-user wp_user --db-pass "secret" \
  --ssh-host example.com --ssh-port 22 --ssh-user backup --ssh-auth key --ssh-key ~/.ssh/id_ed25519 \
  --dest "D:\Backups" \
  --gzip-level 3 \
  --cron "0 3 * * *" \
  --auto-cleanup=true \
  --retention-mode days --retention-days 30 --retention-min-keep 1 \
  --size-warn-pct 20 \
  --timeout 1800

# Other retention mode examples for profile add:
#   --retention-mode count --retention-count 14
#   --retention-mode both --retention-days 30 --retention-count 14
#   --retention-mode gfs --retention-gfs 7,4,6     # daily,weekly,monthly
#   --retention 14                                  # legacy alias (sets mode=count)

# Delete a profile (by UUID or name)
dbbackup-cli profile delete "Production WP"

# Test SSH, tools, MySQL SELECT 1;, and destination writability
dbbackup-cli test "Production WP"

# Run one profile or all enabled profiles
dbbackup-cli run "Production WP"
dbbackup-cli run --all

# Show backup run history
dbbackup-cli history
dbbackup-cli history "Production WP" --limit 20
```

### Retention & Cleanup
```sh
# Dry-run preview across all profiles
dbbackup-cli prune --dry-run

# Execute cleanup for a single profile
dbbackup-cli prune --profile "Production WP"
```

### Verification & Restore
```sh
# Level 1 offline deep verification (accepts a file path OR backup_runs UUID)
dbbackup-cli verify /path/to/backup.sql.gz
dbbackup-cli verify <run-uuid>

# Level 1 + Level 2 sandbox test-restore on a saved profile temp DB
dbbackup-cli verify /path/to/backup.sql.gz --live-profile "Staging"

# Level 1 + Level 2 sandbox test-restore in an ephemeral local Docker container
dbbackup-cli verify /path/to/backup.sql.gz --docker-image mysql:8.0
dbbackup-cli verify /path/to/backup.sql.gz --docker-image mariadb:10.11 --keep-test-db

# Restore to a saved profile (with safety backup and cross-server compatibility filters)
dbbackup-cli restore <file-or-run-id> \
  --to-profile "Staging" \
  --strip-definer --strip-sandbox --strip-gtid \
  --drop-tables --safety-backup

# Restore to an ad-hoc custom server (non-interactive using env vars + --yes)
DBBACKUP_DB_PASS="dbsecret" DBBACKUP_SSH_PASS="sshsecret" \
dbbackup-cli restore /path/to/backup.sql.gz \
  --mode ssh_stream \
  --db-host 127.0.0.1 --db-port 3306 --db-name wp_new --db-user wp_new_user \
  --ssh-host new.example.com --ssh-port 22 --ssh-user deploy \
  --strip-definer --create-db --yes

# Show verify/test-restore/restore audit history
dbbackup-cli restore-history --limit 20
```

### Scheduler Daemon, Notifications, Vault & Meta
```sh
# Run headless cron scheduler daemon
dbbackup-cli daemon [--no-catchup] [--reload-interval 60s]

# Send test failure notification(s)
dbbackup-cli notify test --channel all   # all | smtp | google_chat | slack

# Initialize shared service vault key, .service-mode marker, and SQLite DB
dbbackup-cli vault init [--dir <path>] [--mode 0660]

# Version & help
dbbackup-cli version
dbbackup-cli help
```
