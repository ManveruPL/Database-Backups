# Security Model

**Database Backups** is designed for outbound-only operation with zero exposed listening ports and strict credential isolation across backup, retention, verification, and restore pipelines.

## Credential Vault (`internal/crypto/vault.go`)

All saved secrets (`db_password_enc`, `ssh_password_enc`, `ssh_key_passphrase_enc`, and notification credentials) are encrypted at rest with **AES-256-GCM** using a fresh random 12-byte nonce per write.

Master key resolution order:
1. **Shared service key file (`vault.key`)** — used in system service mode (initialized by `dbbackup-cli vault init`) so the desktop UI, CLI, and background service share encrypted secrets cleanly.
2. **Passphrase fallback (Argon2id)** — when `DATABASE_BACKUPS_VAULT_PASSPHRASE` or `NETIVO_VAULT_PASSPHRASE` is set (useful on headless servers without an OS keychain).
3. **OS Keychain (`go-keyring`)** — Windows Credential Manager, macOS Keychain, or Linux Secret Service (GNOME Keyring / KWallet).

### Portable Encrypted Profile Bundles
Exported profile bundles (`ExportProfilesDialog` / `store.ExportProfiles`) are encrypted independently with **Argon2id + AES-256-GCM** using a user-supplied passphrase so profiles can be backed up alongside database dumps and restored on a fresh machine.

## Password Transport Isolation

Database passwords are **never** passed in process `argv` / command lines:

| Operation / Mode | Password Delivery |
| --- | --- |
| **Backup — `ssh_stream` / `ssh_sftp`** | Written to line 1 of `session.StdinPipe()`, consumed via `IFS= read -r MYSQL_PWD; export MYSQL_PWD` (safe because `mysqldump` ignores stdin) |
| **Restore / Test — `ssh_stream` / `ssh_sftp`** | Written to a remote `0600` temporary `--defaults-extra-file` (SFTP preferred with `O_CREATE\|O_WRONLY\|O_EXCL` + `chmod 0600`; SSH `umask 077` + `mktemp` fallback). Removed via both shell `trap 'rm -f ...' EXIT` and a Go `defer` cleanup call |
| **Backup & Restore — `direct`** | Injected via `MYSQL_PWD` in `cmd.Env` using `backup.EnvWithMySQLPassword` with slice args (zero shell involvement) |

Control characters (`NUL`, `CR`, `LF`) are rejected in passwords passed via stdin or MySQL option files to prevent injection.

## SSH Host Key Verification

- Implemented in `backup.BuildHostKeyCallback` ([internal/backup/ssh_client.go](../internal/backup/ssh_client.go)).
- Verifies remote host keys against `~/.ssh/known_hosts` and **Trust On First Use (TOFU)** SHA-256 fingerprints pinned in `profiles.ssh_host_key_fingerprint`.
- Rejects mismatches with `*backup.HostKeyMismatchError`; `ssh.InsecureIgnoreHostKey()` is never used.
- For ad-hoc **custom restore targets**, host-key pinning callbacks are intentionally disabled so transient targets never mutate saved profiles.
- Non-PTY sessions are used for all exec pipelines to avoid terminal line-ending translation or control-character corruption.

## Ephemeral Custom Restore Credentials

Credentials entered for an ad-hoc custom restore target (`RestoreTargetSecrets`) live strictly in memory for the duration of the check, test-restore, or restore. Only a sanitized `target_label` (e.g., `user@host:3306/db (via ssh_stream)`) is persisted in `restore_runs`.

## Shell & SQL Safety

- Dynamic shell arguments are escaped using POSIX single-quoting (`backup.ShellQuote`) and checked for NUL bytes (`backup.ValidateSafeString`).
- SQL identifiers in target prep and schema checks are backtick-quoted (`quoteSQLIdent`); string literals are escaped (`quoteSQLString`).
- Both backup and restore SSH pipelines use portable POSIX FD 3 exit-status capture (without requiring `bash`'s `pipefail`) so failures in **either** side of a pipe fail the operation immediately. In restore pipelines, `mysql` stdout is redirected to `>/dev/null` so query output cannot corrupt exit-code parsing.

## Filesystem & Destructive-Action Safeguards

- **Atomic backup promotion**: Backups stream to `<filename>.part` and are promoted to `.sql.gz` only after exit code `0`, gzip CRC32/ISIZE validation, non-empty payload check, and `-- Dump completed on ` trailer verification.
- **Unmounted drive guard**: `retention.CheckDestinationRoot` blocks writes and skips pruning when the target volume/mount root is missing.
- **Path-containment guard**: `retention.PruneProfile` verifies every deletion candidate resolves inside the profile's `local_dest` before calling `os.Remove`.
- **Restore confirmation & safety backup**: Full restores require typing the exact target database name (or `--yes` in CLI) and default to taking a safety backup first on non-empty saved profiles (aborting the restore if the safety backup fails).
