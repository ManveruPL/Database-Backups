package storage

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ManveruPL/Database-Backups/internal/crypto"
	"github.com/ManveruPL/Database-Backups/internal/models"
)

func openTestStore(t *testing.T, dbPath string) *Store {
	t.Helper()
	key := make([]byte, crypto.KeySize)
	if _, err := rand.Read(key); err != nil {
		t.Fatalf("rand.Read: %v", err)
	}
	vault, err := crypto.NewVaultWithKey(key)
	if err != nil {
		t.Fatalf("NewVaultWithKey: %v", err)
	}
	s, err := Open(dbPath, vault)
	if err != nil {
		t.Fatalf("Open(%q): %v", dbPath, err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func sampleProfile(name string) models.Profile {
	p := models.NewDefaultProfile()
	p.Name = name
	p.DBName = "wp_prod"
	p.DBUser = "wp_user"
	p.SSHHost = "example.com"
	p.SSHUser = "backup"
	p.LocalDest = `D:\Backups`
	return p
}

func TestOpenDiskPathWithSpacesAndWAL(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "folder with spaces")
	dbPath := filepath.Join(dir, "netivo test.db")
	s := openTestStore(t, dbPath)

	var mode string
	if err := s.DB().QueryRow(`PRAGMA journal_mode;`).Scan(&mode); err != nil {
		t.Fatalf("PRAGMA journal_mode: %v", err)
	}
	if !strings.EqualFold(mode, "wal") {
		t.Fatalf("expected WAL journal_mode, got %q", mode)
	}
	var fk int
	if err := s.DB().QueryRow(`PRAGMA foreign_keys;`).Scan(&fk); err != nil {
		t.Fatalf("PRAGMA foreign_keys: %v", err)
	}
	if fk != 1 {
		t.Fatalf("expected foreign_keys=1, got %d", fk)
	}
}

func TestProfileCRUDAndSecretEncryption(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t, ":memory:")

	in := sampleProfile("Site Alpha")
	secrets := models.ProfileSecrets{
		DBPassword:       "super-secret-db-pass!'$",
		SSHPassword:      "super-secret-ssh-pass",
		SSHKeyPassphrase: "key-passphrase",
	}

	created, err := s.CreateProfile(ctx, &in, secrets)
	if err != nil {
		t.Fatalf("CreateProfile: %v", err)
	}
	if created.ID == "" {
		t.Fatal("expected generated UUID id")
	}
	if !created.HasDBPassword || !created.HasSSHPassword || !created.HasSSHKeyPassphrase {
		t.Fatal("expected Has* secret flags to be true")
	}

	// Verify ciphertext at rest does not contain plaintext password.
	var rawBlob []byte
	if err := s.DB().QueryRowContext(ctx, `SELECT db_password_enc FROM profiles WHERE id = ?`, created.ID).Scan(&rawBlob); err != nil {
		t.Fatalf("query raw blob: %v", err)
	}
	if bytes.Contains(rawBlob, []byte(secrets.DBPassword)) {
		t.Fatal("plaintext DB password found in SQLite blob")
	}

	gotSecrets, err := s.GetProfileSecrets(ctx, created.ID)
	if err != nil {
		t.Fatalf("GetProfileSecrets: %v", err)
	}
	if gotSecrets != secrets {
		t.Fatalf("decrypted secrets mismatch: got %+v, want %+v", gotSecrets, secrets)
	}

	// Update metadata with nil SecretUpdates -> preserves existing secrets.
	created.DBHost = "10.0.0.5"
	updated, err := s.UpdateProfile(ctx, created, models.SecretUpdates{})
	if err != nil {
		t.Fatalf("UpdateProfile preserve: %v", err)
	}
	if updated.DBHost != "10.0.0.5" || !updated.HasDBPassword {
		t.Fatalf("unexpected updated profile: %+v", updated)
	}
	afterPreserve, err := s.GetProfileSecrets(ctx, created.ID)
	if err != nil {
		t.Fatalf("GetProfileSecrets after preserve: %v", err)
	}
	if afterPreserve != secrets {
		t.Fatalf("secrets were not preserved: got %+v", afterPreserve)
	}

	// Clear SSHPassword explicitly via empty string pointer.
	empty := ""
	newDB := "rotated-db-pass"
	updated2, err := s.UpdateProfile(ctx, updated, models.SecretUpdates{
		DBPassword:  &newDB,
		SSHPassword: &empty,
	})
	if err != nil {
		t.Fatalf("UpdateProfile rotate/clear: %v", err)
	}
	if !updated2.HasDBPassword || updated2.HasSSHPassword || !updated2.HasSSHKeyPassphrase {
		t.Fatalf("unexpected Has* flags after rotate/clear: %+v", updated2)
	}
	afterRotate, err := s.GetProfileSecrets(ctx, created.ID)
	if err != nil {
		t.Fatalf("GetProfileSecrets after rotate: %v", err)
	}
	if afterRotate.DBPassword != newDB || afterRotate.SSHPassword != "" || afterRotate.SSHKeyPassphrase != secrets.SSHKeyPassphrase {
		t.Fatalf("unexpected secrets after rotate/clear: %+v", afterRotate)
	}

	// Lookup by name and fingerprint update.
	if err := s.UpdateHostKeyFingerprint(ctx, created.ID, "SHA256:abc123"); err != nil {
		t.Fatalf("UpdateHostKeyFingerprint: %v", err)
	}
	byName, err := s.GetProfileByIDOrName(ctx, "Site Alpha")
	if err != nil {
		t.Fatalf("GetProfileByIDOrName: %v", err)
	}
	if byName.SSHHostKeyFingerprint != "SHA256:abc123" {
		t.Fatalf("fingerprint mismatch: %q", byName.SSHHostKeyFingerprint)
	}

	list, err := s.ListProfiles(ctx)
	if err != nil || len(list) != 1 {
		t.Fatalf("ListProfiles: len=%d err=%v", len(list), err)
	}
}

func TestOnDeleteCascadeAndCheckConstraint(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t, ":memory:")

	p := sampleProfile("Cascade Site")
	created, err := s.CreateProfile(ctx, &p, models.ProfileSecrets{})
	if err != nil {
		t.Fatalf("CreateProfile: %v", err)
	}

	run := &models.BackupRun{
		ProfileID:    created.ID,
		Status:       models.RunStatusSuccess,
		Trigger:      models.RunTriggerManual,
		TransferMode: created.TransferMode,
		FilePath:     `D:\Backups\site.sql.gz`,
		BytesWritten: 4096,
		CRCVerified:  true,
		StartedAt:    time.Now().UTC().Format(time.RFC3339),
	}
	if err := s.CreateRun(ctx, run); err != nil {
		t.Fatalf("CreateRun: %v", err)
	}

	if err := s.DeleteProfile(ctx, created.ID); err != nil {
		t.Fatalf("DeleteProfile: %v", err)
	}
	if _, err := s.GetRun(ctx, run.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected backup_run to be deleted via ON DELETE CASCADE, got err=%v", err)
	}

	// CHECK constraint must reject invalid transfer_mode directly in SQLite.
	_, err = s.DB().ExecContext(ctx, `
		INSERT INTO profiles (id, name, db_name, db_user, transfer_mode, local_dest, created_at, updated_at)
		VALUES ('bad-id', 'Bad', 'db', 'user', 'ftp', '/tmp', '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')`)
	if err == nil {
		t.Fatal("expected CHECK constraint error for invalid transfer_mode")
	}
}

