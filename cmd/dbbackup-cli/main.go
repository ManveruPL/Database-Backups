package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"

	"github.com/ManveruPL/Database-Backups/internal/backup"
	"github.com/ManveruPL/Database-Backups/internal/crypto"
	"github.com/ManveruPL/Database-Backups/internal/models"
	"github.com/ManveruPL/Database-Backups/internal/notify"
	"github.com/ManveruPL/Database-Backups/internal/retention"
	"github.com/ManveruPL/Database-Backups/internal/scheduler"
	"github.com/ManveruPL/Database-Backups/internal/storage"
	"github.com/ManveruPL/Database-Backups/internal/version"
)

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	globalFlags := flag.NewFlagSet("dbbackup-cli", flag.ContinueOnError)
	globalFlags.SetOutput(os.Stderr)
	dbPathFlag := globalFlags.String("db", "", "Path to SQLite database file (defaults to OS app data location)")
	if err := globalFlags.Parse(args); err != nil {
		return 2
	}

	rest := globalFlags.Args()
	if len(rest) == 0 || rest[0] == "help" || rest[0] == "-h" || rest[0] == "--help" {
		printUsage()
		if len(rest) == 0 {
			return 2
		}
		return 0
	}
	if rest[0] == "version" || rest[0] == "-v" || rest[0] == "--version" {
		fmt.Println(version.String())
		return 0
	}

	cmd := rest[0]
	cmdArgs := rest[1:]

	if cmd == "vault" {
		return cmdVault(cmdArgs)
	}

	store, err := openStore(*dbPathFlag)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return 1
	}
	defer store.Close()

	eng := backup.NewEngine(store)

	switch cmd {
	case "list":
		return cmdList(ctx, store)
	case "test":
		return cmdTest(ctx, store, eng, cmdArgs)
	case "run":
		return cmdRun(ctx, store, eng, cmdArgs)
	case "prune":
		return cmdPrune(ctx, store, cmdArgs)
	case "profile":
		return cmdProfile(ctx, store, cmdArgs)
	case "history":
		return cmdHistory(ctx, store, cmdArgs)
	case "daemon":
		return cmdDaemon(ctx, store, eng, cmdArgs)
	case "notify":
		return cmdNotify(ctx, store, cmdArgs)
	default:
		fmt.Fprintf(os.Stderr, "unknown command: %s\n\n", cmd)
		printUsage()
		return 2
	}
}

func openStore(dbPath string) (*storage.Store, error) {
	if dbPath == "" {
		var err error
		dbPath, err = storage.DefaultDBPath()
		if err != nil {
			return nil, err
		}
	}
	saltPath := storage.DefaultSaltPath(dbPath)
	vault, err := crypto.OpenDefaultVault(saltPath)
	if err != nil {
		return nil, err
	}
	return storage.Open(dbPath, vault)
}

func printUsage() {
	fmt.Fprintln(os.Stderr, `Database Backups CLI

Usage:
  dbbackup-cli [--db <path>] <command> [options]

Commands:
  list                          List all configured backup profiles
  test <profile>                Run categorized connection tests for a profile (ID or name)
  run <profile> | --all         Execute backup for a profile (or all enabled profiles)
  prune [--profile P] [--dry-run] Preview or delete expired backups by retention policy
  profile add [flags]           Add a new backup profile
  profile delete <profile>      Delete a backup profile (ID or name)
  history [profile] [--limit N] Show recent backup run history
  daemon [flags]                Run headless cron scheduler daemon
  notify test [--channel ...]   Send a test alert to configured notification channel(s)
  vault init [--dir] [--mode]   Initialize shared service vault key, marker, and database
  version                       Show version and build metadata
  help                          Show this help message`)
}

