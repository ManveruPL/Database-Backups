package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"time"

	"github.com/ManveruPL/Database-Backups/internal/autostart"
	"github.com/ManveruPL/Database-Backups/internal/backup"
	"github.com/ManveruPL/Database-Backups/internal/crypto"
	"github.com/ManveruPL/Database-Backups/internal/models"
	"github.com/ManveruPL/Database-Backups/internal/notify"
	"github.com/ManveruPL/Database-Backups/internal/restore"
	"github.com/ManveruPL/Database-Backups/internal/retention"
	"github.com/ManveruPL/Database-Backups/internal/scheduler"
	"github.com/ManveruPL/Database-Backups/internal/storage"
	"github.com/ManveruPL/Database-Backups/internal/tray"
	"github.com/ManveruPL/Database-Backups/internal/version"
	"github.com/google/uuid"
	"github.com/wailsapp/wails/v2/pkg/options"
	wailsRuntime "github.com/wailsapp/wails/v2/pkg/runtime"
)

// App exposes backend operations and events to the Wails v2 React frontend.
type App struct {
	ctx            context.Context
	store          *storage.Store
	engine         *backup.Engine
	restoreEngine  *restore.Engine
	scheduler      *scheduler.Scheduler
	trayCtrl       *tray.Controller
	quitting       atomic.Bool
	startMinimized bool
}

// NewApp constructs the desktop App coordinator without touching storage or keyring
// so Wails binding generation works safely in headless CI environments.
func NewApp(startMinimized bool) *App {
	return &App{
		startMinimized: startMinimized,
	}
}

func (a *App) ensureReady() error {
	if a.store == nil || a.scheduler == nil || a.engine == nil || a.restoreEngine == nil {
		return errors.New("application is still initializing or failed to open storage")
	}
	return nil
}

func (a *App) startup(ctx context.Context) {
	a.ctx = ctx

	dbPath, err := storage.DefaultDBPath()
	if err != nil {
		a.failStartup(ctx, fmt.Sprintf("Failed to resolve database path: %v", err))
		return
	}
	vault, err := crypto.OpenDefaultVault(storage.DefaultSaltPath(dbPath))
	if err != nil {
		a.failStartup(ctx, fmt.Sprintf("Failed to open credential vault: %v", err))
		return
	}
	store, err := storage.Open(dbPath, vault)
	if err != nil {
		a.failStartup(ctx, fmt.Sprintf("Failed to open database: %v", err))
		return
	}

	a.store = store
	a.engine = backup.NewEngine(store)
	a.restoreEngine = restore.NewEngine(store, a.engine)

	cb := scheduler.Callbacks{
		OnProgress: func(ev models.ProgressEvent) {
			if a.ctx != nil {
				wailsRuntime.EventsEmit(a.ctx, "backup:progress", ev)
			}
		},
		OnCompleted: func(profileID string, runRes *models.BackupRun, err error) {
			if a.ctx != nil {
				ev := models.BackupCompletedEvent{
					ProfileID: profileID,
					Run:       runRes,
				}
				if err != nil {
					ev.Error = err.Error()
				}
				wailsRuntime.EventsEmit(a.ctx, "backup:completed", ev)
			}
			a.refreshTrayTooltip()
		},
		OnScheduleUpdated: func() {
			if a.ctx != nil {
				wailsRuntime.EventsEmit(a.ctx, "schedule:updated", true)
			}
			a.refreshTrayTooltip()
		},
		OnCleanupCompleted: func(summary *models.PruneSummary, _ error) {
			if a.ctx != nil && summary != nil {
				wailsRuntime.EventsEmit(a.ctx, "retention:cleaned", summary)
			}
		},
	}

	a.scheduler = scheduler.New(store, a.engine, cb, scheduler.WithProfileLocker(a.tryLockProfile))
	a.trayCtrl = tray.New(tray.Callbacks{
		OnShow: a.showWindow,
		OnRunAllDue: func() {
			a.RunAllDue()
		},
		OnQuit: func() {
			a.Quit()
		},
	})

	if settings, sErr := store.GetAppSettings(ctx); sErr == nil && settings.StartMinimized {
		a.startMinimized = true
	}

	_ = a.scheduler.Start(ctx, true)
	a.trayCtrl.Start()
	a.refreshTrayTooltip()

	if a.startMinimized {
		wailsRuntime.WindowHide(ctx)
	}
}

func (a *App) showWindow() {
	if a.ctx == nil {
		return
	}
	wailsRuntime.WindowShow(a.ctx)
	wailsRuntime.WindowUnminimise(a.ctx)
}

