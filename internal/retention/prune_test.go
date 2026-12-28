package retention

import (
	"context"
	"crypto/rand"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/ManveruPL/Database-Backups/internal/crypto"
	"github.com/ManveruPL/Database-Backups/internal/models"
	"github.com/ManveruPL/Database-Backups/internal/storage"
)

func openPruneTestStore(t *testing.T) (*storage.Store, *models.Profile) {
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

	p := models.NewDefaultProfile()
	p.Name = "Prune Site"
	p.TransferMode = models.TransferModeDirect
	p.DBName = "wp_prune"
	p.DBUser = "wp_user"
	p.LocalDest = t.TempDir()
	created, err := store.CreateProfile(context.Background(), &p, models.ProfileSecrets{})
	if err != nil {
		t.Fatalf("CreateProfile: %v", err)
	}
	return store, created
}

func createRunWithFile(t *testing.T, store *storage.Store, profileID, filePath, status string, crc bool, startedAt time.Time) *models.BackupRun {
	t.Helper()
	if filePath != "" {
		if err := os.MkdirAll(filepath.Dir(filePath), 0o700); err != nil {
			t.Fatalf("MkdirAll: %v", err)
		}
		if err := os.WriteFile(filePath, []byte("backup-data"), 0o600); err != nil {
			t.Fatalf("WriteFile: %v", err)
		}
	}
	r := &models.BackupRun{
		ProfileID:    profileID,
		Status:       status,
		Trigger:      models.RunTriggerManual,
		TransferMode: models.TransferModeDirect,
		FilePath:     filePath,
		BytesWritten: 11,
		CRCVerified:  crc,
		StartedAt:    startedAt.UTC().Format(time.RFC3339),
	}
	if err := store.CreateRun(context.Background(), r); err != nil {
		t.Fatalf("CreateRun: %v", err)
	}
	return r
}

func TestPruneProfileKeepLastNAndRenamedFolders(t *testing.T) {
	ctx := context.Background()
	store, p := openPruneTestStore(t)
	base := time.Date(2026, 12, 20, 3, 0, 0, 0, time.UTC)

	// Simulate old backups stored under an older profile folder name.
	f1 := filepath.Join(p.LocalDest, "Old Name", "wp_1.sql.gz")
	f2 := filepath.Join(p.LocalDest, "Old Name", "wp_2.sql.gz")
	f3 := filepath.Join(p.LocalDest, "Prune Site", "wp_3.sql.gz")
	f4 := filepath.Join(p.LocalDest, "Prune Site", "wp_4.sql.gz")

	r1 := createRunWithFile(t, store, p.ID, f1, models.RunStatusSuccess, true, base)
	r2 := createRunWithFile(t, store, p.ID, f2, models.RunStatusSuccess, true, base.Add(24*time.Hour))
	r3 := createRunWithFile(t, store, p.ID, f3, models.RunStatusSuccess, true, base.Add(48*time.Hour))
	r4 := createRunWithFile(t, store, p.ID, f4, models.RunStatusSuccess, true, base.Add(72*time.Hour))

	// Remove f1 from disk ahead of time to verify missing file handling.
	if err := os.Remove(f1); err != nil {
		t.Fatalf("pre-remove f1: %v", err)
	}

	res, err := PruneProfile(ctx, store, p.ID, 2)
	if err != nil {
		t.Fatalf("PruneProfile: %v", err)
	}
	if len(res.Errors) != 0 {
		t.Fatalf("unexpected prune errors: %v", res.Errors)
	}
	if len(res.PrunedRunIDs) != 2 || len(res.DeletedFiles) != 1 || len(res.MissingFiles) != 1 {
		t.Fatalf("unexpected prune result: %+v", res)
	}

	// Old files must be gone, newest 2 must remain.
	for _, gone := range []string{f1, f2} {
		if _, err := os.Stat(gone); !os.IsNotExist(err) {
			t.Errorf("expected %s to be deleted", gone)
		}
	}
	for _, keep := range []string{f3, f4} {
		if _, err := os.Stat(keep); err != nil {
			t.Errorf("expected %s to be kept, got err: %v", keep, err)
		}
	}

	for _, id := range []string{r1.ID, r2.ID} {
		got, _ := store.GetRun(ctx, id)
		if got.PrunedAt == "" {
			t.Errorf("expected run %s to have pruned_at set", id)
		}
	}
	for _, id := range []string{r3.ID, r4.ID} {
		got, _ := store.GetRun(ctx, id)
		if got.PrunedAt != "" {
			t.Errorf("expected run %s pruned_at to remain empty, got %q", id, got.PrunedAt)
		}
	}
}

func TestPruneProfileGuards(t *testing.T) {
	ctx := context.Background()
	store, p := openPruneTestStore(t)
	base := time.Date(2026, 12, 20, 3, 0, 0, 0, time.UTC)

	files := make([]string, 3)
	for i := range files {
		files[i] = filepath.Join(p.LocalDest, fmt.Sprintf("wp_%d.sql.gz", i+1))
		createRunWithFile(t, store, p.ID, files[i], models.RunStatusSuccess, true, base.Add(time.Duration(i)*time.Hour))
	}

	// retentionCount == 0 must keep all backups.
	res, err := PruneProfile(ctx, store, p.ID, 0)
	if err != nil || len(res.PrunedRunIDs) != 0 {
		t.Fatalf("expected no pruning for retentionCount=0, got res=%+v err=%v", res, err)
	}

	// Latest run failed -> must never prune older backups.
	createRunWithFile(t, store, p.ID, "", models.RunStatusFailed, false, base.Add(3*time.Hour))
	res, err = PruneProfile(ctx, store, p.ID, 1)
	if err != nil || len(res.PrunedRunIDs) != 0 {
		t.Fatalf("expected no pruning after failed run, got res=%+v err=%v", res, err)
	}
	for _, f := range files {
		if _, err := os.Stat(f); err != nil {
			t.Errorf("expected %s to remain after failed run, err=%v", f, err)
		}
	}

	// Latest run unverified success -> must never prune.
	createRunWithFile(t, store, p.ID, filepath.Join(p.LocalDest, "unverified.sql.gz"), models.RunStatusSuccess, false, base.Add(4*time.Hour))
	res, err = PruneProfile(ctx, store, p.ID, 1)
	if err != nil || len(res.PrunedRunIDs) != 0 {
		t.Fatalf("expected no pruning after unverified run, got res=%+v err=%v", res, err)
	}
}
