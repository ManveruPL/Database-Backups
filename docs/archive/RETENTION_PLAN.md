# Automatic Backup Cleanup & Per-Profile Retention Plan

A standalone, codebase-grounded implementation plan for adding automatic old-backup cleanup and flexible per-profile retention rules (time-based age, count, combined, and GFS tiers) to **Netivo DB Backup**.

---

## 1. Goal & Current State

### Already Implemented
- Count-only retention via `profiles.retention_count` (default `14`, `0` = keep all).
- Post-backup pruning in `Engine.RunBackup()` ([internal/backup/engine.go](internal/backup/engine.go)) calling `retention.PruneProfile(ctx, store, profileID, retentionCount)` ([internal/retention/prune.go](internal/retention/prune.go)) only when `p.RetentionCount > 0` and the newest run finished with `status = 'success'` and `crc_verified = 1`.
- Deletion strictly by stored `backup_runs.file_path` (recording `backup_runs.pruned_at`).
- Drive/mount-root guard via `retention.CheckDestinationRoot()` ([internal/retention/disk.go](internal/retention/disk.go)).

### What This Plan Adds
1. Per-profile **automatic cleanup** toggle (`auto_cleanup`).
2. Per-profile **retention rules** controlling **how long backups are stored**:
   - **By Age (`days`)** — delete backups older than `retention_days` (default for new profiles: `30` days).
   - **By Count (`count`)** — keep the last `retention_count` verified backups (preserves behavior for existing profiles).
   - **Combined (`both`)** — prune any backup exceeding **either** `retention_days` or `retention_count`.
   - **Tiered (`gfs` — Grandfather-Father-Son)** — keep newest backup per calendar day, ISO week, and month.
3. **Minimum safety floor (`retention_min_keep`)** — automatic cleanup never deletes below `N` verified backups (default `1`), even if every backup is older than `retention_days`.
4. **Periodic background cleanup sweep** (`auto_cleanup_sweep_enabled` + `cleanup_cron`) in `scheduler.Scheduler`, so expired backups are removed even for profiles that haven't run recently.
5. **Dry-run preview & manual cleanup** in both the React desktop UI and `dbbackup-cli`.
6. **Prune audit reason** (`backup_runs.pruned_reason`) distinguishing age, count, GFS, manual, and missing-on-disk outcomes.

---

## 2. Database Schema Migration (SQLite Migration v3)

Append migration `version: 3` to `migrations` in [internal/storage/db.go](internal/storage/db.go) *(after the existing `version: 2` migration for `size_change_warn_percent` and `warning_message`)*:

```sql
ALTER TABLE profiles ADD COLUMN auto_cleanup INTEGER NOT NULL DEFAULT 1;
ALTER TABLE profiles ADD COLUMN retention_mode TEXT NOT NULL DEFAULT 'count'
	CHECK (retention_mode IN ('days','count','both','gfs'));
ALTER TABLE profiles ADD COLUMN retention_days INTEGER NOT NULL DEFAULT 30;
ALTER TABLE profiles ADD COLUMN retention_min_keep INTEGER NOT NULL DEFAULT 1;
ALTER TABLE profiles ADD COLUMN retention_gfs_json TEXT NOT NULL DEFAULT '';

-- Preserve existing "0 = Keep All" profiles without surprise deletions after upgrade.
UPDATE profiles SET auto_cleanup = 0 WHERE retention_count = 0;

ALTER TABLE backup_runs ADD COLUMN pruned_reason TEXT NOT NULL DEFAULT '';
```

### Upgrade vs. New-Profile Defaults
- **Existing profiles** migrate with `retention_mode = 'count'` so their current `retention_count` behavior is unchanged (`retention_count = 0` sets `auto_cleanup = 0`).
- **New profiles** created via `models.NewDefaultProfile()` default to:
  - `AutoCleanup: true`
  - `RetentionMode: models.RetentionModeDays` (`"days"`)
  - `RetentionDays: 30`
  - `RetentionCount: 0`
  - `RetentionMinKeep: 1`

