package scheduler

import (
	"fmt"
	"strings"
	"time"

	"github.com/ManveruPL/Database-Backups/internal/models"
	"github.com/robfig/cron/v3"
)

// CronParser parses standard 5-field cron expressions plus descriptors (@daily, @hourly, etc.).
var CronParser = cron.NewParser(cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow | cron.Descriptor)

// ValidateCronExpr returns an error if expr is non-empty and not a valid cron expression.
func ValidateCronExpr(expr string) error {
	trimmed := strings.TrimSpace(expr)
	if trimmed == "" {
		return nil
	}
	if _, err := CronParser.Parse(trimmed); err != nil {
		return fmt.Errorf("invalid cron expression %q: %w", trimmed, err)
	}
	return nil
}

// PreviousFireTime computes the most recent scheduled fire time at or before now.
// It uses adaptive lookback windows up to maxLookback (defaulting to 366 days if <= 0).
func PreviousFireTime(sched cron.Schedule, now time.Time, maxLookback time.Duration) (time.Time, bool) {
	if sched == nil {
		return time.Time{}, false
	}
	if maxLookback <= 0 {
		maxLookback = 366 * 24 * time.Hour
	}

	defaultWindows := []time.Duration{
		time.Hour,
		6 * time.Hour,
		24 * time.Hour,
		7 * 24 * time.Hour,
		35 * 24 * time.Hour,
		366 * 24 * time.Hour,
	}

	var start time.Time
	foundWindow := false
	for _, w := range defaultWindows {
		if w > maxLookback {
			w = maxLookback
		}
		candidate := now.Add(-w)
		first := sched.Next(candidate)
		if !first.IsZero() && !first.After(now) {
			start = first
			foundWindow = true
			break
		}
		if w == maxLookback {
			break
		}
	}
	if !foundWindow {
		return time.Time{}, false
	}

	prev := start
	for i := 0; i < 100000; i++ {
		next := sched.Next(prev)
		if next.IsZero() || next.After(now) {
			return prev, true
		}
		prev = next
	}
	return prev, true
}

// IsProfileOverdue reports whether p missed a scheduled backup at or before now.
// If lastSuccess is nil, p.CreatedAt is used as the baseline so brand-new profiles
// don't spuriously trigger immediately for fire times before they existed.
func IsProfileOverdue(p models.Profile, lastSuccess *models.BackupRun, now time.Time, loc *time.Location) (bool, time.Time, error) {
	if !p.Enabled || !p.RunMissedOnStartup {
		return false, time.Time{}, nil
	}
	expr := strings.TrimSpace(p.CronExpr)
	if expr == "" {
		return false, time.Time{}, nil
	}
	if loc == nil {
		loc = time.Local
	}

	sched, err := CronParser.Parse(expr)
	if err != nil {
		return false, time.Time{}, fmt.Errorf("parse cron expression %q: %w", expr, err)
	}

	localNow := now.In(loc)
	prevFire, ok := PreviousFireTime(sched, localNow, 366*24*time.Hour)
	if !ok {
		return false, time.Time{}, nil
	}

	var baselineStr string
	if lastSuccess != nil && lastSuccess.StartedAt != "" {
		baselineStr = lastSuccess.StartedAt
	} else {
		baselineStr = p.CreatedAt
	}
	if baselineStr == "" {
		return false, prevFire, nil
	}
	baseline, err := time.Parse(time.RFC3339, baselineStr)
	if err != nil {
		return false, prevFire, fmt.Errorf("parse baseline timestamp %q: %w", baselineStr, err)
	}

	return prevFire.After(baseline.In(loc)), prevFire, nil
}