func cmdVault(args []string) int {
	if len(args) == 0 || args[0] != "init" {
		fmt.Fprintln(os.Stderr, "usage: dbbackup-cli vault init [--dir <path>] [--mode 0660]")
		return 2
	}
	fs := flag.NewFlagSet("vault init", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	dir := fs.String("dir", storage.SystemDataDir(), "Directory for shared vault.key, .service-mode, and backups.db")
	modeStr := fs.String("mode", "0660", "Octal file permissions for vault.key")
	if err := fs.Parse(args[1:]); err != nil {
		return 2
	}
	if strings.TrimSpace(*dir) == "" {
		fmt.Fprintln(os.Stderr, "error: --dir cannot be empty")
		return 2
	}
	modeVal, err := strconv.ParseUint(*modeStr, 8, 32)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: invalid --mode %q (expected octal, e.g. 0660): %v\n", *modeStr, err)
		return 2
	}

	if err := os.MkdirAll(*dir, 0o750); err != nil {
		fmt.Fprintf(os.Stderr, "error: create directory %s: %v\n", *dir, err)
		return 1
	}

	keyPath := filepath.Join(*dir, crypto.KeyFileName)
	created, err := crypto.InitKeyFile(keyPath, os.FileMode(modeVal))
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return 1
	}

	markerPath := filepath.Join(*dir, storage.ServiceModeMarker)
	if _, statErr := os.Stat(markerPath); os.IsNotExist(statErr) {
		if err := os.WriteFile(markerPath, []byte("service\n"), 0o644); err != nil {
			fmt.Fprintf(os.Stderr, "error: write marker file %s: %v\n", markerPath, err)
			return 1
		}
	}

	vault, err := crypto.OpenVaultWithKeyFile(keyPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return 1
	}
	dbPath := filepath.Join(*dir, "backups.db")
	store, err := storage.Open(dbPath, vault)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: initialize database %s: %v\n", dbPath, err)
		return 1
	}
	_ = store.Close()

	if created {
		fmt.Printf("Initialized shared vault key at %s and database at %s\n", keyPath, dbPath)
	} else {
		fmt.Printf("Verified existing shared vault key at %s and database at %s\n", keyPath, dbPath)
	}
	return 0
}

func cmdList(ctx context.Context, store *storage.Store) int {
	profiles, err := store.ListProfiles(ctx)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return 1
	}
	if len(profiles) == 0 {
		fmt.Println("No profiles configured.")
		return 0
	}

	tw := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "ID\tNAME\tMODE\tDATABASE\tENABLED\tDESTINATION")
	for _, p := range profiles {
		target := fmt.Sprintf("%s@%s:%d/%s", p.DBUser, p.DBHost, p.DBPort, p.DBName)
		enabled := "yes"
		if !p.Enabled {
			enabled = "no"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\n", p.ID, p.Name, p.TransferMode, target, enabled, p.LocalDest)
	}
	_ = tw.Flush()
	return 0
}

func cmdTest(ctx context.Context, store *storage.Store, eng *backup.Engine, args []string) int {
	if len(args) != 1 {
		fmt.Fprintln(os.Stderr, "usage: dbbackup-cli test <profile-id-or-name>")
		return 2
	}
	p, err := store.GetProfileByIDOrName(ctx, args[0])
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: profile %q: %v\n", args[0], err)
		return 1
	}

	res, err := eng.TestProfile(ctx, p.ID)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return 1
	}

	fmt.Printf("Connection test for %q (%s):\n", p.Name, p.TransferMode)
	for _, step := range res.Steps {
		status := "PASS"
		if !step.Passed {
			status = "FAIL"
		}
		fmt.Printf("  [%s] %s: %s\n", status, step.Name, step.Message)
		if step.Warning != "" {
			fmt.Printf("  [WARN] %s: %s\n", step.Name, step.Warning)
		}
	}
	if res.HostKeyFP != "" {
		fmt.Printf("  Host Key FP: %s\n", res.HostKeyFP)
	}
	if res.Success {
		return 0
	}
	return 1
}

