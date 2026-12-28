package backup

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/netivo/db-backup/internal/models"
	"github.com/netivo/db-backup/internal/storage"
)

const progressEmitInterval = 250 * time.Millisecond

// Engine orchestrates backup runs, integrity verification, atomic writes, and connection tests.
type Engine struct {
	store          *storage.Store
	knownHostsPath string
}

// NewEngine creates a backup Engine backed by store.
func NewEngine(store *storage.Store) *Engine {
	return &Engine{
		store:          store,
		knownHostsPath: DefaultKnownHostsPath(),
	}
}

// SetKnownHostsPath overrides the OpenSSH known_hosts path (useful for tests).
func (e *Engine) SetKnownHostsPath(path string) {
	e.knownHostsPath = path
}

// CheckDestinationRoot verifies the target volume/mount root exists before MkdirAll,
// preventing backups from silently writing to an OS drive when an external 4 TB drive is unmounted.
func CheckDestinationRoot(localDest string) error {
	if strings.TrimSpace(localDest) == "" {
		return errors.New("local destination path is empty")
	}
	abs, err := filepath.Abs(localDest)
	if err != nil {
		return fmt.Errorf("resolve destination path: %w", err)
	}
	if runtime.GOOS == "windows" {
		vol := filepath.VolumeName(abs)
		if vol == "" {
			return fmt.Errorf("invalid Windows destination path %q", localDest)
		}
		root := vol + `\`
		if _, err := os.Stat(root); err != nil {
			return fmt.Errorf("backup drive %s is unavailable or unmounted: %w", root, err)
		}
		return nil
	}

	// On macOS/Linux, guard standard mount prefixes (/Volumes/<name>, /mnt/<name>, /media/<user>/<name>).
	clean := filepath.ToSlash(filepath.Clean(abs))
	parts := strings.Split(strings.TrimPrefix(clean, "/"), "/")
	if len(parts) >= 2 && (parts[0] == "Volumes" || parts[0] == "mnt") {
		mountRoot := "/" + parts[0] + "/" + parts[1]
		if _, err := os.Stat(mountRoot); err != nil {
			return fmt.Errorf("backup mount %s is unavailable or unmounted: %w", mountRoot, err)
		}
	}
	return nil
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

	if err := CheckDestinationRoot(p.LocalDest); err != nil {
		return nil, err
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

	emit("done", verifyRes.CompressedBytes, verifyRes.CompressedBytes, 0, "Backup completed and verified")
	return finish(models.RunStatusSuccess, true, finalPath, verifyRes.CompressedBytes, nil)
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