func TestRecoverStaleRuns(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t, ":memory:")

	p := sampleProfile("Recovery Site")
	created, err := s.CreateProfile(ctx, &p, models.ProfileSecrets{})
	if err != nil {
		t.Fatalf("CreateProfile: %v", err)
	}

	now := time.Now().UTC().Format(time.RFC3339)
	running := &models.BackupRun{ProfileID: created.ID, Status: models.RunStatusRunning, Trigger: models.RunTriggerCLI, TransferMode: created.TransferMode, StartedAt: now}
	success := &models.BackupRun{ProfileID: created.ID, Status: models.RunStatusSuccess, Trigger: models.RunTriggerManual, TransferMode: created.TransferMode, StartedAt: now, CRCVerified: true}
	if err := s.CreateRun(ctx, running); err != nil {
		t.Fatalf("CreateRun running: %v", err)
	}
	if err := s.CreateRun(ctx, success); err != nil {
		t.Fatalf("CreateRun success: %v", err)
	}

	n, err := s.RecoverStaleRuns(ctx)
	if err != nil {
		t.Fatalf("RecoverStaleRuns: %v", err)
	}
	if n != 1 {
		t.Fatalf("expected 1 recovered run, got %d", n)
	}

	gotRunning, _ := s.GetRun(ctx, running.ID)
	if gotRunning.Status != models.RunStatusFailed || gotRunning.FinishedAt == "" || gotRunning.ErrorMessage == "" {
		t.Fatalf("unexpected recovered run: %+v", gotRunning)
	}
	gotSuccess, _ := s.GetRun(ctx, success.ID)
	if gotSuccess.Status != models.RunStatusSuccess {
		t.Fatalf("expected success run untouched, got %+v", gotSuccess)
	}
}