func cmdRun(ctx context.Context, store *storage.Store, eng *backup.Engine, args []string) int {
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	all := fs.Bool("all", false, "Run all enabled profiles sequentially")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	var targets []models.Profile
	if *all {
		profiles, err := store.ListProfiles(ctx)
		if err != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			return 1
		}
		for _, p := range profiles {
			if p.Enabled {
				targets = append(targets, p)
			}
		}
		if len(targets) == 0 {
			fmt.Println("No enabled profiles to run.")
			return 0
		}
	} else {
		if fs.NArg() != 1 {
			fmt.Fprintln(os.Stderr, "usage: dbbackup-cli run <profile-id-or-name> | --all")
			return 2
		}
		p, err := store.GetProfileByIDOrName(ctx, fs.Arg(0))
		if err != nil {
			fmt.Fprintf(os.Stderr, "error: profile %q: %v\n", fs.Arg(0), err)
			return 1
		}
		targets = []models.Profile{*p}
	}

	exitCode := 0
	for _, p := range targets {
		fmt.Printf("Running backup for %q (%s)...\n", p.Name, p.TransferMode)
		lastStage := ""
		runRes, err := eng.RunBackup(ctx, p.ID, models.RunTriggerCLI, func(ev models.ProgressEvent) {
			if ev.Stage != lastStage {
				fmt.Printf("  [%s] %s\n", ev.Stage, ev.Message)
				lastStage = ev.Stage
				return
			}
			if ev.BytesWritten > 0 {
				if ev.TotalBytes > 0 {
					pct := float64(ev.BytesWritten) * 100 / float64(ev.TotalBytes)
					fmt.Printf("  [%s] %s / %s (%.1f%%, %s/s)\n",
						ev.Stage, formatBytes(ev.BytesWritten), formatBytes(ev.TotalBytes), pct, formatBytes(int64(ev.BytesPerSecond)))
				} else {
					fmt.Printf("  [%s] %s (%s/s)\n",
						ev.Stage, formatBytes(ev.BytesWritten), formatBytes(int64(ev.BytesPerSecond)))
				}
			}
		})
		if err != nil {
			status := "FAILED"
			if runRes != nil && runRes.Status == models.RunStatusCancelled {
				status = "CANCELLED"
			}
			fmt.Fprintf(os.Stderr, "  [%s] %s: %v\n", status, p.Name, err)
			exitCode = 1
			continue
		}
		fmt.Printf("  [OK] %s\n       Size: %s | Duration: %s | CRC/Trailer Verified: %v\n",
			runRes.FilePath,
			formatBytes(runRes.BytesWritten),
			(time.Duration(runRes.DurationMs) * time.Millisecond).Round(time.Millisecond),
			runRes.CRCVerified,
		)
		if runRes.WarningMessage != "" {
			fmt.Printf("  [WARN] %s\n", runRes.WarningMessage)
		}
	}
	return exitCode
}

func cmdProfile(ctx context.Context, store *storage.Store, args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "usage: dbbackup-cli profile <add|delete> ...")
		return 2
	}
	switch args[0] {
	case "add":
		return cmdProfileAdd(ctx, store, args[1:])
	case "delete":
		if len(args) != 2 {
			fmt.Fprintln(os.Stderr, "usage: dbbackup-cli profile delete <profile-id-or-name>")
			return 2
		}
		p, err := store.GetProfileByIDOrName(ctx, args[1])
		if err != nil {
			fmt.Fprintf(os.Stderr, "error: profile %q: %v\n", args[1], err)
			return 1
		}
		if err := store.DeleteProfile(ctx, p.ID); err != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			return 1
		}
		fmt.Printf("Deleted profile %q (%s)\n", p.Name, p.ID)
		return 0
	default:
		fmt.Fprintf(os.Stderr, "unknown profile subcommand: %s\n", args[0])
		return 2
	}
}