func (a *App) onSecondInstanceLaunch(data options.SecondInstanceData) {
	for _, arg := range data.Args {
		if arg == "--minimized" {
			return
		}
	}
	a.showWindow()
}

func (a *App) failStartup(ctx context.Context, msg string) {
	fmt.Fprintln(os.Stderr, msg)
	_, _ = wailsRuntime.MessageDialog(ctx, wailsRuntime.MessageDialogOptions{
		Type:    wailsRuntime.ErrorDialog,
		Title:   "Database Backups — Startup Error",
		Message: msg,
	})
	a.quitting.Store(true)
	wailsRuntime.Quit(ctx)
}

func (a *App) beforeClose(ctx context.Context) bool {
	if a.quitting.Load() {
		return false
	}
	wailsRuntime.WindowHide(ctx)
	return true
}

func (a *App) shutdown(_ context.Context) {
	if a.trayCtrl != nil {
		a.trayCtrl.Stop()
	}
	if a.scheduler != nil {
		a.scheduler.Stop()
	}
	if a.store != nil {
		_ = a.store.Close()
	}
}

func (a *App) refreshTrayTooltip() {
	if a.scheduler == nil || a.trayCtrl == nil {
		return
	}
	nextRuns := a.scheduler.NextRunMap()
	if len(nextRuns) == 0 {
		a.trayCtrl.UpdateTooltip("Database Backups — No scheduled backups")
		return
	}
	var earliest time.Time
	for _, t := range nextRuns {
		if earliest.IsZero() || t.Before(earliest) {
			earliest = t
		}
	}
	a.trayCtrl.UpdateTooltip(fmt.Sprintf("Database Backups — Next: %s", earliest.Format("Mon 15:04")))
}

// GetDashboard returns all profiles enriched with running state, last run, and next run time.
func (a *App) GetDashboard() ([]models.ProfileDashboardItem, error) {
	if err := a.ensureReady(); err != nil {
		return nil, err
	}
	ctx := a.opCtx()
	profiles, err := a.store.ListProfiles(ctx)
	if err != nil {
		return nil, err
	}
	nextMap := a.scheduler.NextRunMap()
	items := make([]models.ProfileDashboardItem, 0, len(profiles))
	for _, p := range profiles {
		item := models.ProfileDashboardItem{
			Profile:   p,
			IsRunning: a.scheduler.IsRunning(p.ID),
		}
		if runs, rErr := a.store.ListRunsByProfile(ctx, p.ID, 1); rErr == nil && len(runs) > 0 {
			last := runs[0]
			item.LastRun = &last
		}
		if nr, ok := nextMap[p.ID]; ok {
			item.NextRun = nr.Format(time.RFC3339)
		}
		items = append(items, item)
	}
	return items, nil
}

// GetProfile loads a single profile by ID (without raw secrets).
func (a *App) GetProfile(id string) (*models.Profile, error) {
	if err := a.ensureReady(); err != nil {
		return nil, err
	}
	return a.store.GetProfile(a.opCtx(), id)
}

// SaveProfile creates or updates a profile, validates cron, and reloads the scheduler.
func (a *App) SaveProfile(req models.ProfileSaveRequest) (*models.Profile, error) {
	if err := a.ensureReady(); err != nil {
		return nil, err
	}
	if err := scheduler.ValidateCronExpr(req.Profile.CronExpr); err != nil {
		return nil, err
	}
	ctx := a.opCtx()
	var saved *models.Profile
	var err error
	if req.Profile.ID == "" {
		sec := models.ProfileSecrets{}
		if req.Secrets.DBPassword != nil {
			sec.DBPassword = *req.Secrets.DBPassword
		}
		if req.Secrets.SSHPassword != nil {
			sec.SSHPassword = *req.Secrets.SSHPassword
		}
		if req.Secrets.SSHKeyPassphrase != nil {
			sec.SSHKeyPassphrase = *req.Secrets.SSHKeyPassphrase
		}
		saved, err = a.store.CreateProfile(ctx, &req.Profile, sec)
	} else {
		saved, err = a.store.UpdateProfile(ctx, &req.Profile, req.Secrets)
	}
	if err != nil {
		return nil, err
	}
	_ = a.scheduler.Reload(ctx)
	return saved, nil
}