### Global Settings Keys (`settings` table — [internal/storage/settings.go](internal/storage/settings.go))
| Key | Default | Purpose |
| --- | --- | --- |
| `auto_cleanup_sweep_enabled` | `true` | Enable/disable the scheduled global cleanup sweep across all profiles |
| `cleanup_cron` | `"30 4 * * *"` | Cron schedule (5-field) for the periodic cleanup sweep |

---

## 3. Models, Storage & Export Compatibility

### `internal/models/types.go`
- Add constants:
  ```go
  const (
      RetentionModeDays  = "days"
      RetentionModeCount = "count"
      RetentionModeBoth  = "both"
      RetentionModeGFS   = "gfs"
  )

  const (
      PrunedReasonAge     = "retention_age"
      PrunedReasonCount   = "retention_count"
      PrunedReasonGFS     = "retention_gfs"
      PrunedReasonManual  = "manual"
      PrunedReasonMissing = "missing_on_disk"
  )
  ```
- Add struct:
  ```go
  type RetentionGFS struct {
      Daily   int `json:"daily"`
      Weekly  int `json:"weekly"`
      Monthly int `json:"monthly"`
  }
  ```
- Extend `Profile` with:
  - `AutoCleanup bool` (`json:"autoCleanup"`)
  - `RetentionMode string` (`json:"retentionMode"`)
  - `RetentionDays int` (`json:"retentionDays"`)
  - `RetentionMinKeep int` (`json:"retentionMinKeep"`)
  - `RetentionGFS *RetentionGFS` (`json:"retentionGfs,omitempty"`)
- Extend `BackupRun` with:
  - `PrunedReason string` (`json:"prunedReason"`)
- Extend `AppSettings` with:
  - `AutoCleanupSweepEnabled bool` (`json:"autoCleanupSweepEnabled"`)
  - `CleanupCron string` (`json:"cleanupCron"`)
- Add DTOs for preview/execution results:
  - `PruneCandidate` (`RunID`, `ProfileID`, `ProfileName`, `FilePath`, `BytesWritten`, `StartedAt`, `Reason`, `MissingOnDisk`)
  - `PruneProfileSummary` (`ProfileID`, `ProfileName`, `Skipped`, `SkipReason`, `Candidates`, `DeletedCount`, `MissingCount`, `ReclaimedBytes`, `Errors`)
  - `PruneSummary` (`DryRun`, `Profiles`, `TotalDeleted`, `TotalMissing`, `TotalReclaimedBytes`, `CompletedAt`)

### `internal/storage/profiles.go`
- Update `ValidateProfile`:
  - `RetentionMode` must be one of `days`, `count`, `both`, `gfs`.
  - `RetentionDays >= 0`, `RetentionCount >= 0`, `RetentionMinKeep >= 0`.
  - When `RetentionMode == "gfs"`, `RetentionGFS` must be non-nil with non-negative `Daily`, `Weekly`, `Monthly`.
- Update `applyProfileDefaults`: default empty `RetentionMode` to `models.RetentionModeCount` (for backward compatibility when decoding older payloads), keep `NewDefaultProfile()` on `days` / `30d`.
- Update `CreateProfile`, `UpdateProfile`, `profileSelectColumns`, and `scanProfile` to marshal/unmarshal `retention_gfs_json` and persist all new columns.

### `internal/storage/runs.go`
- Update `runSelectColumns`, `scanRun`, `CreateRun`, and `UpdateRun` for `pruned_reason`.
- Update `MarkRunPruned(ctx context.Context, runID, prunedAt, reason string) error` to persist both `pruned_at` and `pruned_reason`.

### `internal/storage/settings.go`
- Load/save `auto_cleanup_sweep_enabled` and `cleanup_cron` in `GetAppSettings` / `SaveAppSettings`.
- Validate `cleanup_cron` (when non-empty) with `scheduler.ValidateCronExpr` before saving (in `app.go` / CLI to avoid package import cycles if `storage` stays lower-level).