func cmdProfileAdd(ctx context.Context, store *storage.Store, args []string) int {
	def := models.NewDefaultProfile()
	fs := flag.NewFlagSet("profile add", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)

	name := fs.String("name", "", "Profile display name (required)")
	mode := fs.String("mode", def.TransferMode, "Transfer mode: ssh_stream, ssh_sftp, direct")
	dbHost := fs.String("db-host", def.DBHost, "Database host")
	dbPort := fs.Int("db-port", def.DBPort, "Database port")
	dbName := fs.String("db-name", "", "Database name (required)")
	dbUser := fs.String("db-user", "", "Database username (required)")
	dbPass := fs.String("db-pass", "", "Database password")
	sshHost := fs.String("ssh-host", "", "SSH host")
	sshPort := fs.Int("ssh-port", def.SSHPort, "SSH port")
	sshUser := fs.String("ssh-user", "", "SSH username")
	sshAuth := fs.String("ssh-auth", def.SSHAuthType, "SSH auth type: password or key")
	sshPass := fs.String("ssh-pass", "", "SSH password")
	sshKey := fs.String("ssh-key", "", "Path to SSH private key")
	sshKeyPass := fs.String("ssh-key-pass", "", "SSH private key passphrase")
	sshRemoteTmp := fs.String("ssh-remote-tmp", "", "Optional remote temp directory for ssh_sftp")
	dest := fs.String("dest", "", "Local destination directory (required)")
	gzipLevel := fs.Int("gzip-level", def.GzipLevel, "Gzip compression level (1-9)")
	routines := fs.Bool("routines", def.DumpRoutines, "Include --routines")
	triggers := fs.Bool("triggers", def.DumpTriggers, "Include --triggers")
	events := fs.Bool("events", def.DumpEvents, "Include --events")
	cronExpr := fs.String("cron", "", "Optional cron schedule expression")
	runMissed := fs.Bool("run-missed", def.RunMissedOnStartup, "Run overdue scheduled backup on startup/wake")
	autoCleanup := fs.Bool("auto-cleanup", def.AutoCleanup, "Enable automatic retention cleanup")
	retentionMode := fs.String("retention-mode", def.RetentionMode, "Retention mode: days, count, both, or gfs")
	retentionDays := fs.Int("retention-days", def.RetentionDays, "Keep backups up to N days old (0 = unlimited)")
	retentionCount := fs.Int("retention-count", def.RetentionCount, "Keep last N verified backups (0 = unlimited)")
	retentionMinKeep := fs.Int("retention-min-keep", def.RetentionMinKeep, "Minimum verified backups to always keep")
	retentionGFSStr := fs.String("retention-gfs", "", "GFS tiers as daily,weekly,monthly (e.g. 7,4,6)")
	retentionLegacy := fs.Int("retention", def.RetentionCount, "Legacy alias: sets retention-mode=count and retention-count=N")
	sizeWarnPct := fs.Int("size-warn-pct", def.SizeChangeWarnPercent, "Warn on ±% size change vs recent backups (0 = disabled)")
	timeout := fs.Int("timeout", def.TimeoutSeconds, "Backup timeout in seconds")

	if err := fs.Parse(args); err != nil {
		return 2
	}
	if err := scheduler.ValidateCronExpr(*cronExpr); err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return 1
	}

	explicit := map[string]bool{}
	fs.Visit(func(f *flag.Flag) {
		explicit[f.Name] = true
	})

	p := def
	p.Name = *name
	p.TransferMode = strings.TrimSpace(*mode)
	p.DBHost = *dbHost
	p.DBPort = *dbPort
	p.DBName = *dbName
	p.DBUser = *dbUser
	p.SSHHost = *sshHost
	p.SSHPort = *sshPort
	p.SSHUser = *sshUser
	p.SSHAuthType = strings.TrimSpace(*sshAuth)
	p.SSHKeyPath = *sshKey
	p.SSHRemoteTmp = *sshRemoteTmp
	p.LocalDest = *dest
	p.GzipLevel = *gzipLevel
	p.DumpRoutines = *routines
	p.DumpTriggers = *triggers
	p.DumpEvents = *events
	p.CronExpr = *cronExpr
	p.RunMissedOnStartup = *runMissed
	p.AutoCleanup = *autoCleanup
	p.RetentionMode = strings.TrimSpace(*retentionMode)
	p.RetentionDays = *retentionDays
	p.RetentionCount = *retentionCount
	p.RetentionMinKeep = *retentionMinKeep
	if explicit["retention"] {
		if !explicit["retention-mode"] {
			p.RetentionMode = models.RetentionModeCount
		}
		if !explicit["retention-count"] {
			p.RetentionCount = *retentionLegacy
		}
		if *retentionLegacy == 0 && !explicit["auto-cleanup"] {
			p.AutoCleanup = false
		}
	}
	if strings.TrimSpace(*retentionGFSStr) != "" {
		gfs, gErr := parseRetentionGFS(*retentionGFSStr)
		if gErr != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", gErr)
			return 2
		}
		p.RetentionGFS = gfs
	}
	p.SizeChangeWarnPercent = *sizeWarnPct
	p.TimeoutSeconds = *timeout

	secrets := models.ProfileSecrets{
		DBPassword:       *dbPass,
		SSHPassword:      *sshPass,
		SSHKeyPassphrase: *sshKeyPass,
	}

	created, err := store.CreateProfile(ctx, &p, secrets)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return 1
	}
	fmt.Printf("Created profile %q (id=%s, mode=%s)\n", created.Name, created.ID, created.TransferMode)
	return 0
}