// DeleteProfile deletes a profile by UUID and reloads the scheduler.
func (a *App) DeleteProfile(id string) error {
	if err := a.ensureReady(); err != nil {
		return err
	}
	a.scheduler.CancelProfile(id)
	ctx := a.opCtx()
	if err := a.store.DeleteProfile(ctx, id); err != nil {
		return err
	}
	_ = a.scheduler.Reload(ctx)
	return nil
}

// ToggleProfileEnabled enables or pauses a profile and reloads the scheduler.
func (a *App) ToggleProfileEnabled(id string, enabled bool) (*models.Profile, error) {
	if err := a.ensureReady(); err != nil {
		return nil, err
	}
	ctx := a.opCtx()
	p, err := a.store.GetProfile(ctx, id)
	if err != nil {
		return nil, err
	}
	p.Enabled = enabled
	updated, err := a.store.UpdateProfile(ctx, p, models.SecretUpdates{})
	if err != nil {
		return nil, err
	}
	_ = a.scheduler.Reload(ctx)
	return updated, nil
}

// ResetHostKeyFingerprint clears the pinned TOFU SSH host key fingerprint for a profile.
func (a *App) ResetHostKeyFingerprint(id string) error {
	if err := a.ensureReady(); err != nil {
		return err
	}
	return a.store.UpdateHostKeyFingerprint(a.opCtx(), id, "")
}

// TestConnection runs categorized SSH / dump tools / MySQL / destination tests asynchronously.
// When editing an existing profile, nil SecretUpdates fields fall back to stored secrets.
func (a *App) TestConnection(req models.ProfileSaveRequest) (*models.ConnectionTestResult, error) {
	if err := a.ensureReady(); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(a.opCtx(), 45*time.Second)
	defer cancel()

	var sec models.ProfileSecrets
	if req.Profile.ID != "" {
		if stored, err := a.store.GetProfileSecrets(ctx, req.Profile.ID); err == nil {
			sec = stored
		}
	}
	if req.Secrets.DBPassword != nil {
		sec.DBPassword = *req.Secrets.DBPassword
	}
	if req.Secrets.SSHPassword != nil {
		sec.SSHPassword = *req.Secrets.SSHPassword
	}
	if req.Secrets.SSHKeyPassphrase != nil {
		sec.SSHKeyPassphrase = *req.Secrets.SSHKeyPassphrase
	}

	settings, err := a.store.GetAppSettings(ctx)
	if err != nil {
		return nil, err
	}

	hkOpts := backup.HostKeyOptions{
		PinnedFingerprint: req.Profile.SSHHostKeyFingerprint,
		KnownHostsPath:    backup.DefaultKnownHostsPath(),
		OnPinFingerprint: func(fp string) error {
			if req.Profile.ID != "" {
				return a.store.UpdateHostKeyFingerprint(ctx, req.Profile.ID, fp)
			}
			return nil
		},
	}
	return backup.TestConnection(ctx, req.Profile, sec, settings, hkOpts), nil
}

// RunBackup enqueues a manual backup run for profileID inside the bounded worker pool.
func (a *App) RunBackup(profileID string) error {
	if err := a.ensureReady(); err != nil {
		return err
	}
	if !a.scheduler.Enqueue(profileID, models.RunTriggerManual) {
		return errors.New("backup is already queued or running for this profile")
	}
	return nil
}

// RunAllDue enqueues all overdue scheduled profiles immediately.
func (a *App) RunAllDue() int {
	if a.scheduler == nil {
		return 0
	}
	return a.scheduler.CheckMissedSchedules(a.opCtx())
}

// CancelBackup cancels a queued or running backup for profileID.
func (a *App) CancelBackup(profileID string) bool {
	if a.scheduler == nil {
		return false
	}
	return a.scheduler.CancelProfile(profileID)
}

// GetHistory returns recent backup runs (for all profiles when profileID is empty).
func (a *App) GetHistory(profileID string, limit int) ([]models.BackupRun, error) {
	if err := a.ensureReady(); err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = 100
	}
	ctx := a.opCtx()
	if strings.TrimSpace(profileID) == "" {
		return a.store.ListRecentRuns(ctx, limit)
	}
	return a.store.ListRunsByProfile(ctx, profileID, limit)
}

// InspectBackup runs Level 1 offline deep verification on a backup run or local file path.
func (a *App) InspectBackup(runID string, filePath string) (*models.BackupInspectResult, error) {
	if err := a.ensureReady(); err != nil {
		return nil, err
	}
	return a.restoreEngine.VerifyFile(a.opCtx(), runID, filePath, models.RunTriggerManual)
}