### `internal/storage/export.go`
- When importing an older v1 `PortableBundle` where `RetentionMode == ""`:
  - If `RetentionCount > 0`, set `AutoCleanup = true`, `RetentionMode = "count"`, `RetentionMinKeep = 1`.
  - Else set `AutoCleanup = false`, `RetentionMode = "count"`, `RetentionMinKeep = 1`.

---

## 4. Retention Policy Evaluator & Cleanup Executor (`internal/retention/`)

Split pure evaluation logic from filesystem/database side effects for deterministic unit testing.

### `internal/retention/policy.go` (pure, clock-injected)
```go
type PruneDecision struct {
    Run    models.BackupRun
    Reason string
}

func EvaluateRetention(profile models.Profile, runs []models.BackupRun, now time.Time) []PruneDecision
```
Inputs: `runs` are verified, unpruned successful backups ordered newest-first (`started_at DESC`).

Rules:
1. If `!profile.AutoCleanup`, return `nil`.
2. Compute candidate removals:
   - **`days`**: if `RetentionDays > 0`, mark runs where `now.Sub(parsedStartedAt) > time.Duration(RetentionDays)*24*time.Hour` with `retention_age`.
   - **`count`**: if `RetentionCount > 0`, mark runs at index `>= RetentionCount` with `retention_count`.
   - **`both`**: evaluate both rules; mark any run exceeding either threshold (preferring `retention_age` when both apply, or whichever triggered).
   - **`gfs`**: iterate newest-first keeping the first (newest) run in each bucket until limits are reached:
     - `Daily` distinct local calendar days (`YYYY-MM-DD`).
     - `Weekly` distinct ISO weeks (`YYYY-Www`).
     - `Monthly` distinct calendar months (`YYYY-MM`).
     - Mark runs not retained by any bucket with `retention_gfs`.
3. **Safety floor (`RetentionMinKeep`)**: unconditionally protect indices `0 .. RetentionMinKeep-1` (the newest `RetentionMinKeep` verified runs), even if they exceed `retention_days` or GFS windows.

### `internal/retention/prune.go` (executor)
```go
type PruneOptions struct {
    DryRun               bool
    RequireLatestSuccess bool // true for post-backup hook, false for periodic sweep / manual
    Now                  time.Time
    LockDir              string
    ManualReason         bool // optional override to tag pruned_reason = 'manual'
}

func PruneProfile(ctx context.Context, store *storage.Store, profile models.Profile, opts PruneOptions) (models.PruneProfileSummary, error)
func PruneAllProfiles(ctx context.Context, store *storage.Store, opts PruneOptions) (*models.PruneSummary, error)
```