func TestAppSettingsRoundTrip(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t, ":memory:")

	defaults, err := s.GetAppSettings(ctx)
	if err != nil {
		t.Fatalf("GetAppSettings defaults: %v", err)
	}
	if defaults.MaxConcurrentJobs != 3 || defaults.MinFreeDiskGB != 20 || !defaults.AutoCleanupSweepEnabled || defaults.CleanupCron != "30 4 * * *" {
		t.Fatalf("unexpected defaults: %+v", defaults)
	}

	want := models.AppSettings{
		MaxConcurrentJobs:       5,
		MinFreeDiskGB:           50,
		MysqldumpPath:           `C:\tools\mysqldump.exe`,
		StartMinimized:          true,
		StartOnLogin:            true,
		AutoCleanupSweepEnabled: false,
		CleanupCron:             "15 5 * * *",
	}
	if err := s.SaveAppSettings(ctx, want); err != nil {
		t.Fatalf("SaveAppSettings: %v", err)
	}
	got, err := s.GetAppSettings(ctx)
	if err != nil {
		t.Fatalf("GetAppSettings: %v", err)
	}
	if got != want {
		t.Fatalf("settings mismatch: got %+v, want %+v", got, want)
	}
}

func TestMigrationV2ToV3PreservesRetentionBehavior(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "migrate_v2_v3.db")
	dsn, _, err := buildSQLiteDSN(dbPath)
	if err != nil {
		t.Fatalf("buildSQLiteDSN: %v", err)
	}
	rawDB, err := sql.Open("sqlite", dsn)
	if err != nil {
		t.Fatalf("sql.Open: %v", err)
	}
	if _, err := rawDB.ExecContext(ctx, `CREATE TABLE schema_migrations (version INTEGER PRIMARY KEY, applied_at TEXT NOT NULL)`); err != nil {
		_ = rawDB.Close()
		t.Fatalf("create schema_migrations: %v", err)
	}
	for _, m := range migrations[:2] {
		if _, err := rawDB.ExecContext(ctx, m.sql); err != nil {
			_ = rawDB.Close()
			t.Fatalf("apply v%d: %v", m.version, err)
		}
		if _, err := rawDB.ExecContext(ctx, `INSERT INTO schema_migrations (version, applied_at) VALUES (?, '2026-01-01T00:00:00Z')`, m.version); err != nil {
			_ = rawDB.Close()
			t.Fatalf("record v%d: %v", m.version, err)
		}
	}
	// Insert one profile with retention_count=14 and one with retention_count=0 (keep all).
	if _, err := rawDB.ExecContext(ctx, `
		INSERT INTO profiles (id, name, db_name, db_user, transfer_mode, local_dest, retention_count, created_at, updated_at)
		VALUES
		  ('p-14', 'Keep 14', 'db1', 'u1', 'direct', '/tmp/1', 14, '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z'),
		  ('p-0',  'Keep All', 'db2', 'u2', 'direct', '/tmp/2', 0,  '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')`); err != nil {
		_ = rawDB.Close()
		t.Fatalf("seed v2 profiles: %v", err)
	}
	if err := rawDB.Close(); err != nil {
		t.Fatalf("close rawDB: %v", err)
	}

	key := make([]byte, crypto.KeySize)
	_, _ = rand.Read(key)
	vault, err := crypto.NewVaultWithKey(key)
	if err != nil {
		t.Fatalf("NewVaultWithKey: %v", err)
	}
	store, err := Open(dbPath, vault)
	if err != nil {
		t.Fatalf("Open migrated DB: %v", err)
	}
	defer func() { _ = store.Close() }()

	p14, err := store.GetProfile(ctx, "p-14")
	if err != nil {
		t.Fatalf("GetProfile p-14: %v", err)
	}
	if !p14.AutoCleanup || p14.RetentionMode != models.RetentionModeCount || p14.RetentionCount != 14 || p14.RetentionDays != 30 || p14.RetentionMinKeep != 1 {
		t.Fatalf("unexpected migrated p-14: %+v", p14)
	}
	p0, err := store.GetProfile(ctx, "p-0")
	if err != nil {
		t.Fatalf("GetProfile p-0: %v", err)
	}
	if p0.AutoCleanup || p0.RetentionMode != models.RetentionModeCount || p0.RetentionCount != 0 || p0.RetentionDays != 30 || p0.RetentionMinKeep != 1 {
		t.Fatalf("unexpected migrated p-0: %+v", p0)
	}

	// Verify pruned_reason column works on backup_runs.
	run := &models.BackupRun{
		ProfileID:    p14.ID,
		Status:       models.RunStatusSuccess,
		Trigger:      models.RunTriggerManual,
		TransferMode: models.TransferModeDirect,
		StartedAt:    "2026-01-01T00:00:00Z",
		CRCVerified:  true,
	}
	if err := store.CreateRun(ctx, run); err != nil {
		t.Fatalf("CreateRun: %v", err)
	}
	if err := store.MarkRunPruned(ctx, run.ID, "2026-02-01T00:00:00Z", models.PrunedReasonAge); err != nil {
		t.Fatalf("MarkRunPruned: %v", err)
	}
	gotRun, err := store.GetRun(ctx, run.ID)
	if err != nil || gotRun.PrunedReason != models.PrunedReasonAge || gotRun.PrunedAt != "2026-02-01T00:00:00Z" {
		t.Fatalf("unexpected run after MarkRunPruned: %+v err=%v", gotRun, err)
	}
}