// TestRestoreTarget runs categorized pre-flight checks against a restore target.
func (a *App) TestRestoreTarget(req models.RestoreRequest) (*models.RestoreTargetCheckResult, error) {
	if err := a.ensureReady(); err != nil {
		return nil, err
	}
	return a.restoreEngine.TestRestoreTarget(a.opCtx(), req)
}

// StartTestRestore launches a Level 2 live sandbox test-restore asynchronously and returns its restoreID.
func (a *App) StartTestRestore(req models.RestoreRequest) (string, error) {
	if err := a.ensureReady(); err != nil {
		return "", err
	}
	restoreID := uuid.NewString()
	go func() {
		runRes, err := a.restoreEngine.RunTestRestoreWithID(
			a.opCtx(),
			restoreID,
			req,
			models.RunTriggerManual,
			func(ev models.RestoreProgressEvent) {
				if a.ctx != nil {
					wailsRuntime.EventsEmit(a.ctx, "restore:progress", ev)
				}
			},
		)
		if a.ctx == nil {
			return
		}
		if runRes == nil {
			errMsg := ""
			if err != nil {
				errMsg = err.Error()
			}
			now := time.Now().UTC().Format(time.RFC3339)
			runRes = &models.RestoreRun{
				ID:             restoreID,
				Operation:      models.RestoreOpTestRestore,
				SourceRunID:    req.SourceRunID,
				SourceFilePath: req.SourceFilePath,
				Status:         models.RunStatusFailed,
				Trigger:        models.RunTriggerManual,
				ErrorMessage:   errMsg,
				StartedAt:      now,
				FinishedAt:     now,
			}
		}
		wailsRuntime.EventsEmit(a.ctx, "restore:completed", *runRes)
	}()
	return restoreID, nil
}

// StartRestore launches a full database restore asynchronously and returns its restoreID.
func (a *App) StartRestore(req models.RestoreRequest) (string, error) {
	if err := a.ensureReady(); err != nil {
		return "", err
	}
	restoreID := uuid.NewString()
	go func() {
		runRes, err := a.restoreEngine.RunRestoreWithID(
			a.opCtx(),
			restoreID,
			req,
			models.RunTriggerManual,
			func(ev models.RestoreProgressEvent) {
				if a.ctx != nil {
					wailsRuntime.EventsEmit(a.ctx, "restore:progress", ev)
				}
			},
		)
		if a.ctx == nil {
			return
		}
		if runRes == nil {
			errMsg := ""
			if err != nil {
				errMsg = err.Error()
			}
			now := time.Now().UTC().Format(time.RFC3339)
			runRes = &models.RestoreRun{
				ID:             restoreID,
				Operation:      models.RestoreOpRestore,
				SourceRunID:    req.SourceRunID,
				SourceFilePath: req.SourceFilePath,
				Status:         models.RunStatusFailed,
				Trigger:        models.RunTriggerManual,
				ErrorMessage:   errMsg,
				StartedAt:      now,
				FinishedAt:     now,
			}
		}
		wailsRuntime.EventsEmit(a.ctx, "restore:completed", *runRes)
	}()
	return restoreID, nil
}

// CancelRestore cancels an active restore or sandbox test-restore operation by ID.
func (a *App) CancelRestore(restoreID string) bool {
	if a.restoreEngine == nil {
		return false
	}
	return a.restoreEngine.Cancel(restoreID)
}

// GetRestoreHistory returns recent verify, test-restore, and restore audit records.
func (a *App) GetRestoreHistory(limit int) ([]models.RestoreRun, error) {
	if err := a.ensureReady(); err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = 100
	}
	return a.store.ListRestoreRuns(a.opCtx(), limit)
}

// GetSettings loads global application settings.
func (a *App) GetSettings() (models.AppSettings, error) {
	if err := a.ensureReady(); err != nil {
		return models.DefaultAppSettings(), err
	}
	cfg, err := a.store.GetAppSettings(a.opCtx())
	if err != nil {
		return cfg, err
	}
	if enabled, aErr := autostart.IsEnabled(); aErr == nil {
		cfg.StartOnLogin = enabled
	}
	return cfg, nil
}

// SaveSettings persists global settings, syncs OS login autostart, and reloads the scheduler.
func (a *App) SaveSettings(cfg models.AppSettings) error {
	if err := a.ensureReady(); err != nil {
		return err
	}
	if err := scheduler.ValidateCronExpr(cfg.CleanupCron); err != nil {
		return fmt.Errorf("invalid cleanup cron expression: %w", err)
	}
	ctx := a.opCtx()
	if err := a.store.SaveAppSettings(ctx, cfg); err != nil {
		return err
	}
	if err := autostart.SetEnabled(cfg.StartOnLogin); err != nil {
		return err
	}
	return a.scheduler.Reload(ctx)
}

