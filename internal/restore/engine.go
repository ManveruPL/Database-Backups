package restore

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/ManveruPL/Database-Backups/internal/backup"
	"github.com/ManveruPL/Database-Backups/internal/models"
	"github.com/ManveruPL/Database-Backups/internal/storage"
	"github.com/google/uuid"
)

// Engine orchestrates Level 1 verification, Level 2 sandbox test-restores, target checks,
// and full restores with safety snapshots, cross-process locking, and SQLite audit logging.
type Engine struct {
	store          *storage.Store
	backupEngine   *backup.Engine
	knownHostsPath string
	lockDir        string
	mysqlBin       string

	mu     sync.Mutex
	active map[string]context.CancelFunc
}

// NewEngine creates a restore Engine backed by store and backupEngine.
func NewEngine(store *storage.Store, backupEngine *backup.Engine) *Engine {
	return &Engine{
		store:          store,
		backupEngine:   backupEngine,
		knownHostsPath: backup.DefaultKnownHostsPath(),
		lockDir:        store.LockDir(),
		active:         make(map[string]context.CancelFunc),
	}
}

// SetKnownHostsPath overrides the OpenSSH known_hosts path (useful for tests).
func (e *Engine) SetKnownHostsPath(path string) {
	e.knownHostsPath = path
}

// SetLockDir overrides the cross-process profile lock directory (useful for tests).
func (e *Engine) SetLockDir(dir string) {
	e.lockDir = dir
}

// SetMySQLBinary overrides the local mysql/mariadb CLI path (useful for tests).
func (e *Engine) SetMySQLBinary(bin string) {
	e.mysqlBin = bin
}

// Cancel requests cancellation of an active restore or test-restore operation by ID.
func (e *Engine) Cancel(restoreID string) bool {
	e.mu.Lock()
	cancel, ok := e.active[restoreID]
	e.mu.Unlock()
	if !ok {
		return false
	}
	cancel()
	return true
}

func (e *Engine) registerActive(restoreID string, cancel context.CancelFunc) {
	e.mu.Lock()
	e.active[restoreID] = cancel
	e.mu.Unlock()
}

func (e *Engine) unregisterActive(restoreID string) {
	e.mu.Lock()
	delete(e.active, restoreID)
	e.mu.Unlock()
}

func (e *Engine) hostKeyOptionsForTarget(ctx context.Context, target resolvedTarget) backup.HostKeyOptions {
	opts := backup.HostKeyOptions{
		PinnedFingerprint: target.Profile.SSHHostKeyFingerprint,
		KnownHostsPath:    e.knownHostsPath,
	}
	// Pin host key fingerprint ONLY for saved profiles, never for ad-hoc custom targets.
	if target.ProfileID != "" {
		pid := target.ProfileID
		opts.OnPinFingerprint = func(fp string) error {
			return e.store.UpdateHostKeyFingerprint(ctx, pid, fp)
		}
	}
	return opts
}

// VerifyFile resolves runID/filePath, executes Level 1 deep inspection, and logs a verify_file row.
func (e *Engine) VerifyFile(ctx context.Context, runID, filePath, trigger string) (*models.BackupInspectResult, error) {
	if trigger == "" {
		trigger = models.RunTriggerManual
	}
	src, err := resolveSource(ctx, e.store, runID, filePath)
	if err != nil {
		return nil, err
	}

	start := time.Now().UTC()
	res, inspectErr := InspectFile(src.FilePath)
	end := time.Now().UTC()

	status := models.RunStatusSuccess
	errMsg := ""
	var bytesProcessed int64
	var tablesCount int
	var warnings []string
	if inspectErr != nil {
		status = models.RunStatusFailed
		errMsg = inspectErr.Error()
	} else if res != nil {
		bytesProcessed = res.CompressedBytes
		if bytesProcessed == 0 {
			bytesProcessed = res.UncompressedBytes
		}
		tablesCount = res.TableCount
		warnings = res.Warnings
		if !res.Valid {
			status = models.RunStatusFailed
			errMsg = res.Error
		}
	}

	audit := &models.RestoreRun{
		ID:              uuid.NewString(),
		Operation:       models.RestoreOpVerifyFile,
		SourceRunID:     src.RunID,
		SourceProfileID: src.ProfileID,
		SourceFilePath:  src.FilePath,
		Status:          status,
		Trigger:         trigger,
		BytesProcessed:  bytesProcessed,
		TablesCount:     tablesCount,
		Warnings:        warnings,
		ErrorMessage:    errMsg,
		StartedAt:       start.Format(time.RFC3339),
		FinishedAt:      end.Format(time.RFC3339),
		DurationMs:      end.Sub(start).Milliseconds(),
	}
	_ = e.store.CreateRestoreRun(ctx, audit)
	return res, inspectErr
}

