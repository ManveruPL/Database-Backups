package scheduler

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ManveruPL/Database-Backups/internal/models"
	"github.com/ManveruPL/Database-Backups/internal/retention"
	"github.com/ManveruPL/Database-Backups/internal/storage"
	"github.com/robfig/cron/v3"
)

const (
	defaultWakeCheckInterval = time.Minute
	wakeJumpThreshold        = 2 * time.Minute
)

// BackupRunner abstracts backup execution for the scheduler (implemented by *backup.Engine).
type BackupRunner interface {
	RunBackup(ctx context.Context, profileID string, trigger string, onProgress func(models.ProgressEvent)) (*models.BackupRun, error)
}

// Callbacks receives lifecycle notifications from the Scheduler.
type Callbacks struct {
	OnProgress         func(ev models.ProgressEvent)
	OnCompleted        func(profileID string, run *models.BackupRun, err error)
	OnScheduleUpdated  func()
	OnCleanupCompleted func(summary *models.PruneSummary, err error)
}

// Option configures a Scheduler instance.
type Option func(*Scheduler)

// WithProfileLocker injects a non-blocking cross-process profile lock helper for cleanup sweeps.
func WithProfileLocker(fn func(profileID string) (release func(), ok bool)) Option {
	return func(s *Scheduler) {
		s.tryLock = fn
	}
}

// WithLocation sets the timezone location used for cron evaluation.
func WithLocation(loc *time.Location) Option {
	return func(s *Scheduler) {
		if loc != nil {
			s.loc = loc
		}
	}
}

// WithNowFunc overrides time.Now (used in tests).
func WithNowFunc(fn func() time.Time) Option {
	return func(s *Scheduler) {
		if fn != nil {
			s.now = fn
		}
	}
}

// WithWakeCheckInterval overrides the sleep/wake wall-clock jump check interval.
func WithWakeCheckInterval(d time.Duration) Option {
	return func(s *Scheduler) {
		if d > 0 {
			s.wakeInterval = d
		}
	}
}

type concurrencyLimiter struct {
	mu     sync.Mutex
	cond   *sync.Cond
	limit  int
	active int
}

func newConcurrencyLimiter(limit int) *concurrencyLimiter {
	if limit < 1 {
		limit = 1
	}
	l := &concurrencyLimiter{limit: limit}
	l.cond = sync.NewCond(&l.mu)
	return l
}

func (l *concurrencyLimiter) SetLimit(limit int) {
	if limit < 1 {
		limit = 1
	}
	l.mu.Lock()
	l.limit = limit
	l.cond.Broadcast()
	l.mu.Unlock()
}