func (a *App) tryLockProfile(profileID string) (func(), bool) {
	if a.store == nil {
		return nil, false
	}
	lock, err := backup.TryAcquireProfileLock(a.store.LockDir(), profileID)
	if err != nil {
		return nil, false
	}
	return func() { _ = lock.Release() }, true
}

func (a *App) runPruneOp(profileID string, dryRun bool) (*models.PruneSummary, error) {
	if err := a.ensureReady(); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(a.opCtx(), 2*time.Minute)
	defer cancel()

	opts := retention.PruneOptions{
		DryRun:               dryRun,
		RequireLatestSuccess: false,
		Now:                  time.Now(),
		TryLock:              a.tryLockProfile,
	}

	if strings.TrimSpace(profileID) == "" {
		return retention.PruneAllProfiles(ctx, a.store, opts)
	}
	p, err := a.store.GetProfile(ctx, strings.TrimSpace(profileID))
	if err != nil {
		return nil, err
	}
	ps, err := retention.PruneProfile(ctx, a.store, *p, opts)
	if err != nil {
		ps.Errors = append(ps.Errors, err.Error())
	}
	return &models.PruneSummary{
		DryRun:              dryRun,
		Profiles:            []models.PruneProfileSummary{ps},
		TotalDeleted:        ps.DeletedCount,
		TotalMissing:        ps.MissingCount,
		TotalReclaimedBytes: ps.ReclaimedBytes,
		CompletedAt:         opts.Now.UTC().Format(time.RFC3339),
	}, nil
}

// PreviewPrune evaluates retention rules without deleting files or updating SQLite.
// When profileID is empty, all profiles are previewed.
func (a *App) PreviewPrune(profileID string) (*models.PruneSummary, error) {
	return a.runPruneOp(profileID, true)
}

// RunPrune executes retention cleanup for one profile (or all profiles when profileID is empty)
// and emits a retention:cleaned event.
func (a *App) RunPrune(profileID string) (*models.PruneSummary, error) {
	summary, err := a.runPruneOp(profileID, false)
	if err != nil {
		return nil, err
	}
	if a.ctx != nil && summary != nil {
		wailsRuntime.EventsEmit(a.ctx, "retention:cleaned", summary)
	}
	return summary, nil
}

// CheckDiskStatus checks mount-root presence and free disk space for path.
func (a *App) CheckDiskStatus(path string) models.DiskStatus {
	minGB := 20
	if a.store != nil {
		if settings, err := a.store.GetAppSettings(a.opCtx()); err == nil {
			minGB = settings.MinFreeDiskGB
		}
	}
	info, err := retention.CheckDiskSpace(path, minGB)
	if err != nil {
		var lowErr *retention.InsufficientDiskSpaceError
		if errors.As(err, &lowErr) {
			return models.DiskStatus{
				Path:           info.Path,
				TotalBytes:     info.TotalBytes,
				AvailableBytes: info.AvailableBytes,
				LowSpace:       true,
				Error:          err.Error(),
			}
		}
		return models.DiskStatus{
			Path:  path,
			Error: err.Error(),
		}
	}
	return models.DiskStatus{
		Path:           info.Path,
		TotalBytes:     info.TotalBytes,
		AvailableBytes: info.AvailableBytes,
	}
}

// PickFolder opens a native OS directory selection dialog.
func (a *App) PickFolder(title string) (string, error) {
	if title == "" {
		title = "Select Destination Folder"
	}
	return wailsRuntime.OpenDirectoryDialog(a.ctx, wailsRuntime.OpenDialogOptions{
		Title: title,
	})
}

// PickFile opens a native OS file selection dialog.
func (a *App) PickFile(title string) (string, error) {
	if title == "" {
		title = "Select File"
	}
	return wailsRuntime.OpenFileDialog(a.ctx, wailsRuntime.OpenDialogOptions{
		Title: title,
	})
}

// OpenFolder opens a folder in the OS file manager.
func (a *App) OpenFolder(path string) error {
	if strings.TrimSpace(path) == "" {
		return errors.New("folder path is empty")
	}
	if err := retention.CheckDestinationRoot(path); err != nil {
		return err
	}
	clean := filepath.Clean(path)
	if err := os.MkdirAll(clean, 0o700); err != nil {
		return err
	}
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("explorer", clean)
	case "darwin":
		cmd = exec.Command("open", clean)
	default:
		cmd = exec.Command("xdg-open", clean)
	}
	return cmd.Start()
}