// TestRestoreTarget runs categorized pre-flight checks against a restore target.
func (e *Engine) TestRestoreTarget(ctx context.Context, req models.RestoreRequest) (*models.RestoreTargetCheckResult, error) {
	src, err := resolveSource(ctx, e.store, req.SourceRunID, req.SourceFilePath)
	if err != nil {
		return nil, err
	}
	target, err := resolveTarget(ctx, e.store, src, req.Target, req.TargetSecrets, req.Options)
	if err != nil {
		return nil, err
	}
	settings, _ := e.store.GetAppSettings(ctx)

	var inspectRes *models.BackupInspectResult
	if ir, iErr := InspectFile(src.FilePath); iErr == nil {
		inspectRes = ir
	}

	checkCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()

	hkOpts := e.hostKeyOptionsForTarget(checkCtx, target)
	return TestTarget(checkCtx, target, e.mysqlBin, settings.MysqldumpPath, hkOpts, inspectRes), nil
}

// RunTestRestore executes Level 2 live sandbox verification (temp DB or ephemeral Docker container).
func (e *Engine) RunTestRestore(
	ctx context.Context,
	req models.RestoreRequest,
	trigger string,
	onProgress func(models.RestoreProgressEvent),
) (*models.RestoreRun, error) {
	return e.RunTestRestoreWithID(ctx, uuid.NewString(), req, trigger, onProgress)
}

