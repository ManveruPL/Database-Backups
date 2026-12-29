package scheduler

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ManveruPL/Database-Backups/internal/crypto"
	"github.com/ManveruPL/Database-Backups/internal/models"
	"github.com/ManveruPL/Database-Backups/internal/storage"
)

func openSchedulerTestStore(t *testing.T) *storage.Store {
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
	return store
}

func TestPreviousFireTime(t *testing.T) {
	now := time.Date(2026, 12, 28, 10, 30, 0, 0, time.UTC)
	cases := []struct {
		expr string
		want time.Time
	}{
		{"* * * * *", time.Date(2026, 12, 28, 10, 30, 0, 0, time.UTC)},
		{"15 * * * *", time.Date(2026, 12, 28, 10, 15, 0, 0, time.UTC)},
		{"0 3 * * *", time.Date(2026, 12, 28, 3, 0, 0, 0, time.UTC)},
		{"30 2 * * 1", time.Date(2026, 12, 28, 2, 30, 0, 0, time.UTC)}, // Monday
		{"0 4 15 * *", time.Date(2026, 12, 15, 4, 0, 0, 0, time.UTC)},
	}
	for _, tc := range cases {
		t.Run(tc.expr, func(t *testing.T) {
			sched, err := CronParser.Parse(tc.expr)
			if err != nil {
				t.Fatalf("parse %q: %v", tc.expr, err)
			}
			got, ok := PreviousFireTime(sched, now, 366*24*time.Hour)
			if !ok {
				t.Fatalf("PreviousFireTime(%q) returned !ok", tc.expr)
			}
			if !got.Equal(tc.want) {
				t.Fatalf("got %s, want %s", got, tc.want)
			}
		})
	}
}

func TestIsProfileOverdue(t *testing.T) {
	now := time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC)
	base := models.NewDefaultProfile()
	base.Enabled = true
	base.RunMissedOnStartup = true
	base.CronExpr = "0 3 * * *" // Daily at 03:00 UTC -> prevFire = 2026-12-28 03:00 UTC
	base.CreatedAt = time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC).Format(time.RFC3339)

	// Last success yesterday -> overdue.
	oldRun := &models.BackupRun{StartedAt: time.Date(2026, 12, 27, 3, 0, 0, 0, time.UTC).Format(time.RFC3339)}
	if overdue, _, err := IsProfileOverdue(base, oldRun, now, time.UTC); err != nil || !overdue {
		t.Fatalf("expected overdue=true, got overdue=%v err=%v", overdue, err)
	}

	// Last success today after 03:00 -> not overdue.
	freshRun := &models.BackupRun{StartedAt: time.Date(2026, 12, 28, 3, 1, 0, 0, time.UTC).Format(time.RFC3339)}
	if overdue, _, err := IsProfileOverdue(base, freshRun, now, time.UTC); err != nil || overdue {
		t.Fatalf("expected overdue=false for fresh run, got overdue=%v err=%v", overdue, err)
	}

	// Brand-new profile created after 03:00 -> not overdue.
	newProf := base
	newProf.CreatedAt = time.Date(2026, 12, 28, 5, 0, 0, 0, time.UTC).Format(time.RFC3339)
	if overdue, _, err := IsProfileOverdue(newProf, nil, now, time.UTC); err != nil || overdue {
		t.Fatalf("expected overdue=false for new profile, got overdue=%v err=%v", overdue, err)
	}

	// RunMissedOnStartup=false -> not overdue.
	noCatch := base
	noCatch.RunMissedOnStartup = false
	if overdue, _, err := IsProfileOverdue(noCatch, oldRun, now, time.UTC); err != nil || overdue {
		t.Fatalf("expected overdue=false when RunMissedOnStartup=false, got overdue=%v err=%v", overdue, err)
	}

	// Enabled=false -> not overdue.
	disabled := base
	disabled.Enabled = false
	if overdue, _, err := IsProfileOverdue(disabled, oldRun, now, time.UTC); err != nil || overdue {
		t.Fatalf("expected overdue=false when disabled, got overdue=%v err=%v", overdue, err)
	}
}

type mockRunner struct {
	mu      sync.Mutex
	fn      func(ctx context.Context, profileID, trigger string) (*models.BackupRun, error)
	active  atomic.Int32
	peak    atomic.Int32
	calls   []string
}

