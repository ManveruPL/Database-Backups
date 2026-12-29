package retention

import (
	"context"
	"crypto/rand"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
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

func makeRun(id string, startedAt time.Time) models.BackupRun {
	return models.BackupRun{
		ID:           id,
		Status:       models.RunStatusSuccess,
		CRCVerified:  true,
		BytesWritten: 100,
		StartedAt:    startedAt.UTC().Format(time.RFC3339),
	}
}

func TestEvaluateRetentionDaysCountBothAndMinKeep(t *testing.T) {
	now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	runs := []models.BackupRun{
		makeRun("r0", now.Add(-2*24*time.Hour)),
		makeRun("r1", now.Add(-10*24*time.Hour)),
		makeRun("r2", now.Add(-35*24*time.Hour)),
		makeRun("r3", now.Add(-60*24*time.Hour)),
	}

	// days mode with 30d limit -> removes r2, r3 with retention_age.
	pDays := models.Profile{AutoCleanup: true, RetentionMode: models.RetentionModeDays, RetentionDays: 30, RetentionMinKeep: 1}
	got := EvaluateRetention(pDays, runs, now)
	if len(got) != 2 || got[0].Run.ID != "r2" || got[1].Run.ID != "r3" || got[0].Reason != models.PrunedReasonAge {
		t.Fatalf("days mode mismatch: %+v", got)
	}

	// min_keep protects newest N even when all exceed retention_days.
	oldRuns := []models.BackupRun{
		makeRun("o0", now.Add(-40*24*time.Hour)),
		makeRun("o1", now.Add(-50*24*time.Hour)),
		makeRun("o2", now.Add(-60*24*time.Hour)),
	}
	pMinKeep := models.Profile{AutoCleanup: true, RetentionMode: models.RetentionModeDays, RetentionDays: 30, RetentionMinKeep: 2}
	got = EvaluateRetention(pMinKeep, oldRuns, now)
	if len(got) != 1 || got[0].Run.ID != "o2" {
		t.Fatalf("min_keep mismatch: %+v", got)
	}

	// count mode -> removes index >= 2 with retention_count.
	pCount := models.Profile{AutoCleanup: true, RetentionMode: models.RetentionModeCount, RetentionCount: 2, RetentionMinKeep: 1}
	got = EvaluateRetention(pCount, runs, now)
	if len(got) != 2 || got[0].Run.ID != "r2" || got[0].Reason != models.PrunedReasonCount {
		t.Fatalf("count mode mismatch: %+v", got)
	}

	// both mode -> age removes r2/r3; count=2 removes r2/r3; with days=45 & count=2: r2 count, r3 age.
	pBoth := models.Profile{AutoCleanup: true, RetentionMode: models.RetentionModeBoth, RetentionDays: 45, RetentionCount: 2, RetentionMinKeep: 1}
	got = EvaluateRetention(pBoth, runs, now)
	if len(got) != 2 || got[0].Run.ID != "r2" || got[0].Reason != models.PrunedReasonCount || got[1].Run.ID != "r3" || got[1].Reason != models.PrunedReasonAge {
		t.Fatalf("both mode mismatch: %+v", got)
	}

	// auto_cleanup=false -> no deletions.
	pOff := pDays
	pOff.AutoCleanup = false
	if got := EvaluateRetention(pOff, runs, now); len(got) != 0 {
		t.Fatalf("expected no decisions when auto_cleanup=false, got %+v", got)
	}

	// 0 thresholds mean unlimited for that dimension.
	pUnlimDays := models.Profile{AutoCleanup: true, RetentionMode: models.RetentionModeDays, RetentionDays: 0}
	if got := EvaluateRetention(pUnlimDays, oldRuns, now); len(got) != 0 {
		t.Fatalf("expected no decisions when retention_days=0, got %+v", got)
	}
	pUnlimCount := models.Profile{AutoCleanup: true, RetentionMode: models.RetentionModeCount, RetentionCount: 0}
	if got := EvaluateRetention(pUnlimCount, oldRuns, now); len(got) != 0 {
		t.Fatalf("expected no decisions when retention_count=0, got %+v", got)
	}
	pUnlimBoth := models.Profile{AutoCleanup: true, RetentionMode: models.RetentionModeBoth, RetentionDays: 0, RetentionCount: 0}
	if got := EvaluateRetention(pUnlimBoth, oldRuns, now); len(got) != 0 {
		t.Fatalf("expected no decisions when both thresholds=0, got %+v", got)
	}
}

func TestEvaluateRetentionGFS(t *testing.T) {
	now := time.Date(2026, 12, 29, 18, 0, 0, 0, time.UTC) // Tue, ISO week 2026-W53
	runs := []models.BackupRun{
		// Same day (Dec 29) -> keep newest (d29_pm), drop d29_am.
		makeRun("d29_pm", time.Date(2026, 12, 29, 15, 0, 0, 0, time.UTC)),
		makeRun("d29_am", time.Date(2026, 12, 29, 3, 0, 0, 0, time.UTC)),
		// Previous day (Dec 28, same week W53) -> keep daily #2.
		makeRun("d28", time.Date(2026, 12, 28, 3, 0, 0, 0, time.UTC)),
		// Earlier week (Dec 21, W52) -> keep weekly #2.
		makeRun("d21", time.Date(2026, 12, 21, 3, 0, 0, 0, time.UTC)),
		// Earlier in Dec (Dec 14, W51) -> exceeds daily(2), weekly(2), and monthly(2) already has Dec -> drop.
		makeRun("d14", time.Date(2026, 12, 14, 3, 0, 0, 0, time.UTC)),
		// November -> keep monthly #2.
		makeRun("nov", time.Date(2026, 11, 20, 3, 0, 0, 0, time.UTC)),
		// October -> exceeds monthly(2) -> drop.
		makeRun("oct", time.Date(2026, 10, 15, 3, 0, 0, 0, time.UTC)),
	}

	p := models.Profile{
		AutoCleanup:      true,
		RetentionMode:    models.RetentionModeGFS,
		RetentionMinKeep: 1,
		RetentionGFS:     &models.RetentionGFS{Daily: 2, Weekly: 2, Monthly: 2},
	}

	got := EvaluateRetention(p, runs, now)
	wantDrop := []string{"d29_am", "d14", "oct"}
	if len(got) != len(wantDrop) {
		t.Fatalf("GFS got %d decisions (%+v), want %v", len(got), got, wantDrop)
	}
	for i, id := range wantDrop {
		if got[i].Run.ID != id || got[i].Reason != models.PrunedReasonGFS {
			t.Fatalf("GFS decision[%d] = %+v, want id=%s reason=%s", i, got[i], id, models.PrunedReasonGFS)
		}
	}
}

func TestPruneProfileKeepLastNAndRenamedFolders(t *testing.T) {
	ctx := context.Background()
	store, p := openPruneTestStore(t)
	base := time.Date(2026, 12, 20, 3, 0, 0, 0, time.UTC)

	p.RetentionMode = models.RetentionModeCount
	p.RetentionCount = 2
	p.RetentionMinKeep = 1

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

	// Dry-run must report exact candidates without modifying disk or DB.
	dryRes, err := PruneProfile(ctx, store, *p, PruneOptions{DryRun: true, Now: base.Add(96 * time.Hour)})
	if err != nil {
		t.Fatalf("PruneProfile dry-run: %v", err)
	}
	if len(dryRes.Candidates) != 2 || dryRes.MissingCount != 1 || dryRes.ReclaimedBytes != 11 || dryRes.DeletedCount != 0 {
		t.Fatalf("unexpected dry-run result: %+v", dryRes)
	}
	if _, err := os.Stat(f2); err != nil {
		t.Fatalf("dry-run must not delete %s", f2)
	}
	if gotR2, _ := store.GetRun(ctx, r2.ID); gotR2.PrunedAt != "" {
		t.Fatalf("dry-run must not update pruned_at for %s", r2.ID)
	}

	// Live run deletes f2 and marks f1 missing_on_disk.
	res, err := PruneProfile(ctx, store, *p, PruneOptions{DryRun: false, Now: base.Add(96 * time.Hour)})
	if err != nil {
		t.Fatalf("PruneProfile live: %v", err)
	}
	if len(res.Errors) != 0 {
		t.Fatalf("unexpected prune errors: %v", res.Errors)
	}
	if res.DeletedCount != 1 || res.MissingCount != 1 || res.ReclaimedBytes != 11 {
		t.Fatalf("unexpected live prune result: %+v", res)
	}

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

	gotR1, _ := store.GetRun(ctx, r1.ID)
	if gotR1.PrunedAt == "" || gotR1.PrunedReason != models.PrunedReasonMissing {
		t.Errorf("expected r1 pruned with missing_on_disk, got %+v", gotR1)
	}
	gotR2, _ := store.GetRun(ctx, r2.ID)
	if gotR2.PrunedAt == "" || gotR2.PrunedReason != models.PrunedReasonCount {
		t.Errorf("expected r2 pruned with retention_count, got %+v", gotR2)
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

	p.RetentionMode = models.RetentionModeCount
	p.RetentionCount = 1

	files := make([]string, 3)
	for i := range files {
		files[i] = filepath.Join(p.LocalDest, fmt.Sprintf("wp_%d.sql.gz", i+1))
		createRunWithFile(t, store, p.ID, files[i], models.RunStatusSuccess, true, base.Add(time.Duration(i)*time.Hour))
	}

	// auto_cleanup=false must keep all backups.
	pOff := *p
	pOff.AutoCleanup = false
	res, err := PruneProfile(ctx, store, pOff, PruneOptions{Now: base.Add(5 * time.Hour)})
	if err != nil || res.DeletedCount != 0 || len(res.Candidates) != 0 {
		t.Fatalf("expected no pruning for auto_cleanup=false, got res=%+v err=%v", res, err)
	}

	// Active profile lock -> skipped cleanly.
	res, err = PruneProfile(ctx, store, *p, PruneOptions{
		Now: base.Add(5 * time.Hour),
		TryLock: func(string) (func(), bool) {
			return nil, false
		},
	})
	if err != nil || !res.Skipped || res.SkipReason != "backup currently running" {
		t.Fatalf("expected lock skip, got res=%+v err=%v", res, err)
	}

	// Latest run failed -> RequireLatestSuccess=true skips pruning.
	createRunWithFile(t, store, p.ID, "", models.RunStatusFailed, false, base.Add(3*time.Hour))
	res, err = PruneProfile(ctx, store, *p, PruneOptions{RequireLatestSuccess: true, Now: base.Add(5 * time.Hour)})
	if err != nil || res.DeletedCount != 0 {
		t.Fatalf("expected no pruning after failed run, got res=%+v err=%v", res, err)
	}
	for _, f := range files {
		if _, err := os.Stat(f); err != nil {
			t.Errorf("expected %s to remain after failed run, err=%v", f, err)
		}
	}

	// Latest run unverified success -> RequireLatestSuccess=true skips pruning.
	createRunWithFile(t, store, p.ID, filepath.Join(p.LocalDest, "unverified.sql.gz"), models.RunStatusSuccess, false, base.Add(4*time.Hour))
	res, err = PruneProfile(ctx, store, *p, PruneOptions{RequireLatestSuccess: true, Now: base.Add(5 * time.Hour)})
	if err != nil || res.DeletedCount != 0 {
		t.Fatalf("expected no pruning after unverified run, got res=%+v err=%v", res, err)
	}
}

func TestPruneProfilePathContainmentGuard(t *testing.T) {
	ctx := context.Background()
	store, p := openPruneTestStore(t)
	base := time.Date(2026, 12, 20, 3, 0, 0, 0, time.UTC)

	outsideDir := t.TempDir()
	outsideFile := filepath.Join(outsideDir, "important.sql.gz")
	insideFile := filepath.Join(p.LocalDest, "newest.sql.gz")

	rOut := createRunWithFile(t, store, p.ID, outsideFile, models.RunStatusSuccess, true, base)
	createRunWithFile(t, store, p.ID, insideFile, models.RunStatusSuccess, true, base.Add(24*time.Hour))

	p.RetentionMode = models.RetentionModeCount
	p.RetentionCount = 1
	p.RetentionMinKeep = 1

	res, err := PruneProfile(ctx, store, *p, PruneOptions{Now: base.Add(48 * time.Hour)})
	if err != nil {
		t.Fatalf("PruneProfile: %v", err)
	}
	if len(res.Errors) != 1 || res.DeletedCount != 0 {
		t.Fatalf("expected containment error and 0 deletions, got %+v", res)
	}
	if _, err := os.Stat(outsideFile); err != nil {
		t.Fatalf("outside file must not be deleted: %v", err)
	}
	if got, _ := store.GetRun(ctx, rOut.ID); got.PrunedAt != "" {
		t.Fatalf("outside run must not be marked pruned: %+v", got)
	}
}

func findUnmountedDest() (string, bool) {
	if runtime.GOOS == "windows" {
		for ch := 'Z'; ch >= 'D'; ch-- {
			root := fmt.Sprintf("%c:\\", ch)
			if _, err := os.Stat(root); err != nil {
				return filepath.Join(root, "UnmountedBackups"), true
			}
		}
		return "", false
	}
	dest := "/Volumes/DefinitelyUnmountedBackupDrive12345"
	if _, err := os.Stat(dest); err != nil {
		return dest, true
	}
	return "", false
}

func TestPruneAllProfilesUnmountedDriveIsolation(t *testing.T) {
	unmountedDest, ok := findUnmountedDest()
	if !ok {
		t.Skip("no unmounted drive/mount path available on this host")
	}

	ctx := context.Background()
	store, healthy := openPruneTestStore(t)
	healthy.RetentionMode = models.RetentionModeCount
	healthy.RetentionCount = 1
	healthy, err := store.UpdateProfile(ctx, healthy, models.SecretUpdates{})
	if err != nil {
		t.Fatalf("UpdateProfile healthy: %v", err)
	}

	unmounted := models.NewDefaultProfile()
	unmounted.Name = "Unmounted Site"
	unmounted.TransferMode = models.TransferModeDirect
	unmounted.DBName = "wp_unmounted"
	unmounted.DBUser = "u"
	unmounted.LocalDest = unmountedDest
	unmounted.RetentionMode = models.RetentionModeCount
	unmounted.RetentionCount = 1
	unmountedProf, err := store.CreateProfile(ctx, &unmounted, models.ProfileSecrets{})
	if err != nil {
		t.Fatalf("CreateProfile unmounted: %v", err)
	}

	base := time.Date(2026, 12, 20, 3, 0, 0, 0, time.UTC)
	createRunWithFile(t, store, healthy.ID, filepath.Join(healthy.LocalDest, "h1.sql.gz"), models.RunStatusSuccess, true, base)
	createRunWithFile(t, store, healthy.ID, filepath.Join(healthy.LocalDest, "h2.sql.gz"), models.RunStatusSuccess, true, base.Add(time.Hour))

	// Seed unmounted runs without touching the unmounted path on disk.
	rUnm := &models.BackupRun{
		ProfileID:    unmountedProf.ID,
		Status:       models.RunStatusSuccess,
		Trigger:      models.RunTriggerManual,
		TransferMode: models.TransferModeDirect,
		FilePath:     filepath.Join(unmountedDest, "u1.sql.gz"),
		BytesWritten: 100,
		CRCVerified:  true,
		StartedAt:    base.Format(time.RFC3339),
	}
	if err := store.CreateRun(ctx, rUnm); err != nil {
		t.Fatalf("CreateRun unmounted 1: %v", err)
	}
	rUnm2 := *rUnm
	rUnm2.ID = ""
	rUnm2.FilePath = filepath.Join(unmountedDest, "u2.sql.gz")
	rUnm2.StartedAt = base.Add(time.Hour).Format(time.RFC3339)
	if err := store.CreateRun(ctx, &rUnm2); err != nil {
		t.Fatalf("CreateRun unmounted 2: %v", err)
	}

	summary, err := PruneAllProfiles(ctx, store, PruneOptions{Now: base.Add(2 * time.Hour)})
	if err != nil {
		t.Fatalf("PruneAllProfiles: %v", err)
	}
	if summary.TotalDeleted != 1 || summary.TotalMissing != 0 {
		t.Fatalf("expected 1 deleted (healthy) and 0 missing (unmounted skipped), got %+v", summary)
	}

	var sawSkipped bool
	for _, ps := range summary.Profiles {
		if ps.ProfileID == unmountedProf.ID {
			sawSkipped = ps.Skipped
		}
	}
	if !sawSkipped {
		t.Fatalf("expected unmounted profile to be skipped, got %+v", summary.Profiles)
	}
	gotUnm, _ := store.GetRun(ctx, rUnm.ID)
	if gotUnm.PrunedAt != "" || gotUnm.PrunedReason != "" {
		t.Fatalf("unmounted run must not be marked pruned/missing: %+v", gotUnm)
	}
}