func cmdHistory(ctx context.Context, store *storage.Store, args []string) int {
	fs := flag.NewFlagSet("history", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	limit := fs.Int("limit", 20, "Maximum number of runs to display")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	var runs []models.BackupRun
	var err error
	if fs.NArg() >= 1 {
		p, pErr := store.GetProfileByIDOrName(ctx, fs.Arg(0))
		if pErr != nil {
			fmt.Fprintf(os.Stderr, "error: profile %q: %v\n", fs.Arg(0), pErr)
			return 1
		}
		runs, err = store.ListRunsByProfile(ctx, p.ID, *limit)
	} else {
		runs, err = store.ListRecentRuns(ctx, *limit)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return 1
	}
	if len(runs) == 0 {
		fmt.Println("No backup runs recorded.")
		return 0
	}

	tw := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "STARTED\tPROFILE\tSTATUS\tTRIGGER\tMODE\tSIZE\tCRC\tDURATION\tNOTES")
	for _, r := range runs {
		crc := "no"
		if r.CRCVerified {
			crc = "yes"
		}
		notes := r.ErrorMessage
		if notes == "" && r.WarningMessage != "" {
			notes = "[WARN] " + r.WarningMessage
		}
		if len(notes) > 60 {
			notes = notes[:57] + "..."
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n",
			r.StartedAt, r.ProfileID, r.Status, r.Trigger, r.TransferMode,
			formatBytes(r.BytesWritten), crc,
			(time.Duration(r.DurationMs) * time.Millisecond).Round(time.Millisecond),
			notes,
		)
	}
	_ = tw.Flush()
	return 0
}