func (m *mockRunner) RunBackup(ctx context.Context, profileID, trigger string, _ func(models.ProgressEvent)) (*models.BackupRun, error) {
	cur := m.active.Add(1)
	defer m.active.Add(-1)
	for {
		p := m.peak.Load()
		if cur <= p || m.peak.CompareAndSwap(p, cur) {
			break
		}
	}
	m.mu.Lock()
	m.calls = append(m.calls, profileID)
	m.mu.Unlock()
	if m.fn != nil {
		return m.fn(ctx, profileID, trigger)
	}
	return &models.BackupRun{ProfileID: profileID, Status: models.RunStatusSuccess}, nil
}

func TestSchedulerConcurrencyLimitAndDedup(t *testing.T) {
	ctx := context.Background()
	store := openSchedulerTestStore(t)
	settings := models.DefaultAppSettings()
	settings.MaxConcurrentJobs = 2
	if err := store.SaveAppSettings(ctx, settings); err != nil {
		t.Fatalf("SaveAppSettings: %v", err)
	}

	var doneCount atomic.Int32
	allDone := make(chan struct{})
	runner := &mockRunner{
		fn: func(ctx context.Context, profileID, trigger string) (*models.BackupRun, error) {
			time.Sleep(80 * time.Millisecond)
			return &models.BackupRun{ProfileID: profileID, Status: models.RunStatusSuccess}, nil
		},
	}

	s := New(store, runner, Callbacks{
		OnCompleted: func(profileID string, run *models.BackupRun, err error) {
			if doneCount.Add(1) == 5 {
				close(allDone)
			}
		},
	})
	if err := s.Start(ctx, false); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer s.Stop()

	for i := 1; i <= 5; i++ {
		pid := fmt.Sprintf("p-%d", i)
		if !s.Enqueue(pid, models.RunTriggerManual) {
			t.Fatalf("expected enqueue %s to succeed", pid)
		}
	}
	// Duplicate enqueue while active/queued must return false.
	if s.Enqueue("p-1", models.RunTriggerManual) {
		t.Fatal("expected duplicate enqueue for p-1 to return false")
	}

	select {
	case <-allDone:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for queued jobs to complete")
	}

	if peak := runner.peak.Load(); peak > 2 {
		t.Fatalf("peak concurrency exceeded limit 2: got %d", peak)
	}
	if len(runner.calls) != 5 {
		t.Fatalf("expected 5 executions, got %d", len(runner.calls))
	}
}

func TestSchedulerCancelProfile(t *testing.T) {
	ctx := context.Background()
	store := openSchedulerTestStore(t)
	settings := models.DefaultAppSettings()
	settings.MaxConcurrentJobs = 1
	_ = store.SaveAppSettings(ctx, settings)

	started := make(chan string, 2)
	cancelled := make(chan error, 1)
	secondDone := make(chan struct{}, 1)

	runner := &mockRunner{
		fn: func(ctx context.Context, profileID, trigger string) (*models.BackupRun, error) {
			started <- profileID
			if profileID == "slow" {
				<-ctx.Done()
				cancelled <- ctx.Err()
				return &models.BackupRun{ProfileID: profileID, Status: models.RunStatusCancelled}, ctx.Err()
			}
			return &models.BackupRun{ProfileID: profileID, Status: models.RunStatusSuccess}, nil
		},
	}

	s := New(store, runner, Callbacks{
		OnCompleted: func(profileID string, run *models.BackupRun, err error) {
			if profileID == "next" {
				secondDone <- struct{}{}
			}
		},
	})
	if err := s.Start(ctx, false); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer s.Stop()

	s.Enqueue("slow", models.RunTriggerManual)
	<-started
	s.Enqueue("next", models.RunTriggerManual)

	if !s.CancelProfile("slow") {
		t.Fatal("expected CancelProfile(slow) to return true")
	}

	select {
	case err := <-cancelled:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled, got %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for slow job cancellation")
	}

	select {
	case <-secondDone:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for queued 'next' job to run after cancellation")
	}
}

