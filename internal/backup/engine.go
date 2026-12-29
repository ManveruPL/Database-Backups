package backup

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/ManveruPL/Database-Backups/internal/models"
	"github.com/ManveruPL/Database-Backups/internal/notify"
	"github.com/ManveruPL/Database-Backups/internal/retention"
	"github.com/ManveruPL/Database-Backups/internal/storage"
)

const progressEmitInterval = 250 * time.Millisecond

// Engine orchestrates backup runs, integrity verification, atomic writes, and connection tests.
type Engine struct {
	store          *storage.Store
	knownHostsPath string
	lockDir        string
	notifier       *notify.Dispatcher
}

// NewEngine creates a backup Engine backed by store.
func NewEngine(store *storage.Store) *Engine {
	return &Engine{
		store:          store,
		knownHostsPath: DefaultKnownHostsPath(),
		lockDir:        store.LockDir(),
		notifier:       notify.NewDispatcher(store),
	}
}

// SetNotifier overrides the failure notification dispatcher (useful for tests).
func (e *Engine) SetNotifier(d *notify.Dispatcher) {
	e.notifier = d
}

// SetKnownHostsPath overrides the OpenSSH known_hosts path (useful for tests).
func (e *Engine) SetKnownHostsPath(path string) {
	e.knownHostsPath = path
}

// SetLockDir overrides the cross-process profile lock directory (useful for tests).
func (e *Engine) SetLockDir(dir string) {
	e.lockDir = dir
}

// CheckDestinationRoot verifies the target volume/mount root exists before MkdirAll,
// preventing backups from silently writing to an OS drive when an external 4 TB drive is unmounted.
func CheckDestinationRoot(localDest string) error {
	return retention.CheckDestinationRoot(localDest)
}