func cmdDaemon(ctx context.Context, store *storage.Store, eng *backup.Engine, args []string) int {
	fs := flag.NewFlagSet("daemon", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	noCatchUp := fs.Bool("no-catchup", false, "Skip running overdue scheduled backups on startup")
	reloadInterval := fs.Duration("reload-interval", 60*time.Second, "Interval for reloading schedules/settings from SQLite (0 disables)")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	logMsg := func(format string, a ...any) {
		fmt.Printf("[%s] "+format+"\n", append([]any{time.Now().Format(time.RFC3339)}, a...)...)
	}

	cb := scheduler.Callbacks{
		OnProgress: func(ev models.ProgressEvent) {
			if ev.Message != "" {
				logMsg("profile=%s stage=%s %s", ev.ProfileID, ev.Stage, ev.Message)
			}
		},
		OnCompleted: func(profileID string, runRes *models.BackupRun, err error) {
			if err != nil {
				logMsg("profile=%s FAILED: %v", profileID, err)
				return
			}
			if runRes != nil {
				logMsg("profile=%s OK file=%s size=%s crc=%v duration=%s",
					profileID, runRes.FilePath, formatBytes(runRes.BytesWritten), runRes.CRCVerified,
					(time.Duration(runRes.DurationMs) * time.Millisecond).Round(time.Millisecond))
			}
		},
		OnCleanupCompleted: func(summary *models.PruneSummary, err error) {
			if err != nil {
				logMsg("cleanup sweep FAILED: %v", err)
				return
			}
			if summary != nil {
				logMsg("cleanup sweep OK deleted=%d missing=%d reclaimed=%s",
					summary.TotalDeleted, summary.TotalMissing, formatBytes(summary.TotalReclaimedBytes))
			}
		},
	}

	sched := scheduler.New(store, eng, cb, scheduler.WithProfileLocker(func(profileID string) (func(), bool) {
		lock, err := backup.TryAcquireProfileLock(store.LockDir(), profileID)
		if err != nil {
			return nil, false
		}
		return func() { _ = lock.Release() }, true
	}))
	if err := sched.Start(ctx, !*noCatchUp); err != nil {
		fmt.Fprintf(os.Stderr, "error: start scheduler: %v\n", err)
		return 1
	}

	nextRuns := sched.NextRunMap()
	logMsg("Database Backups daemon started (%d scheduled profile(s); reload=%s)", len(nextRuns), reloadInterval.String())
	if profiles, err := store.ListProfiles(ctx); err == nil {
		for _, p := range profiles {
			if nr, ok := nextRuns[p.ID]; ok {
				logMsg("  scheduled %q (%s) next=%s", p.Name, p.CronExpr, nr.Format(time.RFC3339))
			}
		}
	}

	var reloadCh <-chan time.Time
	if *reloadInterval > 0 {
		ticker := time.NewTicker(*reloadInterval)
		defer ticker.Stop()
		reloadCh = ticker.C
	}

	for {
		select {
		case <-ctx.Done():
			logMsg("Shutdown signal received; stopping scheduler...")
			sched.Stop()
			logMsg("Scheduler stopped.")
			return 0
		case <-reloadCh:
			if err := sched.Reload(ctx); err != nil {
				logMsg("WARN reload failed: %v", err)
			}
		}
	}
}

func cmdNotify(ctx context.Context, store *storage.Store, args []string) int {
	if len(args) == 0 || args[0] != "test" {
		fmt.Fprintln(os.Stderr, "usage: dbbackup-cli notify test [--channel all|smtp|google_chat|slack]")
		return 2
	}
	fs := flag.NewFlagSet("notify test", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	channel := fs.String("channel", "all", "Channel to test: all, smtp, google_chat, or slack")
	if err := fs.Parse(args[1:]); err != nil {
		return 2
	}

	cfg, err := store.GetNotificationSettings(ctx)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return 1
	}
	sec, err := store.GetNotificationSecrets(ctx)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return 1
	}
	results := notify.NewDispatcher(store).SendTest(ctx, cfg, sec, *channel)
	if len(results) == 0 {
		fmt.Println("No matching notification channels are enabled.")
		return 1
	}
	exitCode := 0
	for _, r := range results {
		status := "PASS"
		if !r.Success {
			status = "FAIL"
			exitCode = 1
		}
		fmt.Printf("  [%s] %s: %s\n", status, r.Channel, r.Message)
	}
	return exitCode
}