// RunTestRestoreWithID runs Level 2 live sandbox verification under a caller-provided restoreID
// so async IPC callers can return the ID immediately for cancellation tracking.
func (e *Engine) RunTestRestoreWithID(
	ctx context.Context,
	restoreID string,
	req models.RestoreRequest,
	trigger string,
	onProgress func(models.RestoreProgressEvent),
) (*models.RestoreRun, error) {
	if trigger == "" {
		trigger = models.RunTriggerManual
	}
	if restoreID == "" {
		restoreID = uuid.NewString()
	}

	runCtx, cancel := context.WithCancel(ctx)
	e.registerActive(restoreID, cancel)
	defer func() {
		cancel()
		e.unregisterActive(restoreID)
	}()

	src, err := resolveSource(runCtx, e.store, req.SourceRunID, req.SourceFilePath)
	if err != nil {
		return nil, err
	}

	useDocker := strings.TrimSpace(req.Options.DockerImage) != ""
	var target resolvedTarget
	if !useDocker {
		target, err = resolveTarget(runCtx, e.store, src, req.Target, req.TargetSecrets, req.Options)
		if err != nil {
			return nil, err
		}
	}

	start := time.Now().UTC()
	audit := &models.RestoreRun{
		ID:                 restoreID,
		Operation:          models.RestoreOpTestRestore,
		SourceRunID:        src.RunID,
		SourceProfileID:    src.ProfileID,
		SourceFilePath:     src.FilePath,
		TargetProfileID:    target.ProfileID,
		TargetLabel:        target.Label,
		TargetTransferMode: target.Profile.TransferMode,
		Status:             models.RunStatusRunning,
		Trigger:            trigger,
		StartedAt:          start.Format(time.RFC3339),
	}
	if useDocker {
		audit.TargetLabel = fmt.Sprintf("docker:%s", strings.TrimSpace(req.Options.DockerImage))
		audit.TargetTransferMode = "docker"
	}
	if err := e.store.CreateRestoreRun(runCtx, audit); err != nil {
		return nil, err
	}

	emit := func(stage string, processed, total int64, bps float64, msg string) {
		if onProgress == nil {
			return
		}
		onProgress(models.RestoreProgressEvent{
			RestoreID:      restoreID,
			Operation:      models.RestoreOpTestRestore,
			Stage:          stage,
			BytesProcessed: processed,
			TotalBytes:     total,
			BytesPerSecond: bps,
			Message:        msg,
		})
	}

	finish := func(status string, bytesProcessed int64, tablesCount int, warnings []string, runErr error) (*models.RestoreRun, error) {
		end := time.Now().UTC()
		audit.Status = status
		audit.BytesProcessed = bytesProcessed
		audit.TablesCount = tablesCount
		audit.Warnings = warnings
		audit.FinishedAt = end.Format(time.RFC3339)
		audit.DurationMs = end.Sub(start).Milliseconds()
		if runErr != nil {
			audit.ErrorMessage = runErr.Error()
		}
		saveCtx, saveCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer saveCancel()
		_ = e.store.UpdateRestoreRun(saveCtx, audit)
		return audit, runErr
	}

	emit("inspecting", 0, 0, 0, "Running Level 1 integrity check")
	inspectRes, inspectErr := InspectFile(src.FilePath)
	if inspectErr != nil {
		return finish(models.RunStatusFailed, 0, 0, nil, inspectErr)
	}
	if !inspectRes.Valid {
		return finish(models.RunStatusFailed, inspectRes.CompressedBytes, 0, inspectRes.Warnings, errors.New(inspectRes.Error))
	}

	settings, _ := e.store.GetAppSettings(runCtx)
	var processed int64
	var tables int
	var warnings []string
	var sandboxName string
	var runErr error

	if useDocker {
		processed, tables, warnings, sandboxName, runErr = runDockerSandbox(runCtx, src.FilePath, inspectRes, req.Options, emit)
		if sandboxName != "" {
			audit.TargetLabel = fmt.Sprintf("docker:%s (%s)", strings.TrimSpace(req.Options.DockerImage), sandboxName)
		}
	} else {
		hkOpts := e.hostKeyOptionsForTarget(runCtx, target)
		processed, tables, warnings, sandboxName, runErr = runTempDBSandbox(runCtx, target, restoreID, src.FilePath, inspectRes, req.Options, e.mysqlBin, settings.MysqldumpPath, hkOpts, emit)
		if sandboxName != "" {
			audit.TargetLabel = fmt.Sprintf("%s [temp:%s]", target.Label, sandboxName)
		}
	}

	if runErr != nil {
		status := models.RunStatusFailed
		if errors.Is(runErr, context.Canceled) || errors.Is(runCtx.Err(), context.Canceled) {
			status = models.RunStatusCancelled
		}
		return finish(status, processed, tables, warnings, runErr)
	}

	emit("done", processed, processed, 0, fmt.Sprintf("Sandbox test-restore passed (%d table(s) verified)", tables))
	return finish(models.RunStatusSuccess, processed, tables, warnings, nil)
}

// RunRestore executes a full database restore with explicit confirmation, optional safety snapshot,
// profile locking, target preparation, and SQLite audit logging.
func (e *Engine) RunRestore(
	ctx context.Context,
	req models.RestoreRequest,
	trigger string,
	onProgress func(models.RestoreProgressEvent),
) (*models.RestoreRun, error) {
	return e.RunRestoreWithID(ctx, uuid.NewString(), req, trigger, onProgress)
}