func (l *concurrencyLimiter) Acquire(ctx context.Context) error {
	stopCancel := context.AfterFunc(ctx, func() {
		l.mu.Lock()
		l.cond.Broadcast()
		l.mu.Unlock()
	})
	defer stopCancel()

	l.mu.Lock()
	defer l.mu.Unlock()
	for l.active >= l.limit {
		if err := ctx.Err(); err != nil {
			return err
		}
		l.cond.Wait()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	l.active++
	return nil
}

func (l *concurrencyLimiter) Release() {
	l.mu.Lock()
	if l.active > 0 {
		l.active--
	}
	l.cond.Signal()
	l.mu.Unlock()
}

// Scheduler manages cron-based backups, a dynamic bounded worker pool,
// per-profile deduplication/cancellation, and missed-run catch-up.
type Scheduler struct {
	store        *storage.Store
	runner       BackupRunner
	cb           Callbacks
	loc          *time.Location
	now          func() time.Time
	wakeInterval time.Duration
	tryLock      func(profileID string) (release func(), ok bool)

	limiter        *concurrencyLimiter
	cleanupRunning atomic.Bool

	mu             sync.Mutex
	cron           *cron.Cron
	entryByID      map[string]cron.EntryID
	cleanupEntryID cron.EntryID
	activeJobs     map[string]context.CancelFunc
	baseCtx        context.Context
	baseCancel     context.CancelFunc
	started        bool
	wg             sync.WaitGroup
}

// New constructs a Scheduler using store, runner, and optional callbacks/options.
func New(store *storage.Store, runner BackupRunner, cb Callbacks, opts ...Option) *Scheduler {
	s := &Scheduler{
		store:        store,
		runner:       runner,
		cb:           cb,
		loc:          time.Local,
		now:          time.Now,
		wakeInterval: defaultWakeCheckInterval,
		limiter:      newConcurrencyLimiter(models.DefaultAppSettings().MaxConcurrentJobs),
		entryByID:    map[string]cron.EntryID{},
		activeJobs:   map[string]context.CancelFunc{},
	}
	for _, opt := range opts {
		opt(s)
	}
	s.cron = cron.New(cron.WithParser(CronParser), cron.WithLocation(s.loc))
	return s
}

// Start loads settings and profiles, starts cron scheduling and sleep/wake detection,
// and optionally runs missed-schedule catch-up immediately.
func (s *Scheduler) Start(ctx context.Context, runCatchUp bool) error {
	s.mu.Lock()
	if s.started {
		s.mu.Unlock()
		return nil
	}
	s.baseCtx, s.baseCancel = context.WithCancel(ctx)
	s.started = true
	s.mu.Unlock()

	if err := s.Reload(ctx); err != nil {
		s.Stop()
		return err
	}

	s.mu.Lock()
	s.cron.Start()
	baseCtx := s.baseCtx
	s.mu.Unlock()

	if runCatchUp {
		s.CheckMissedSchedules(baseCtx)
	}

	s.wg.Add(1)
	go s.watchWakeJump(baseCtx)
	return nil
}

// Reload refreshes max_concurrent_jobs and rebuilds all cron entries from SQLite
// without interrupting already running or queued jobs.
func (s *Scheduler) Reload(ctx context.Context) error {
	settings, err := s.store.GetAppSettings(ctx)
	if err != nil {
		return fmt.Errorf("scheduler: load settings: %w", err)
	}
	s.limiter.SetLimit(settings.MaxConcurrentJobs)

	profiles, err := s.store.ListProfiles(ctx)
	if err != nil {
		return fmt.Errorf("scheduler: load profiles: %w", err)
	}

	s.mu.Lock()
	for _, eid := range s.entryByID {
		s.cron.Remove(eid)
	}
	s.entryByID = make(map[string]cron.EntryID, len(profiles))
	if s.cleanupEntryID != 0 {
		s.cron.Remove(s.cleanupEntryID)
		s.cleanupEntryID = 0
	}

	for _, p := range profiles {
		if !p.Enabled {
			continue
		}
		expr := strings.TrimSpace(p.CronExpr)
		if expr == "" {
			continue
		}
		profileID := p.ID
		eid, addErr := s.cron.AddFunc(expr, func() {
			s.Enqueue(profileID, models.RunTriggerSchedule)
		})
		if addErr != nil {
			continue
		}
		s.entryByID[profileID] = eid
	}

	if settings.AutoCleanupSweepEnabled {
		cleanupExpr := strings.TrimSpace(settings.CleanupCron)
		if cleanupExpr != "" {
			if eid, addErr := s.cron.AddFunc(cleanupExpr, s.runCleanupSweep); addErr == nil {
				s.cleanupEntryID = eid
			}
		}
	}
	s.mu.Unlock()

	if s.cb.OnScheduleUpdated != nil {
		s.cb.OnScheduleUpdated()
	}
	return nil
}

// NextCleanupRun returns the next scheduled global cleanup sweep time, or nil if disabled.
func (s *Scheduler) NextCleanupRun() *time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cleanupEntryID == 0 {
		return nil
	}
	entry := s.cron.Entry(s.cleanupEntryID)
	if entry.ID == 0 || entry.Next.IsZero() {
		return nil
	}
	t := entry.Next
	return &t
}

// RunCleanupNow triggers an asynchronous global cleanup sweep unless one is already running.
// Returns true if the sweep was started.
func (s *Scheduler) RunCleanupNow() bool {
	return s.startCleanupSweep()
}

func (s *Scheduler) runCleanupSweep() {
	s.startCleanupSweep()
}

func (s *Scheduler) startCleanupSweep() bool {
	if !s.cleanupRunning.CompareAndSwap(false, true) {
		return false
	}

	s.mu.Lock()
	if !s.started {
		s.mu.Unlock()
		s.cleanupRunning.Store(false)
		return false
	}
	parent := s.baseCtx
	if parent == nil {
		parent = context.Background()
	}
	s.wg.Add(1)
	s.mu.Unlock()

	go func() {
		defer s.wg.Done()
		defer s.cleanupRunning.Store(false)

		ctx, cancel := context.WithTimeout(parent, 5*time.Minute)
		defer cancel()

		summary, err := retention.PruneAllProfiles(ctx, s.store, retention.PruneOptions{
			DryRun:               false,
			RequireLatestSuccess: false,
			Now:                  s.now(),
			TryLock:              s.tryLock,
		})
		if s.cb.OnCleanupCompleted != nil {
			s.cb.OnCleanupCompleted(summary, err)
		}
	}()
	return true
}