func TestRetentionFieldsCRUDAndValidation(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t, ":memory:")

	// NewDefaultProfile defaults to days / 30 / minKeep 1 / autoCleanup true.
	p := sampleProfile("Retention Site")
	if !p.AutoCleanup || p.RetentionMode != models.RetentionModeDays || p.RetentionDays != 30 || p.RetentionCount != 0 || p.RetentionMinKeep != 1 {
		t.Fatalf("unexpected NewDefaultProfile retention defaults: %+v", p)
	}
	created, err := s.CreateProfile(ctx, &p, models.ProfileSecrets{})
	if err != nil {
		t.Fatalf("CreateProfile: %v", err)
	}
	if !created.AutoCleanup || created.RetentionMode != models.RetentionModeDays || created.RetentionDays != 30 || created.RetentionMinKeep != 1 {
		t.Fatalf("unexpected persisted defaults: %+v", created)
	}

	// Update to GFS mode and verify round-trip.
	created.RetentionMode = models.RetentionModeGFS
	created.RetentionGFS = &models.RetentionGFS{Daily: 7, Weekly: 4, Monthly: 6}
	created.RetentionMinKeep = 2
	updated, err := s.UpdateProfile(ctx, created, models.SecretUpdates{})
	if err != nil {
		t.Fatalf("UpdateProfile GFS: %v", err)
	}
	reloaded, err := s.GetProfile(ctx, updated.ID)
	if err != nil {
		t.Fatalf("GetProfile GFS: %v", err)
	}
	if reloaded.RetentionGFS == nil || *reloaded.RetentionGFS != (models.RetentionGFS{Daily: 7, Weekly: 4, Monthly: 6}) || reloaded.RetentionMinKeep != 2 {
		t.Fatalf("GFS round-trip mismatch: %+v", reloaded)
	}

	// Validation rejects invalid modes, negative values, and nil GFS in gfs mode.
	badCases := []func(*models.Profile){
		func(x *models.Profile) { x.RetentionMode = "invalid" },
		func(x *models.Profile) { x.RetentionDays = -1 },
		func(x *models.Profile) { x.RetentionCount = -1 },
		func(x *models.Profile) { x.RetentionMinKeep = -1 },
		func(x *models.Profile) { x.RetentionMode = models.RetentionModeGFS; x.RetentionGFS = nil },
		func(x *models.Profile) { x.RetentionMode = models.RetentionModeGFS; x.RetentionGFS = &models.RetentionGFS{Daily: -1} },
	}
	for i, mutate := range badCases {
		cp := *reloaded
		mutate(&cp)
		if _, err := s.UpdateProfile(ctx, &cp, models.SecretUpdates{}); err == nil {
			t.Errorf("case %d: expected validation error", i)
		}
	}
}