// RunRestoreWithID executes a full database restore under a caller-provided restoreID.
func (e *Engine) RunRestoreWithID(
	ctx context.Context,
	restoreID string,
	req models.RestoreRequest,
	trigger string,
	onProgress func(models.RestoreProgressEvent),
) (*models.RestoreRun, error) {
	if trigger == "" {
		trigger = models.RunTriggerManual
	}
	if restoreID == "" {
		restoreID = uuid.NewString()
	}

	runCtx, cancel := context.WithCancel(ctx)
	e.registerActive(restoreID, cancel)
	defer func() {
		cancel()
		e.unregisterActive(restoreID)
	}()

	src, err := resolveSource(runCtx, e.store, req.SourceRunID, req.SourceFilePath)
	if err != nil {
		return nil, err
	}
	target, err := resolveTarget(runCtx, e.store, src, req.Target, req.TargetSecrets, req.Options)
	if err != nil {
		return nil, err
	}

	if strings.TrimSpace(req.Options.ConfirmDBName) != target.Profile.DBName {
		return nil, fmt.Errorf("confirmation database name mismatch: expected %q", target.Profile.DBName)
	}

	start := time.Now().UTC()
	audit := &models.RestoreRun{
		ID:                 restoreID,
		Operation:          models.RestoreOpRestore,
		SourceRunID:        src.RunID,
		SourceProfileID:    src.ProfileID,
		SourceFilePath:     src.FilePath,
		TargetProfileID:    target.ProfileID,
		TargetLabel:        target.Label,
		TargetTransferMode: target.Profile.TransferMode,
		Status:             models.RunStatusRunning,
		Trigger:            trigger,
		StartedAt:          start.Format(time.RFC3339),
	}
	if err := e.store.CreateRestoreRun(runCtx, audit); err != nil {
		return nil, err
	}

	emit := func(stage string, processed, total int64, bps float64, msg string) {
		if onProgress == nil {
			return
		}
		onProgress(models.RestoreProgressEvent{
			RestoreID:      restoreID,
			Operation:      models.RestoreOpRestore,
			Stage:          stage,
			BytesProcessed: processed,
			TotalBytes:     total,
			BytesPerSecond: bps,
			Message:        msg,
		})
	}

	finish := func(status string, bytesProcessed int64, tablesCount int, warnings []string, runErr error) (*models.RestoreRun, error) {
		end := time.Now().UTC()
		audit.Status = status
		audit.BytesProcessed = bytesProcessed
		audit.TablesCount = tablesCount
		audit.Warnings = warnings
		audit.FinishedAt = end.Format(time.RFC3339)
		audit.DurationMs = end.Sub(start).Milliseconds()
		if runErr != nil {
			audit.ErrorMessage = runErr.Error()
		}
		saveCtx, saveCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer saveCancel()
		_ = e.store.UpdateRestoreRun(saveCtx, audit)
		return audit, runErr
	}

	emit("inspecting", 0, 0, 0, "Inspecting source backup file")
	inspectRes, inspectErr := InspectFile(src.FilePath)
	if inspectErr != nil {
		return finish(models.RunStatusFailed, 0, 0, nil, inspectErr)
	}
	var baseWarnings []string
	if !inspectRes.Valid {
		if !req.Options.Force {
			return finish(models.RunStatusFailed, inspectRes.CompressedBytes, 0, inspectRes.Warnings, errors.New(inspectRes.Error))
		}
		baseWarnings = append(baseWarnings, fmt.Sprintf("Proceeded despite verification error: %s", inspectRes.Error))
		emit("warning", inspectRes.CompressedBytes, inspectRes.CompressedBytes, 0, baseWarnings[0])
	}

	// Step 1: Safety snapshot MUST run BEFORE acquiring the restore profile lock,
	// because backup.Engine.RunBackup acquires TryAcquireProfileLock itself.
	if req.Options.TakeSafetyBackup && target.ProfileID != "" {
		if e.backupEngine == nil {
			return finish(models.RunStatusFailed, 0, 0, nil, errors.New("safety backup requested but backup engine is unavailable"))
		}
		emit("safety_backup", 0, 0, 0, fmt.Sprintf("Taking safety backup of %q before restore", target.Profile.Name))
		safeRun, safeErr := e.backupEngine.RunBackup(runCtx, target.ProfileID, trigger, func(ev models.ProgressEvent) {
			emit("safety_backup", ev.BytesWritten, ev.TotalBytes, ev.BytesPerSecond, ev.Message)
		})
		if safeErr != nil {
			status := models.RunStatusFailed
			if errors.Is(safeErr, context.Canceled) || errors.Is(runCtx.Err(), context.Canceled) {
				status = models.RunStatusCancelled
			}
			return finish(status, 0, 0, nil, fmt.Errorf("safety backup failed (restore aborted): %w", safeErr))
		}
		if safeRun != nil {
			audit.SafetyBackupRunID = safeRun.ID
		}
	}

	// Step 2: Acquire cross-process lock when restoring onto a saved profile.
	if target.ProfileID != "" {
		lock, lockErr := backup.TryAcquireProfileLock(e.lockDir, target.ProfileID)
		if lockErr != nil {
			return finish(models.RunStatusFailed, 0, 0, nil, fmt.Errorf("target profile is busy: %w", lockErr))
		}
		defer func() { _ = lock.Release() }()
	}

	settings, _ := e.store.GetAppSettings(runCtx)
	hkOpts := e.hostKeyOptionsForTarget(runCtx, target)

	// Step 3: Target preparation (optional CREATE DATABASE / DROP existing tables/views).
	if req.Options.CreateDBIfMissing || req.Options.DropExistingTables {
		emit("preparing", 0, inspectRes.CompressedBytes, 0, fmt.Sprintf("Preparing target database %s", target.Profile.DBName))
		if err := prepareTargetDatabase(runCtx, target, req.Options, e.mysqlBin, settings.MysqldumpPath, hkOpts); err != nil {
			status := models.RunStatusFailed
			if errors.Is(err, context.Canceled) || errors.Is(runCtx.Err(), context.Canceled) {
				status = models.RunStatusCancelled
			}
			return finish(status, 0, 0, nil, err)
		}
	}

	filterOpts := FilterOptions{
		StripDefiner:        req.Options.StripDefiner,
		StripMariaDBSandbox: req.Options.StripMariaDBSandbox,
		StripGTID:           req.Options.StripGTID,
	}

	// Step 4: Stream/upload restore via selected transfer mode.
	var processed int64
	var pipeErr error
	switch target.Profile.TransferMode {
	case models.TransferModeDirect:
		processed, pipeErr = runDirectRestore(runCtx, target, src.FilePath, inspectRes.IsGzip, filterOpts, e.mysqlBin, settings.MysqldumpPath, emit)
	case models.TransferModeSSHStream:
		processed, pipeErr = runSSHStreamRestore(runCtx, target, src.FilePath, inspectRes.IsGzip, filterOpts, hkOpts, emit)
	case models.TransferModeSSHSFTP:
		processed, pipeErr = runSSHSFTPRestore(runCtx, target, restoreID, src.FilePath, inspectRes.IsGzip, filterOpts, hkOpts, emit)
	default:
		pipeErr = fmt.Errorf("unsupported transfer mode %q", target.Profile.TransferMode)
	}
	if pipeErr != nil {
		status := models.RunStatusFailed
		if errors.Is(pipeErr, context.Canceled) || errors.Is(runCtx.Err(), context.Canceled) {
			status = models.RunStatusCancelled
		}
		return finish(status, processed, 0, nil, pipeErr)
	}

	// Step 5: Best-effort post-restore table count verification.
	warnings := baseWarnings
	tablesCount := 0
	cntCtx, cntCancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cntCancel()
	if n, cntErr := countTargetTables(cntCtx, target, e.mysqlBin, settings.MysqldumpPath, hkOpts); cntErr != nil {
		warnings = append(warnings, fmt.Sprintf("Restore completed, but could not count tables: %v", cntErr))
	} else {
		tablesCount = n
	}

	emit("done", processed, processed, 0, fmt.Sprintf("Restore completed (%d table(s))", tablesCount))
	return finish(models.RunStatusSuccess, processed, tablesCount, warnings, nil)
}
