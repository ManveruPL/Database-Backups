package restore

import (
	"context"
	"crypto/rand"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ManveruPL/Database-Backups/internal/backup"
	"github.com/ManveruPL/Database-Backups/internal/crypto"
	"github.com/ManveruPL/Database-Backups/internal/models"
	"github.com/ManveruPL/Database-Backups/internal/storage"
)

// TestMain intercepts GO_WANT_MYSQL_HELPER=1 to emulate the local mysql CLI in unit tests.
func TestMain(m *testing.M) {
	if os.Getenv("GO_WANT_MYSQL_HELPER") == "1" {
		for _, arg := range os.Args[1:] {
			if pw := os.Getenv("MYSQL_PWD"); pw != "" && strings.Contains(arg, pw) {
				fmt.Fprintln(os.Stderr, "password leaked in argv!")
				os.Exit(99)
			}
		}
		if len(os.Args) > 1 && os.Args[1] == "--version" {
			fmt.Println("mysql  Ver 8.0.36 for Win64 on x86_64")
			os.Exit(0)
		}
		stdinBytes, _ := io.ReadAll(os.Stdin)
		stmt := string(stdinBytes)
		if outFile := os.Getenv("HELPER_CAPTURE_FILE"); outFile != "" && !strings.Contains(stmt, "information_schema") && !strings.Contains(stmt, "SELECT VERSION()") {
			_ = os.WriteFile(outFile, stdinBytes, 0o600)
		}
		switch {
		case strings.Contains(stmt, "SELECT VERSION()"):
			fmt.Println("8.0.36")
		case strings.Contains(stmt, "information_schema.SCHEMATA"):
			fmt.Println("1")
		case strings.Contains(stmt, "SELECT COUNT(*) FROM information_schema.TABLES"):
			fmt.Println("2")
		case strings.Contains(stmt, "SELECT TABLE_TYPE, TABLE_NAME"):
			// empty
		}
		if os.Getenv("HELPER_MYSQL_FAIL") == "1" {
			fmt.Fprintln(os.Stderr, "simulated mysql failure")
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func newTestEngines(t *testing.T) (*Engine, *backup.Engine, *storage.Store) {
	t.Helper()
	key := make([]byte, crypto.KeySize)
	if _, err := rand.Read(key); err != nil {
		t.Fatalf("rand.Read: %v", err)
	}
	vault, err := crypto.NewVaultWithKey(key)
	if err != nil {
		t.Fatalf("NewVaultWithKey: %v", err)
	}
	store, err := storage.Open(":memory:", vault)
	if err != nil {
		t.Fatalf("storage.Open: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	bEng := backup.NewEngine(store)
	rEng := NewEngine(store, bEng)
	rEng.SetMySQLBinary(os.Args[0])
	return rEng, bEng, store
}

func TestVerifyFilePersistsAuditRow(t *testing.T) {
	ctx := context.Background()
	rEng, _, store := newTestEngines(t)

	dir := t.TempDir()
	gzPath := writeGzipTestFile(t, dir, "ok.sql.gz", sampleFullDump)

	res, err := rEng.VerifyFile(ctx, "", gzPath, models.RunTriggerCLI)
	if err != nil {
		t.Fatalf("VerifyFile: %v", err)
	}
	if !res.Valid || res.TableCount != 2 {
		t.Fatalf("unexpected inspect result: %+v", res)
	}

	runs, err := store.ListRestoreRuns(ctx, 10)
	if err != nil {
		t.Fatalf("ListRestoreRuns: %v", err)
	}
	if len(runs) != 1 || runs[0].Operation != models.RestoreOpVerifyFile || runs[0].Status != models.RunStatusSuccess {
		t.Fatalf("unexpected restore audit rows: %+v", runs)
	}
	if runs[0].TablesCount != 2 {
		t.Fatalf("expected TablesCount=2, got %d", runs[0].TablesCount)
	}
}

func TestRunRestoreRejectsConfirmationMismatch(t *testing.T) {
	ctx := context.Background()
	rEng, _, _ := newTestEngines(t)

	dir := t.TempDir()
	gzPath := writeGzipTestFile(t, dir, "ok.sql.gz", sampleFullDump)

	_, err := rEng.RunRestore(ctx, models.RestoreRequest{
		SourceFilePath: gzPath,
		Target: models.RestoreTarget{
			Mode:         models.RestoreTargetCustom,
			TransferMode: models.TransferModeDirect,
			DBHost:       "127.0.0.1",
			DBPort:       3306,
			DBName:       "wp_prod",
			DBUser:       "wp_user",
		},
		Options: models.RestoreOptions{
			ConfirmDBName: "wrong_db",
		},
	}, models.RunTriggerManual, nil)
	if err == nil || !strings.Contains(err.Error(), "mismatch") {
		t.Fatalf("expected confirmation mismatch error, got %v", err)
	}
}

func TestRunRestoreDirectAndProfileLockCollision(t *testing.T) {
	ctx := context.Background()
	rEng, _, store := newTestEngines(t)

	t.Setenv("GO_WANT_MYSQL_HELPER", "1")
	capturePath := filepath.Join(t.TempDir(), "captured.sql")
	t.Setenv("HELPER_CAPTURE_FILE", capturePath)

	dir := t.TempDir()
	gzPath := writeGzipTestFile(t, dir, "ok.sql.gz", sampleFullDump)

	p := models.NewDefaultProfile()
	p.Name = "Direct Target"
	p.TransferMode = models.TransferModeDirect
	p.DBHost = "127.0.0.1"
	p.DBPort = 3306
	p.DBName = "wp_staging"
	p.DBUser = "wp_user"
	p.LocalDest = dir
	created, err := store.CreateProfile(ctx, &p, models.ProfileSecrets{DBPassword: `s3cr3t!'"$&;`})
	if err != nil {
		t.Fatalf("CreateProfile: %v", err)
	}

	// 1. Holding profile lock must reject restore without running mysql.
	lock, err := backup.TryAcquireProfileLock(store.LockDir(), created.ID)
	if err != nil {
		t.Fatalf("TryAcquireProfileLock: %v", err)
	}
	_, lockErr := rEng.RunRestore(ctx, models.RestoreRequest{
		SourceFilePath: gzPath,
		Target:         models.RestoreTarget{Mode: models.RestoreTargetProfile, ProfileID: created.ID},
		Options:        models.RestoreOptions{ConfirmDBName: "wp_staging"},
	}, models.RunTriggerManual, nil)
	_ = lock.Release()
	if lockErr == nil || !strings.Contains(strings.ToLower(lockErr.Error()), "busy") {
		t.Fatalf("expected busy/lock collision error, got %v", lockErr)
	}

	// 2. After releasing lock, restore succeeds with StripDefiner enabled.
	run, err := rEng.RunRestore(ctx, models.RestoreRequest{
		SourceFilePath: gzPath,
		Target:         models.RestoreTarget{Mode: models.RestoreTargetProfile, ProfileID: created.ID},
		Options: models.RestoreOptions{
			StripDefiner:        true,
			StripMariaDBSandbox: true,
			StripGTID:           true,
			ConfirmDBName:       "wp_staging",
		},
	}, models.RunTriggerManual, nil)
	if err != nil {
		t.Fatalf("RunRestore direct failed: %v", err)
	}
	if run.Status != models.RunStatusSuccess || run.TablesCount != 2 {
		t.Fatalf("unexpected restore run: %+v", run)
	}

	captured, err := os.ReadFile(capturePath)
	if err != nil {
		t.Fatalf("read captured SQL: %v", err)
	}
	if strings.Contains(string(captured), "DEFINER=") || strings.Contains(string(captured), "999999") || strings.Contains(string(captured), "GTID_PURGED") {
		t.Fatalf("expected filters applied in restored SQL, got:\n%s", string(captured))
	}
	if !strings.Contains(string(captured), "zażółć gęślą jaźń 🚀") {
		t.Fatalf("expected UTF-8/emoji preserved in restored SQL")
	}
}

func TestRunRestoreSafetyBackupAbortGuard(t *testing.T) {
	ctx := context.Background()
	rEng, _, store := newTestEngines(t)

	t.Setenv("GO_WANT_MYSQL_HELPER", "1")
	capturePath := filepath.Join(t.TempDir(), "should_not_exist.sql")
	t.Setenv("HELPER_CAPTURE_FILE", capturePath)

	// Point mysqldump to a nonexistent path so the safety backup MUST fail.
	settings := models.DefaultAppSettings()
	settings.MysqldumpPath = filepath.Join(t.TempDir(), "no-such-mysqldump")
	if err := store.SaveAppSettings(ctx, settings); err != nil {
		t.Fatalf("SaveAppSettings: %v", err)
	}

	dir := t.TempDir()
	gzPath := writeGzipTestFile(t, dir, "ok.sql.gz", sampleFullDump)

	p := models.NewDefaultProfile()
	p.Name = "Guarded Target"
	p.TransferMode = models.TransferModeDirect
	p.DBHost = "127.0.0.1"
	p.DBPort = 3306
	p.DBName = "wp_prod"
	p.DBUser = "wp_user"
	p.LocalDest = dir
	created, err := store.CreateProfile(ctx, &p, models.ProfileSecrets{DBPassword: "pw"})
	if err != nil {
		t.Fatalf("CreateProfile: %v", err)
	}

	run, err := rEng.RunRestore(ctx, models.RestoreRequest{
		SourceFilePath: gzPath,
		Target:         models.RestoreTarget{Mode: models.RestoreTargetProfile, ProfileID: created.ID},
		Options: models.RestoreOptions{
			TakeSafetyBackup: true,
			ConfirmDBName:    "wp_prod",
		},
	}, models.RunTriggerManual, nil)
	if err == nil || !strings.Contains(err.Error(), "safety backup failed") {
		t.Fatalf("expected safety backup abort error, got %v", err)
	}
	if run == nil || run.Status != models.RunStatusFailed {
		t.Fatalf("expected failed restore_runs row, got %+v", run)
	}
	if _, statErr := os.Stat(capturePath); !os.IsNotExist(statErr) {
		t.Fatal("restore SQL ran despite safety backup failure!")
	}
}