func TestSchedulerReloadAndNextRun(t *testing.T) {
	ctx := context.Background()
	store := openSchedulerTestStore(t)

	s := New(store, &mockRunner{}, Callbacks{})
	if err := s.Start(ctx, false); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer s.Stop()

	p := models.NewDefaultProfile()
	p.Name = "Scheduled Site"
	p.TransferMode = models.TransferModeDirect
	p.DBName = "wp_sched"
	p.DBUser = "wp_user"
	p.LocalDest = t.TempDir()
	p.CronExpr = "0 4 * * *"
	created, err := store.CreateProfile(ctx, &p, models.ProfileSecrets{})
	if err != nil {
		t.Fatalf("CreateProfile: %v", err)
	}

	if s.NextRun(created.ID) != nil {
		t.Fatal("expected nil NextRun before Reload")
	}
	if err := s.Reload(ctx); err != nil {
		t.Fatalf("Reload: %v", err)
	}
	next := s.NextRun(created.ID)
	if next == nil || next.IsZero() {
		t.Fatal("expected non-nil NextRun after Reload")
	}
}

func TestSchedulerCleanupSweepRegistrationAndOverlapGuard(t *testing.T) {
	ctx := context.Background()
	store := openSchedulerTestStore(t)

	// Enable cleanup sweep with valid cron.
	settings := models.DefaultAppSettings()
	settings.AutoCleanupSweepEnabled = true
	settings.CleanupCron = "30 4 * * *"
	if err := store.SaveAppSettings(ctx, settings); err != nil {
		t.Fatalf("SaveAppSettings: %v", err)
	}

	// Create a profile so PruneAllProfiles calls TryLock.
	p := models.NewDefaultProfile()
	p.Name = "Cleanup Site"
	p.TransferMode = models.TransferModeDirect
	p.DBName = "wp_clean"
	p.DBUser = "u"
	p.LocalDest = t.TempDir()
	if _, err := store.CreateProfile(ctx, &p, models.ProfileSecrets{}); err != nil {
		t.Fatalf("CreateProfile: %v", err)
	}

	lockEntered := make(chan struct{}, 2)
	releaseLock := make(chan struct{})
	done := make(chan *models.PruneSummary, 2)
	var sweepCalls atomic.Int32

	s := New(store, &mockRunner{}, Callbacks{
		OnCleanupCompleted: func(summary *models.PruneSummary, err error) {
			if err != nil {
				t.Errorf("unexpected cleanup error: %v", err)
			}
			done <- summary
		},
	}, WithProfileLocker(func(string) (func(), bool) {
		sweepCalls.Add(1)
		lockEntered <- struct{}{}
		<-releaseLock
		return func() {}, true
	}))

	if err := s.Start(ctx, false); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer s.Stop()

	if next := s.NextCleanupRun(); next == nil || next.IsZero() {
		t.Fatal("expected non-nil NextCleanupRun when cleanup sweep enabled")
	}

	// Disable cleanup sweep and reload -> entry must be removed.
	settings.AutoCleanupSweepEnabled = false
	if err := store.SaveAppSettings(ctx, settings); err != nil {
		t.Fatalf("SaveAppSettings disable: %v", err)
	}
	if err := s.Reload(ctx); err != nil {
		t.Fatalf("Reload disable: %v", err)
	}
	if next := s.NextCleanupRun(); next != nil {
		t.Fatalf("expected nil NextCleanupRun when disabled, got %v", next)
	}

	// Empty cron expression -> entry must stay unregistered.
	settings.AutoCleanupSweepEnabled = true
	settings.CleanupCron = "   "
	if err := store.SaveAppSettings(ctx, settings); err != nil {
		t.Fatalf("SaveAppSettings empty cron: %v", err)
	}
	if err := s.Reload(ctx); err != nil {
		t.Fatalf("Reload empty cron: %v", err)
	}
	if next := s.NextCleanupRun(); next != nil {
		t.Fatalf("expected nil NextCleanupRun for empty cron, got %v", next)
	}

	// Overlap guard: first sweep holds lock, second concurrent sweep must be skipped.
	if !s.RunCleanupNow() {
		t.Fatal("expected first RunCleanupNow to start")
	}
	select {
	case <-lockEntered:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for cleanup sweep to enter TryLock")
	}
	if s.RunCleanupNow() {
		t.Fatal("expected overlapping RunCleanupNow to return false")
	}

	close(releaseLock)
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for cleanup sweep to finish")
	}
	if got := sweepCalls.Load(); got != 1 {
		t.Fatalf("expected exactly 1 sweep call, got %d", got)
	}
}
