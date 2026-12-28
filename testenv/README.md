# Netivo DB Backup — Docker Testing Environment

Local, isolated Docker Compose stack for end-to-end testing of **Netivo DB Backup v2** across all backup modes (`ssh_stream`, `ssh_sftp`, `direct`), restore verification (`utf8mb4` + Polish diacritics + 4-byte emojis + binary blobs + triggers), TOFU host key pinning, retention pruning, and SMTP failure notifications.

## Start / Stop

```powershell
# Start all services and wait until healthy
docker compose -f testenv/docker-compose.yml up -d --build --wait

# Tear down and remove containers/network
docker compose -f testenv/docker-compose.yml down -v
```

## Service Credentials (for testing the Desktop GUI or CLI)

| Service | Host (from Windows) | Host (from `ssh-host`) | Port | Credentials |
| --- | --- | --- | --- | --- |
| **SSH Server (`netivo-test-ssh`)** | `127.0.0.1` | — | `2222` | User: `backup`, Pass: `ssh-test-pass` (also accepts keys in `/home/backup/.ssh/authorized_keys`) |
| **MySQL 8 Source (`netivo-test-mysql-source`)** | `127.0.0.1` | `mysql-source` | `33060` (host) / `3306` (internal) | DB: `wp_test`, User: `wp_user`, Pass: `s3cr3t!'"$&;` |
| **MySQL 8 Restore (`netivo-test-mysql-restore`)** | `127.0.0.1` | `mysql-restore` | `33061` (host) / `3306` (internal) | DB: `wp_restore`, User: `root`, Pass: `rootpass` |
| **Mailpit SMTP (`netivo-test-mailpit`)** | `127.0.0.1` | `mailpit` | `1025` (SMTP) / `8025` (Web UI) | Security: `None (Plain)`, no auth. Inbox UI: <http://localhost:8025> |
| **Direct Mode `mysqldump` Wrapper** | `testenv\bin\docker-mysqldump.cmd` | — | — | Set in GUI **Settings → Local mysqldump Override**; use DB host `127.0.0.1`, port `3306` |

## Running Automated Tests

```powershell
# End-to-end CLI usage tests (ssh_stream password auth, ssh_sftp key auth, restore diff, retention)
pwsh -File testenv\run-usage-tests.ps1

# Go integration tests (direct mode, ssh_stream/sftp, TOFU mismatch, cancel cleanup, Mailpit SMTP)
go test -tags=integration -count=1 -v ./internal/backup -run TestDocker
```
