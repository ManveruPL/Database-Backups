# Retention & Automatic Cleanup

Database Backups supports flexible per-profile retention policies alongside a periodic background cleanup sweep and dry-run previews.

## Retention Modes

Each profile stores its retention configuration in SQLite (`profiles`):

| Mode | Constant | Behavior |
| --- | --- | --- |
| **By Age** | `days` | Prunes verified backups older than `retention_days` (`0` = unlimited). Default for new profiles: `30` days. |
| **By Count** | `count` | Keeps the newest `retention_count` verified backups (`0` = unlimited). Existing pre-v0.2 profiles migrate to this mode. |
| **Age & Count** | `both` | Removes any backup exceeding **either** `retention_days` or `retention_count`. |
| **Grandfather-Father-Son** | `gfs` | Keeps the newest backup per calendar day (`daily`), ISO week (`weekly`), and calendar month (`monthly`) bucket. |

### Safety Controls
- **`auto_cleanup`**: Per-profile toggle to pause/enable automatic deletion (existing `retention_count = 0` profiles migrate with `auto_cleanup = false`).
- **`retention_min_keep`**: Safety floor (default `1`). Automatic cleanup **never** deletes below the newest `N` verified backups, even if every backup exceeds `retention_days` or falls outside GFS buckets.

## When Cleanup Runs

1. **Post-backup hook** (`internal/backup/engine.go`): When `auto_cleanup` is enabled and a backup succeeds with `crc_verified = 1`, retention pruning runs immediately for that profile (`RequireLatestSuccess: true`). If the latest backup failed, pruning is skipped.
2. **Periodic background sweep** (`internal/scheduler/scheduler.go`): Runs across all profiles on `settings.cleanup_cron` (default `30 4 * * *`, controlled by `settings.auto_cleanup_sweep_enabled`), ensuring expired backups are still cleaned up even for profiles that haven't run recently. Overlap is prevented via an atomic guard.
3. **Manual cleanup & dry-run preview**: Available in both the Desktop UI (`Preview Cleanup` / `Clean Now` in Run History and Settings) and CLI (`dbbackup-cli prune`).

## Safety Invariants (`internal/retention/prune.go`)

- **Deletion strictly by database path**: Only files recorded in `backup_runs.file_path` for verified, unpruned runs are candidates — directory globbing is never used.
- **Unmounted drive guard**: If `CheckDestinationRoot(profile.LocalDest)` fails, the profile is skipped with a clear reason and files are **never** marked missing.
- **Path-containment guard**: Every candidate file must resolve inside `profile.LocalDest` (via `filepath.Abs` + `filepath.Rel`, rejecting `..` escapes) before `os.Remove` is called.
- **Cross-process lock**: Cleanup skips any profile whose lockfile is currently held by an active backup or restore.
- **Per-profile isolation**: An error or unmounted drive on one profile never aborts cleanup for remaining profiles.

## Audit Reasons (`backup_runs.pruned_reason`)

| Value | Meaning |
| --- | --- |
| `retention_age` | Exceeded `retention_days` |
| `retention_count` | Exceeded `retention_count` |
| `retention_gfs` | Not retained by any daily, weekly, or monthly GFS bucket |
| `manual` | Explicitly tagged manual cleanup |
| `missing_on_disk` | File was already absent when cleanup ran (not counted toward reclaimed bytes) |

## CLI Examples

```sh
# Preview what would be deleted across all profiles
dbbackup-cli prune --dry-run

# Prune a single profile
dbbackup-cli prune --profile "Production WP"
```