// Stop halts cron scheduling, cancels active/queued jobs, and waits for all workers to finish.
func (s *Scheduler) Stop() {
	s.mu.Lock()
	if !s.started {
		s.mu.Unlock()
		return
	}
	s.started = false
	cronStopCtx := s.cron.Stop()
	baseCancel := s.baseCancel
	for _, cancel := range s.activeJobs {
		cancel()
	}
	s.mu.Unlock()

	if baseCancel != nil {
		baseCancel()
	}
	<-cronStopCtx.Done()
	s.wg.Wait()
}

// Enqueue queues profileID for execution inside the bounded worker pool.
// Returns false if profileID is already queued or running in-process.
func (s *Scheduler) Enqueue(profileID, trigger string) bool {
	s.mu.Lock()
	if _, exists := s.activeJobs[profileID]; exists {
		s.mu.Unlock()
		return false
	}
	parent := s.baseCtx
	if parent == nil {
		parent = context.Background()
	}
	jobCtx, cancel := context.WithCancel(parent)
	s.activeJobs[profileID] = cancel
	s.wg.Add(1)
	s.mu.Unlock()

	go func() {
		defer s.wg.Done()
		defer func() {
			cancel()
			s.mu.Lock()
			delete(s.activeJobs, profileID)
			s.mu.Unlock()
		}()

		if err := s.limiter.Acquire(jobCtx); err != nil {
			if s.cb.OnCompleted != nil {
				s.cb.OnCompleted(profileID, nil, err)
			}
			return
		}
		defer s.limiter.Release()

		runRes, err := s.runner.RunBackup(jobCtx, profileID, trigger, s.cb.OnProgress)
		if s.cb.OnCompleted != nil {
			s.cb.OnCompleted(profileID, runRes, err)
		}
	}()
	return true
}

// CancelProfile cancels a queued or running backup job for profileID.
func (s *Scheduler) CancelProfile(profileID string) bool {
	s.mu.Lock()
	cancel, ok := s.activeJobs[profileID]
	s.mu.Unlock()
	if !ok {
		return false
	}
	cancel()
	return true
}

// CheckMissedSchedules checks all enabled profiles with RunMissedOnStartup=true
// and enqueues any whose previous cron fire time is newer than their last verified backup.
func (s *Scheduler) CheckMissedSchedules(ctx context.Context) int {
	profiles, err := s.store.ListProfiles(ctx)
	if err != nil {
		return 0
	}
	now := s.now()
	enqueued := 0
	for _, p := range profiles {
		if !p.Enabled || !p.RunMissedOnStartup || strings.TrimSpace(p.CronExpr) == "" {
			continue
		}
		lastSuccess, err := s.store.GetLastSuccessfulRun(ctx, p.ID)
		if err != nil {
			continue
		}
		overdue, _, err := IsProfileOverdue(p, lastSuccess, now, s.loc)
		if err != nil || !overdue {
			continue
		}
		if s.Enqueue(p.ID, models.RunTriggerSchedule) {
			enqueued++
		}
	}
	return enqueued
}

// NextRun returns the next scheduled run time for profileID, or nil if not scheduled.
func (s *Scheduler) NextRun(profileID string) *time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	eid, ok := s.entryByID[profileID]
	if !ok {
		return nil
	}
	entry := s.cron.Entry(eid)
	if entry.ID == 0 || entry.Next.IsZero() {
		return nil
	}
	t := entry.Next
	return &t
}

// NextRunMap returns a snapshot mapping profile IDs to their next scheduled fire times.
func (s *Scheduler) NextRunMap() map[string]time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[string]time.Time, len(s.entryByID))
	for pid, eid := range s.entryByID {
		entry := s.cron.Entry(eid)
		if entry.ID != 0 && !entry.Next.IsZero() {
			out[pid] = entry.Next
		}
	}
	return out
}

// IsRunning reports whether profileID is currently queued or running in this scheduler.
func (s *Scheduler) IsRunning(profileID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.activeJobs[profileID]
	return ok
}

// ActiveProfileIDs returns the IDs of all currently queued or running profiles.
func (s *Scheduler) ActiveProfileIDs() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]string, 0, len(s.activeJobs))
	for pid := range s.activeJobs {
		out = append(out, pid)
	}
	return out
}

func (s *Scheduler) watchWakeJump(ctx context.Context) {
	defer s.wg.Done()
	ticker := time.NewTicker(s.wakeInterval)
	defer ticker.Stop()

	lastTick := s.now()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			cur := s.now()
			elapsed := cur.Sub(lastTick)
			lastTick = cur
			if elapsed > s.wakeInterval+wakeJumpThreshold {
				s.CheckMissedSchedules(ctx)
			}
		}
	}
}