// ExportProfilesDialog opens a Save File dialog and exports encrypted profiles.
func (a *App) ExportProfilesDialog(passphrase string) (string, error) {
	if err := a.ensureReady(); err != nil {
		return "", err
	}
	if passphrase == "" {
		return "", errors.New("export passphrase is required")
	}
	defaultName := fmt.Sprintf("database-backups-profiles-%s.json.enc", time.Now().Format("2006-01-02"))
	savePath, err := wailsRuntime.SaveFileDialog(a.ctx, wailsRuntime.SaveDialogOptions{
		Title:           "Export Encrypted Profiles",
		DefaultFilename: defaultName,
		Filters: []wailsRuntime.FileFilter{
			{DisplayName: "Encrypted Backup Bundle (*.enc)", Pattern: "*.enc;*.json"},
		},
	})
	if err != nil || savePath == "" {
		return "", err
	}
	data, err := a.store.ExportProfiles(a.opCtx(), passphrase)
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(savePath, data, 0o600); err != nil {
		return "", err
	}
	return savePath, nil
}

// ImportProfilesDialog opens an Open File dialog and imports encrypted profiles.
func (a *App) ImportProfilesDialog(passphrase string, overwrite bool) (*models.ImportResult, error) {
	if err := a.ensureReady(); err != nil {
		return nil, err
	}
	if passphrase == "" {
		return nil, errors.New("import passphrase is required")
	}
	openPath, err := wailsRuntime.OpenFileDialog(a.ctx, wailsRuntime.OpenDialogOptions{
		Title: "Import Encrypted Profiles",
		Filters: []wailsRuntime.FileFilter{
			{DisplayName: "Encrypted Backup Bundle (*.enc)", Pattern: "*.enc;*.json"},
		},
	})
	if err != nil || openPath == "" {
		return nil, err
	}
	data, err := os.ReadFile(openPath)
	if err != nil {
		return nil, err
	}
	res, err := a.store.ImportProfiles(a.opCtx(), data, passphrase, overwrite)
	if err != nil {
		return nil, err
	}
	_ = a.scheduler.Reload(a.opCtx())
	return res, nil
}

// GetNotificationSettings loads failure notification settings without exposing raw secrets.
func (a *App) GetNotificationSettings() (models.NotificationSettings, error) {
	if err := a.ensureReady(); err != nil {
		return models.NotificationSettings{}, err
	}
	return a.store.GetNotificationSettings(a.opCtx())
}

// SaveNotificationSettings persists failure notification settings and optional encrypted secrets.
func (a *App) SaveNotificationSettings(req models.NotificationSaveRequest) (models.NotificationSettings, error) {
	if err := a.ensureReady(); err != nil {
		return models.NotificationSettings{}, err
	}
	return a.store.SaveNotificationSettings(a.opCtx(), req.Settings, req.Secrets)
}

// TestNotification sends a synthetic test alert to one channel ("smtp", "google_chat", "slack") or "all".
// Nil secret update fields fall back to currently saved encrypted credentials.
func (a *App) TestNotification(req models.NotificationSaveRequest, channel string) ([]models.NotificationChannelResult, error) {
	if err := a.ensureReady(); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(a.opCtx(), 30*time.Second)
	defer cancel()

	sec, err := a.store.GetNotificationSecrets(ctx)
	if err != nil {
		return nil, err
	}
	if req.Secrets.SMTPPassword != nil {
		sec.SMTPPassword = *req.Secrets.SMTPPassword
	}
	if req.Secrets.GoogleChatWebhook != nil {
		sec.GoogleChatWebhook = *req.Secrets.GoogleChatWebhook
	}
	if req.Secrets.SlackWebhook != nil {
		sec.SlackWebhook = *req.Secrets.SlackWebhook
	}

	return notify.NewDispatcher(a.store).SendTest(ctx, req.Settings, sec, channel), nil
}

// GetVersion returns build-time version and runtime metadata.
func (a *App) GetVersion() version.Info {
	return version.Get()
}

// Quit stops the tray and scheduler and exits the desktop application completely.
func (a *App) Quit() {
	a.quitting.Store(true)
	if a.ctx != nil {
		wailsRuntime.Quit(a.ctx)
	}
}

func (a *App) opCtx() context.Context {
	if a.ctx != nil {
		return a.ctx
	}
	return context.Background()
}