Safety invariants:
1. **Unmounted drive guard**: Call `CheckDestinationRoot(profile.LocalDest)` before inspecting or deleting files. If unmounted/unavailable, skip the profile (`Skipped: true`, `SkipReason: err.Error()`) and never mark files `missing_on_disk`.
2. **Path-containment guard**: Resolve `absDest` and `absFile` with `filepath.Clean` + `filepath.Abs` and verify `absFile` is inside `absDest` (using `filepath.Rel`, rejecting `..` escapes) before calling `os.Remove`.
3. **Cross-process profile lock**: If `opts.LockDir != ""`, attempt to acquire the profile lock (non-blocking) or skip the profile with `SkipReason: "backup currently running"` so cleanup never races with an active run. *(Note: move or share lock acquisition so `retention` doesn't create an import cycle with `backup` — e.g. pass a `TryLock func(profileID string) (release func(), ok bool)` callback in `PruneOptions`.)*
4. **Post-backup failure guard**: When `opts.RequireLatestSuccess == true`, check `store.ListRunsByProfile(ctx, profile.ID, 1)` and return immediately without pruning if the latest run did not succeed with `crc_verified = 1`.
5. **Dry-run support**: When `opts.DryRun == true`, populate `Candidates` and `ReclaimedBytes` without deleting files or updating SQLite.
6. **Missing-file handling**: When `!opts.DryRun` and `os.Remove` returns `os.ErrNotExist`, mark the run with `pruned_reason = 'missing_on_disk'` (do not count its size in `ReclaimedBytes`). On successful removal, mark `pruned_at` + decision `Reason` and add `BytesWritten` to `ReclaimedBytes`.
7. **Per-profile isolation in `PruneAllProfiles`**: One profile's error (e.g., unmounted drive, permission error) never aborts cleanup for remaining profiles.

---

## 5. Engine, Scheduler & CLI Integration

### `internal/backup/engine.go`
- Replace `if p.RetentionCount > 0` after successful promotion with `if p.AutoCleanup`:
  - Call `retention.PruneProfile(pruneCtx, e.store, *p, retention.PruneOptions{RequireLatestSuccess: true, Now: time.Now()})` (skip lock since `Engine.RunBackup` already holds the profile lock).
  - Emit a `pruning` progress event reporting deleted file count and reclaimed bytes when `DeletedCount > 0`.

### `internal/scheduler/scheduler.go`
- Add `cleanupEntryID cron.EntryID`, `cleanupRunning atomic.Bool`, and `OnCleanupCompleted func(summary *models.PruneSummary, err error)` to `Callbacks`.
- In `Reload()`: register the periodic cleanup cron entry when `settings.AutoCleanupSweepEnabled && strings.TrimSpace(settings.CleanupCron) != ""`.
- Guard against overlapping sweeps with `cleanupRunning.CompareAndSwap(false, true)`.
- Run `retention.PruneAllProfiles(ctx, s.store, retention.PruneOptions{DryRun: false, RequireLatestSuccess: false, LockDir: s.store.LockDir()})` with a lock callback matching `backup.TryAcquireProfileLock`.
- Pass a cleanup lock helper or runner interface into `scheduler.New(...)` to keep package dependencies acyclic.

### `cmd/dbbackup-cli/main.go`
- Add `prune` subcommand:
  ```text
  dbbackup-cli prune [--profile <id-or-name>] [--dry-run]
  ```
  Prints a table of candidate/deleted files, reason (`retention_age`, `retention_count`, `retention_gfs`, `missing_on_disk`), per-profile skip reasons, and total reclaimed bytes. Returns exit code `1` if any profile hits a deletion error.
- Extend `profile add` flags:
  - `--auto-cleanup` (default `true`)
  - `--retention-mode` (`days`, `count`, `both`, `gfs`; default `days`)
  - `--retention-days` (default `30`)
  - `--retention-count` (default `0`)
  - `--retention-min-keep` (default `1`)
  - `--retention-gfs` (optional `daily,weekly,monthly`, e.g. `7,4,6`)
  - Keep `--retention` as a backward-compatible alias that sets `retention-mode=count` and `retention-count=<N>` when explicitly provided.

---

## 6. Wails IPC & React Desktop UI

### `app.go`
- Add bound methods:
  - `PreviewPrune(profileID string) (*models.PruneSummary, error)` — dry-run for one profile (or all profiles when `profileID == ""`).
  - `RunPrune(profileID string) (*models.PruneSummary, error)` — executes cleanup with `RequireLatestSuccess: false` and emits `retention:cleaned`.
- Wire `OnCleanupCompleted` in `scheduler.Callbacks` to emit Wails event `retention:cleaned` with `*models.PruneSummary`.
- Regenerate bindings under `frontend/src/wailsjs/`.

### `frontend/src/lib/wails.ts`
- Export `api.previewPrune(profileId)`, `api.runPrune(profileId)`, and `api.onCleanupCompleted(cb)`.

### Components
1. **`ProfileFormDestSection.tsx`** (or extract **`ProfileFormRetentionSection.tsx`** to keep components concise):
   - **Auto-cleanup toggle** (`profile.autoCleanup`).
   - **Retention Mode** selector: `By Age (days)`, `By Count`, `Age & Count`, `Tiered (GFS)`.
   - Quick presets for **By Age**: `7d`, `14d`, `30d`, `90d`, `1 year`, plus custom days input.
   - Numeric input for **Retention Count** (shown for `count` and `both`).
   - Numeric inputs for **Daily / Weekly / Monthly** buckets (shown for `gfs`).
   - **Minimum backups to keep** safety floor input (`retentionMinKeep`).
2. **`ProfileTable.tsx`**:
   - Add a compact retention summary badge/label (e.g., `30d`, `Last 14`, `30d / 14`, `GFS 7/4/6`, or `Keep all` when `autoCleanup` is off).
3. **`RunHistoryModal.tsx`**:
   - Display `r.prunedReason` alongside/in tooltip of the `Pruned` badge (e.g., `Pruned (age)`, `Pruned (count)`, `Pruned (GFS)`, `Missing on disk`).
   - Add **Preview Cleanup** button → inline confirmation banner showing candidate file count and total space to reclaim → **Clean Now** button calling `api.runPrune(profile?.id ?? '')` and refreshing history.
4. **`SettingsView.tsx`**:
   - Add an **Automatic Cleanup Sweep** section (enable toggle, `cleanupCron` presets/input with 5-field cron) and a global **Preview / Clean All Old Backups** button showing reclaimed bytes and skipped unmounted drives.

---

## 7. Implementation Order & Verification Checklist

### Recommended Order
1. **Migration & Models**: `internal/storage/db.go`, `internal/models/types.go`, `internal/storage/profiles.go`, `internal/storage/runs.go`, `internal/storage/settings.go`, `internal/storage/export.go`.
2. **Policy & Cleanup Engine + Unit Tests**: `internal/retention/policy.go`, `internal/retention/prune.go`, `internal/retention/prune_test.go`.
3. **Engine, Scheduler & CLI**: `internal/backup/engine.go`, `internal/scheduler/scheduler.go`, `cmd/dbbackup-cli/main.go`.
4. **Wails IPC & React UI**: `app.go`, regenerated `frontend/src/wailsjs/`, `frontend/src/lib/wails.ts`, `ProfileFormDestSection.tsx` / `ProfileFormRetentionSection.tsx`, `ProfileTable.tsx`, `RunHistoryModal.tsx`, `SettingsView.tsx`.
5. **Validation**: Full Go test suite, CLI smoke tests, and frontend validation/build.

### Verification Checklist
- **`internal/retention/prune_test.go`** (clock-injected):
  - `days`: deletes only backups older than `retention_days` with `pruned_reason = 'retention_age'`.
  - `count`: deletes only oldest beyond `retention_count` with `pruned_reason = 'retention_count'`.
  - `both`: enforces whichever threshold triggers first.
  - `gfs`: preserves expected daily, weekly, and monthly buckets (`pruned_reason = 'retention_gfs'`).
  - `retention_min_keep`: protects newest `N` verified backups even when all backups exceed `retention_days`.
  - `auto_cleanup = false`: no deletions.
  - `0` thresholds mean unlimited for that dimension.
  - `DryRun: true`: returns exact candidates & bytes without removing files or updating `pruned_at`.
  - Already-missing file recorded as `missing_on_disk` without failing the sweep.
  - Path outside `profile.LocalDest` rejected by containment guard.
  - Unmounted drive skipped cleanly without marking files missing.
  - `RequireLatestSuccess: true` skips pruning after a failed run.
- **`internal/storage/storage_test.go` & `export_test.go`**:
  - Verify migration v2 → v3 preserves `retention_count = 0` as `auto_cleanup = false`.
  - Verify CRUD round-trip for all new columns including `retention_gfs_json` and `pruned_reason`.
  - Verify importing a legacy v1 `PortableBundle` sets safe retention defaults.
- **`internal/scheduler/scheduler_test.go`**:
  - Verify cleanup sweep entry registers when enabled, skips when disabled, and avoids overlapping runs.
- **Commands**:
  - `go test -race ./...`
  - `go build -o dbbackup-cli ./cmd/dbbackup-cli` (plus `prune --dry-run` smoke test against a temp DB)
  - `cd frontend && npx oxlint && npx oxfmt --check && npx knip && npx react-doctor && npx tsc --noEmit && npm run build`
  - `wails build`