func cmdPrune(ctx context.Context, store *storage.Store, args []string) int {
	fs := flag.NewFlagSet("prune", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	profileKey := fs.String("profile", "", "Optional profile ID or name to prune (default: all profiles)")
	dryRun := fs.Bool("dry-run", false, "Preview candidate removals without deleting files or updating SQLite")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	opts := retention.PruneOptions{
		DryRun:               *dryRun,
		RequireLatestSuccess: false,
		Now:                  time.Now(),
		TryLock: func(profileID string) (func(), bool) {
			lock, err := backup.TryAcquireProfileLock(store.LockDir(), profileID)
			if err != nil {
				return nil, false
			}
			return func() { _ = lock.Release() }, true
		},
	}

	var summary *models.PruneSummary
	if strings.TrimSpace(*profileKey) != "" {
		p, err := store.GetProfileByIDOrName(ctx, strings.TrimSpace(*profileKey))
		if err != nil {
			fmt.Fprintf(os.Stderr, "error: profile %q: %v\n", *profileKey, err)
			return 1
		}
		ps, err := retention.PruneProfile(ctx, store, *p, opts)
		if err != nil {
			ps.Errors = append(ps.Errors, err.Error())
		}
		summary = &models.PruneSummary{
			DryRun:              *dryRun,
			Profiles:            []models.PruneProfileSummary{ps},
			TotalDeleted:        ps.DeletedCount,
			TotalMissing:        ps.MissingCount,
			TotalReclaimedBytes: ps.ReclaimedBytes,
			CompletedAt:         opts.Now.UTC().Format(time.RFC3339),
		}
	} else {
		var err error
		summary, err = retention.PruneAllProfiles(ctx, store, opts)
		if err != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			return 1
		}
	}

	var candidates []models.PruneCandidate
	hasErrors := false
	for _, ps := range summary.Profiles {
		if ps.Skipped {
			fmt.Printf("Skipped %q: %s\n", ps.ProfileName, ps.SkipReason)
		}
		for _, errMsg := range ps.Errors {
			hasErrors = true
			fmt.Fprintf(os.Stderr, "error [%s]: %s\n", ps.ProfileName, errMsg)
		}
		candidates = append(candidates, ps.Candidates...)
	}

	if len(candidates) > 0 {
		tw := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
		fmt.Fprintln(tw, "PROFILE\tSTARTED\tSIZE\tREASON\tFILE")
		for _, c := range candidates {
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n",
				c.ProfileName, c.StartedAt, formatBytes(c.BytesWritten), c.Reason, c.FilePath)
		}
		_ = tw.Flush()
	}

	if *dryRun {
		fmt.Printf("Dry-run: %d candidate(s), %d missing on disk, %s reclaimable\n",
			len(candidates), summary.TotalMissing, formatBytes(summary.TotalReclaimedBytes))
	} else {
		fmt.Printf("Cleanup complete: %d deleted, %d missing on disk, %s reclaimed\n",
			summary.TotalDeleted, summary.TotalMissing, formatBytes(summary.TotalReclaimedBytes))
	}

	if hasErrors {
		return 1
	}
	return 0
}

func parseRetentionGFS(raw string) (*models.RetentionGFS, error) {
	parts := strings.Split(strings.TrimSpace(raw), ",")
	if len(parts) != 3 {
		return nil, fmt.Errorf("invalid --retention-gfs %q (expected daily,weekly,monthly e.g. 7,4,6)", raw)
	}
	vals := make([]int, 3)
	for i, part := range parts {
		n, err := strconv.Atoi(strings.TrimSpace(part))
		if err != nil || n < 0 {
			return nil, fmt.Errorf("invalid --retention-gfs value %q (expected non-negative integers)", part)
		}
		vals[i] = n
	}
	return &models.RetentionGFS{
		Daily:   vals[0],
		Weekly:  vals[1],
		Monthly: vals[2],
	}, nil
}

func formatBytes(b int64) string {
	const unit = 1024
	if b < unit {
		return fmt.Sprintf("%d B", b)
	}
	div, exp := int64(unit), 0
	for n := b / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(b)/float64(div), "KMGTPE"[exp])
}