func TestSizeWarnPercentAndWarningMessage(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t, ":memory:")

	p := sampleProfile("Anomaly Site")
	if p.SizeChangeWarnPercent != 20 {
		t.Fatalf("expected default SizeChangeWarnPercent=20, got %d", p.SizeChangeWarnPercent)
	}
	created, err := s.CreateProfile(ctx, &p, models.ProfileSecrets{})
	if err != nil {
		t.Fatalf("CreateProfile: %v", err)
	}
	if created.SizeChangeWarnPercent != 20 {
		t.Fatalf("expected persisted 20, got %d", created.SizeChangeWarnPercent)
	}

	// Explicit 0 disables size anomaly warning without falling back to 20.
	created.SizeChangeWarnPercent = 0
	updated, err := s.UpdateProfile(ctx, created, models.SecretUpdates{})
	if err != nil {
		t.Fatalf("UpdateProfile 0: %v", err)
	}
	if updated.SizeChangeWarnPercent != 0 {
		t.Fatalf("expected explicit 0 preserved, got %d", updated.SizeChangeWarnPercent)
	}

	// Out-of-range thresholds must be rejected.
	for _, bad := range []int{-1, 1001} {
		updated.SizeChangeWarnPercent = bad
		if _, err := s.UpdateProfile(ctx, updated, models.SecretUpdates{}); err == nil {
			t.Fatalf("expected validation error for SizeChangeWarnPercent=%d", bad)
		}
	}

	base := time.Date(2026, 12, 20, 3, 0, 0, 0, time.UTC)
	r1 := &models.BackupRun{
		ProfileID: created.ID, Status: models.RunStatusSuccess, Trigger: models.RunTriggerManual,
		TransferMode: created.TransferMode, BytesWritten: 1000, CRCVerified: true,
		StartedAt: base.Format(time.RFC3339), PrunedAt: base.Add(time.Hour).Format(time.RFC3339),
	}
	r2 := &models.BackupRun{
		ProfileID: created.ID, Status: models.RunStatusSuccess, Trigger: models.RunTriggerManual,
		TransferMode: created.TransferMode, BytesWritten: 2000, CRCVerified: true,
		WarningMessage: "Backup size grew by 100.0%", StartedAt: base.Add(24 * time.Hour).Format(time.RFC3339),
	}
	_ = s.CreateRun(ctx, r1)
	_ = s.CreateRun(ctx, r2)

	gotR2, err := s.GetRun(ctx, r2.ID)
	if err != nil || gotR2.WarningMessage != "Backup size grew by 100.0%" {
		t.Fatalf("unexpected WarningMessage: %+v err=%v", gotR2, err)
	}

	// Includes pruned r1 and excludes r2 when excludeRunID=r2.ID.
	prev, err := s.ListRecentSuccessfulRuns(ctx, created.ID, r2.ID, 5)
	if err != nil || len(prev) != 1 || prev[0].ID != r1.ID {
		t.Fatalf("expected only r1 in baseline runs, got %+v err=%v", prev, err)
	}
}