// RunBackup executes a full backup pipeline for profileID with atomic .part -> .sql.gz
// promotion only after command exit 0 and gzip CRC32 + SQL completion trailer verification.
func (e *Engine) RunBackup(
	ctx context.Context,
	profileID string,
	trigger string,
	onProgress func(models.ProgressEvent),
) (*models.BackupRun, error) {
	p, err := e.store.GetProfile(ctx, profileID)
	if err != nil {
		return nil, err
	}
	secrets, err := e.store.GetProfileSecrets(ctx, p.ID)
	if err != nil {
		return nil, err
	}
	settings, err := e.store.GetAppSettings(ctx)
	if err != nil {
		return nil, err
	}

	lock, err := TryAcquireProfileLock(e.lockDir, p.ID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = lock.Release() }()

	notifyFailure := func(status string, dur time.Duration, runErr error, emitFn func(string, int64, int64, float64, string)) {
		if e.notifier == nil || runErr == nil {
			return
		}
		nCtx, nCancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer nCancel()
		ev := notify.FailureEvent{
			ProfileID:    p.ID,
			ProfileName:  p.Name,
			DBTarget:     fmt.Sprintf("%s@%s:%d/%s", p.DBUser, p.DBHost, p.DBPort, p.DBName),
			TransferMode: p.TransferMode,
			Trigger:      trigger,
			Status:       status,
			ErrorMessage: runErr.Error(),
			Duration:     dur,
			OccurredAt:   time.Now().UTC(),
		}
		results := e.notifier.NotifyFailure(nCtx, ev)
		if emitFn != nil {
			for _, res := range results {
				if !res.Success {
					emitFn("warning", 0, 0, 0, fmt.Sprintf("Notification (%s) failed: %s", res.Channel, res.Message))
				}
			}
		}
	}

	var lowDiskWarning string
	if _, err := retention.CheckDiskSpace(p.LocalDest, settings.MinFreeDiskGB); err != nil {
		var lowErr *retention.InsufficientDiskSpaceError
		if errors.As(err, &lowErr) {
			if settings.HardStopOnLowDisk {
				notifyFailure(models.RunStatusFailed, 0, err, nil)
				return nil, err
			}
			lowDiskWarning = err.Error()
		} else {
			notifyFailure(models.RunStatusFailed, 0, err, nil)
			return nil, err
		}
	}

	profileDir := filepath.Join(p.LocalDest, SanitizeFilename(p.Name))
	if err := os.MkdirAll(profileDir, 0o700); err != nil {
		return nil, fmt.Errorf("create backup folder %s: %w", profileDir, err)
	}

	startTime := time.Now().UTC()
	filename := fmt.Sprintf("%s_%s.sql.gz", SanitizeFilename(p.DBName), startTime.Format("2006-01-02_15-04-05"))
	finalPath := filepath.Join(profileDir, filename)
	partPath := finalPath + ".part"

	runRec := &models.BackupRun{
		ID:           uuid.NewString(),
		ProfileID:    p.ID,
		Status:       models.RunStatusRunning,
		Trigger:      trigger,
		TransferMode: p.TransferMode,
		StartedAt:    startTime.Format(time.RFC3339),
	}
	if err := e.store.CreateRun(ctx, runRec); err != nil {
		return nil, err
	}

	runCtx := ctx
	var cancel context.CancelFunc
	if p.TimeoutSeconds > 0 {
		runCtx, cancel = context.WithTimeout(ctx, time.Duration(p.TimeoutSeconds)*time.Second)
		defer cancel()
	}

	emit := func(stage string, bytesWritten, totalBytes int64, bps float64, msg string) {
		if onProgress == nil {
			return
		}
		onProgress(models.ProgressEvent{
			RunID:          runRec.ID,
			ProfileID:      p.ID,
			Stage:          stage,
			BytesWritten:   bytesWritten,
			TotalBytes:     totalBytes,
			BytesPerSecond: bps,
			Message:        msg,
		})
	}
	if lowDiskWarning != "" {
		emit("warning", 0, 0, 0, lowDiskWarning)
	}

	cleanupPart := true
	defer func() {
		if cleanupPart {
			_ = os.Remove(partPath)
		}
	}()

	hkOpts := HostKeyOptions{
		PinnedFingerprint: p.SSHHostKeyFingerprint,
		KnownHostsPath:    e.knownHostsPath,
		OnPinFingerprint: func(fp string) error {
			return e.store.UpdateHostKeyFingerprint(ctx, p.ID, fp)
		},
	}

	var written int64
	var pipeErr error
	switch p.TransferMode {
	case models.TransferModeSSHStream:
		written, pipeErr = runSSHStream(runCtx, *p, secrets, partPath, hkOpts, emit)
	case models.TransferModeSSHSFTP:
		written, pipeErr = runSSHSFTP(runCtx, *p, secrets, runRec.ID, partPath, hkOpts, emit)
	case models.TransferModeDirect:
		written, pipeErr = runDirect(runCtx, *p, secrets, settings, partPath, emit)
	default:
		pipeErr = fmt.Errorf("unsupported transfer mode %q", p.TransferMode)
	}

	finish := func(status string, crcVerified bool, finalFile string, bytesWritten int64, runErr error) (*models.BackupRun, error) {
		end := time.Now().UTC()
		runRec.Status = status
		runRec.CRCVerified = crcVerified
		runRec.FilePath = finalFile
		runRec.BytesWritten = bytesWritten
		runRec.FinishedAt = end.Format(time.RFC3339)
		runRec.DurationMs = end.Sub(startTime).Milliseconds()
		if runErr != nil {
			runRec.ErrorMessage = runErr.Error()
		}
		saveCtx, saveCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer saveCancel()
		_ = e.store.UpdateRun(saveCtx, runRec)
		if status == models.RunStatusFailed || status == models.RunStatusCancelled {
			notifyFailure(status, end.Sub(startTime), runErr, emit)
		}
		return runRec, runErr
	}

	if pipeErr != nil {
		status := models.RunStatusFailed
		if errors.Is(pipeErr, context.Canceled) || errors.Is(ctx.Err(), context.Canceled) {
			status = models.RunStatusCancelled
		}
		return finish(status, false, "", written, pipeErr)
	}

	emit("verifying", written, written, 0, "Verifying gzip CRC32 integrity and SQL completion trailer")
	verifyRes, err := VerifyGzipSQLFile(partPath)
	if err != nil {
		return finish(models.RunStatusFailed, false, "", written, err)
	}

	emit("finalizing", verifyRes.CompressedBytes, verifyRes.CompressedBytes, 0, "Promoting verified backup file")
	if err := os.Rename(partPath, finalPath); err != nil {
		return finish(models.RunStatusFailed, false, "", verifyRes.CompressedBytes, fmt.Errorf("rename verified backup: %w", err))
	}
	cleanupPart = false

	var warnings []string
	if lowDiskWarning != "" {
		warnings = append(warnings, lowDiskWarning)
	}
	var anomaly *SizeAnomaly
	if p.SizeChangeWarnPercent > 0 {
		if prevRuns, prevErr := e.store.ListRecentSuccessfulRuns(ctx, p.ID, runRec.ID, 5); prevErr == nil && len(prevRuns) > 0 {
			prevSizes := make([]int64, 0, len(prevRuns))
			for _, pr := range prevRuns {
				prevSizes = append(prevSizes, pr.BytesWritten)
			}
			if a := CheckSizeAnomaly(verifyRes.CompressedBytes, prevSizes, p.SizeChangeWarnPercent); a != nil {
				anomaly = a
				warnings = append(warnings, a.Message)
				emit("warning", verifyRes.CompressedBytes, verifyRes.CompressedBytes, 0, a.Message)
			}
		}
	}
	if len(warnings) > 0 {
		runRec.WarningMessage = strings.Join(warnings, "; ")
	}

	emit("done", verifyRes.CompressedBytes, verifyRes.CompressedBytes, 0, "Backup completed and verified")
	savedRun, _ := finish(models.RunStatusSuccess, true, finalPath, verifyRes.CompressedBytes, nil)

	if anomaly != nil {
		end := time.Now().UTC()
		notifyFailure("warning", end.Sub(startTime), errors.New(anomaly.Message), emit)
	}

	if p.AutoCleanup {
		pruneCtx, pruneCancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer pruneCancel()
		pruneRes, pruneErr := retention.PruneProfile(pruneCtx, e.store, *p, retention.PruneOptions{
			DryRun:               false,
			RequireLatestSuccess: true,
			Now:                  time.Now(),
		})
		if pruneErr == nil && pruneRes.DeletedCount > 0 {
			emit("pruning", verifyRes.CompressedBytes, verifyRes.CompressedBytes, 0,
				fmt.Sprintf("Pruned %d old backup(s), reclaimed %d bytes", pruneRes.DeletedCount, pruneRes.ReclaimedBytes))
		}
	}
	return savedRun, nil
}

