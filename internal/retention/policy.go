package retention

import (
	"fmt"
	"time"

	"github.com/ManveruPL/Database-Backups/internal/models"
)

// PruneDecision pairs a backup run selected for deletion with its retention reason.
type PruneDecision struct {
	Run    models.BackupRun
	Reason string
}

// EvaluateRetention computes which verified, unpruned backup runs should be removed
// according to profile's retention rules relative to now.
//
// Input runs must be ordered newest-first (started_at DESC).
// Runs at indices 0 .. profile.RetentionMinKeep-1 are unconditionally protected.
func EvaluateRetention(profile models.Profile, runs []models.BackupRun, now time.Time) []PruneDecision {
	if !profile.AutoCleanup || len(runs) == 0 {
		return nil
	}

	minKeep := profile.RetentionMinKeep
	if minKeep < 0 {
		minKeep = 0
	}

	var decisions []PruneDecision
	switch profile.RetentionMode {
	case models.RetentionModeDays:
		if profile.RetentionDays <= 0 {
			return nil
		}
		maxAge := time.Duration(profile.RetentionDays) * 24 * time.Hour
		for i, r := range runs {
			if i < minKeep {
				continue
			}
			ts, ok := parseRunTime(r.StartedAt)
			if !ok {
				continue
			}
			if now.Sub(ts) > maxAge {
				decisions = append(decisions, PruneDecision{Run: r, Reason: models.PrunedReasonAge})
			}
		}

	case models.RetentionModeCount:
		if profile.RetentionCount <= 0 {
			return nil
		}
		for i, r := range runs {
			if i < minKeep {
				continue
			}
			if i >= profile.RetentionCount {
				decisions = append(decisions, PruneDecision{Run: r, Reason: models.PrunedReasonCount})
			}
		}

	case models.RetentionModeBoth:
		maxAge := time.Duration(profile.RetentionDays) * 24 * time.Hour
		for i, r := range runs {
			if i < minKeep {
				continue
			}
			if profile.RetentionDays > 0 {
				if ts, ok := parseRunTime(r.StartedAt); ok && now.Sub(ts) > maxAge {
					decisions = append(decisions, PruneDecision{Run: r, Reason: models.PrunedReasonAge})
					continue
				}
			}
			if profile.RetentionCount > 0 && i >= profile.RetentionCount {
				decisions = append(decisions, PruneDecision{Run: r, Reason: models.PrunedReasonCount})
			}
		}

	case models.RetentionModeGFS:
		gfs := profile.RetentionGFS
		if gfs == nil || (gfs.Daily <= 0 && gfs.Weekly <= 0 && gfs.Monthly <= 0) {
			return nil
		}
		loc := now.Location()
		if loc == nil {
			loc = time.Local
		}
		keptDays := make(map[string]struct{})
		keptWeeks := make(map[string]struct{})
		keptMonths := make(map[string]struct{})

		for i, r := range runs {
			ts, ok := parseRunTime(r.StartedAt)
			if !ok {
				// Never delete a run with an unparseable timestamp for GFS rules.
				continue
			}
			localTS := ts.In(loc)
			dayKey := localTS.Format("2006-01-02")
			isoYear, isoWeek := localTS.ISOWeek()
			weekKey := fmt.Sprintf("%04d-W%02d", isoYear, isoWeek)
			monthKey := localTS.Format("2006-01")

			keep := false
			if gfs.Daily > 0 {
				if _, exists := keptDays[dayKey]; !exists && len(keptDays) < gfs.Daily {
					keptDays[dayKey] = struct{}{}
					keep = true
				}
			}
			if gfs.Weekly > 0 {
				if _, exists := keptWeeks[weekKey]; !exists && len(keptWeeks) < gfs.Weekly {
					keptWeeks[weekKey] = struct{}{}
					keep = true
				}
			}
			if gfs.Monthly > 0 {
				if _, exists := keptMonths[monthKey]; !exists && len(keptMonths) < gfs.Monthly {
					keptMonths[monthKey] = struct{}{}
					keep = true
				}
			}

			if !keep && i >= minKeep {
				decisions = append(decisions, PruneDecision{Run: r, Reason: models.PrunedReasonGFS})
			}
		}
	}

	return decisions
}

func parseRunTime(raw string) (time.Time, bool) {
	if raw == "" {
		return time.Time{}, false
	}
	t, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		return time.Time{}, false
	}
	return t, true
}