// TestProfile loads profile credentials/settings and executes categorized connection tests.
func (e *Engine) TestProfile(ctx context.Context, profileID string) (*models.ConnectionTestResult, error) {
	p, err := e.store.GetProfile(ctx, profileID)
	if err != nil {
		return nil, err
	}
	secrets, err := e.store.GetProfileSecrets(ctx, p.ID)
	if err != nil {
		return nil, err
	}
	settings, err := e.store.GetAppSettings(ctx)
	if err != nil {
		return nil, err
	}
	hkOpts := HostKeyOptions{
		PinnedFingerprint: p.SSHHostKeyFingerprint,
		KnownHostsPath:    e.knownHostsPath,
		OnPinFingerprint: func(fp string) error {
			return e.store.UpdateHostKeyFingerprint(ctx, p.ID, fp)
		},
	}
	return TestConnection(ctx, *p, secrets, settings, hkOpts), nil
}

type progressWriter struct {
	w       io.Writer
	stage   string
	total   int64
	emit    func(stage string, bytesWritten, totalBytes int64, bps float64, msg string)
	written int64
	start   time.Time
	last    time.Time
}

func newProgressWriter(w io.Writer, stage string, total int64, emit func(string, int64, int64, float64, string)) *progressWriter {
	now := time.Now()
	return &progressWriter{
		w:     w,
		stage: stage,
		total: total,
		emit:  emit,
		start: now,
		last:  now,
	}
}

func (pw *progressWriter) Write(p []byte) (int, error) {
	n, err := pw.w.Write(p)
	pw.written += int64(n)
	if pw.emit != nil && time.Since(pw.last) >= progressEmitInterval {
		pw.last = time.Now()
		pw.emit(pw.stage, pw.written, pw.total, pw.bps(), "")
	}
	return n, err
}

func (pw *progressWriter) Total() int64 {
	return pw.written
}

func (pw *progressWriter) Flush() {
	if pw.emit != nil {
		pw.emit(pw.stage, pw.written, pw.total, pw.bps(), "")
	}
}

func (pw *progressWriter) bps() float64 {
	elapsed := time.Since(pw.start).Seconds()
	if elapsed <= 0 {
		return 0
	}
	return float64(pw.written) / elapsed
}
