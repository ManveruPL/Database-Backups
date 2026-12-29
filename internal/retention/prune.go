package retention

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/ManveruPL/Database-Backups/internal/models"
	"github.com/ManveruPL/Database-Backups/internal/storage"
)

// PruneOptions configures retention cleanup behavior.
type PruneOptions struct {
	DryRun               bool
	RequireLatestSuccess bool // true for post-backup hook, false for periodic sweep / manual
	Now                  time.Time
	TryLock              func(profileID string) (release func(), ok bool)
	ManualReason         bool // optional override to tag pruned_reason = 'manual'
}

// validatePathWithinDest ensures filePath resolves strictly inside destDir.
func validatePathWithinDest(destDir, filePath string) error {
	if strings.TrimSpace(destDir) == "" {
		return errors.New("destination directory is empty")
	}
	absDest, err := filepath.Abs(filepath.Clean(destDir))
	if err != nil {
		return fmt.Errorf("resolve destination path: %w", err)
	}
	absFile, err := filepath.Abs(filepath.Clean(filePath))
	if err != nil {
		return fmt.Errorf("resolve backup file path: %w", err)
	}
	rel, err := filepath.Rel(absDest, absFile)
	if err != nil {
		return fmt.Errorf("path %q is outside destination %q: %w", absFile, absDest, err)
	}
	if rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return fmt.Errorf("refusing to touch backup file %q outside destination %q", absFile, absDest)
	}
	return nil
}

// PruneProfile evaluates profile's retention policy and either previews (DryRun) or
// removes expired backup files strictly by stored backup_runs.file_path while recording
// pruned_at and pruned_reason in SQLite.
func PruneProfile(ctx context.Context, store *storage.Store, profile models.Profile, opts PruneOptions) (models.PruneProfileSummary, error) {
	summary := models.PruneProfileSummary{
		ProfileID:   profile.ID,
		ProfileName: profile.Name,
		Candidates:  []models.PruneCandidate{},
	}
	if opts.Now.IsZero() {
		opts.Now = time.Now()
	}
	if !profile.AutoCleanup {
		return summary, nil
	}

	if opts.RequireLatestSuccess {
		recent, err := store.ListRunsByProfile(ctx, profile.ID, 1)
		if err != nil {
			return summary, err
		}
		if len(recent) == 0 || recent[0].Status != models.RunStatusSuccess || !recent[0].CRCVerified {
			return summary, nil
		}
	}

	// Unmounted drive guard: never mark files missing_on_disk when the destination volume is unavailable.
	if err := CheckDestinationRoot(profile.LocalDest); err != nil {
		summary.Skipped = true
		summary.SkipReason = err.Error()
		return summary, nil
	}

	if !opts.DryRun && opts.TryLock != nil {
		release, ok := opts.TryLock(profile.ID)
		if !ok {
			summary.Skipped = true
			summary.SkipReason = "backup currently running"
			return summary, nil
		}
		defer release()
	}

	runs, err := store.ListUnprunedSuccessfulRuns(ctx, profile.ID)
	if err != nil {
		return summary, err
	}

	decisions := EvaluateRetention(profile, runs, opts.Now)
	if len(decisions) == 0 {
		return summary, nil
	}

	prunedAt := opts.Now.UTC().Format(time.RFC3339)
	for _, d := range decisions {
		if ctx.Err() != nil {
			summary.Errors = append(summary.Errors, ctx.Err().Error())
			break
		}

		if d.Run.FilePath != "" {
			if err := validatePathWithinDest(profile.LocalDest, d.Run.FilePath); err != nil {
				summary.Errors = append(summary.Errors, err.Error())
				continue
			}
		}

		reason := d.Reason
		if opts.ManualReason {
			reason = models.PrunedReasonManual
		}

		if opts.DryRun {
			missing := false
			if d.Run.FilePath != "" {
				if _, statErr := os.Stat(d.Run.FilePath); errors.Is(statErr, os.ErrNotExist) {
					missing = true
				}
			}
			candReason := reason
			if missing {
				candReason = models.PrunedReasonMissing
				summary.MissingCount++
			} else {
				summary.ReclaimedBytes += d.Run.BytesWritten
			}
			summary.Candidates = append(summary.Candidates, models.PruneCandidate{
				RunID:         d.Run.ID,
				ProfileID:     profile.ID,
				ProfileName:   profile.Name,
				FilePath:      d.Run.FilePath,
				BytesWritten:  d.Run.BytesWritten,
				StartedAt:     d.Run.StartedAt,
				Reason:        candReason,
				MissingOnDisk: missing,
			})
			continue
		}

		missing := false
		if d.Run.FilePath != "" {
			if err := os.Remove(d.Run.FilePath); err != nil {
				if errors.Is(err, os.ErrNotExist) {
					missing = true
					reason = models.PrunedReasonMissing
				} else {
					summary.Errors = append(summary.Errors, fmt.Sprintf("remove %s: %v", d.Run.FilePath, err))
					continue
				}
			}
		}

		if err := store.MarkRunPruned(ctx, d.Run.ID, prunedAt, reason); err != nil {
			summary.Errors = append(summary.Errors, fmt.Sprintf("mark run %s pruned: %v", d.Run.ID, err))
			continue
		}

		if missing {
			summary.MissingCount++
		} else {
			summary.DeletedCount++
			summary.ReclaimedBytes += d.Run.BytesWritten
		}
		summary.Candidates = append(summary.Candidates, models.PruneCandidate{
			RunID:         d.Run.ID,
			ProfileID:     profile.ID,
			ProfileName:   profile.Name,
			FilePath:      d.Run.FilePath,
			BytesWritten:  d.Run.BytesWritten,
			StartedAt:     d.Run.StartedAt,
			Reason:        reason,
			MissingOnDisk: missing,
		})
	}

	return summary, nil
}

// PruneAllProfiles runs retention cleanup across all configured profiles, isolating per-profile errors.
func PruneAllProfiles(ctx context.Context, store *storage.Store, opts PruneOptions) (*models.PruneSummary, error) {
	if opts.Now.IsZero() {
		opts.Now = time.Now()
	}
	profiles, err := store.ListProfiles(ctx)
	if err != nil {
		return nil, err
	}

	out := &models.PruneSummary{
		DryRun:      opts.DryRun,
		Profiles:    make([]models.PruneProfileSummary, 0, len(profiles)),
		CompletedAt: opts.Now.UTC().Format(time.RFC3339),
	}

	for _, p := range profiles {
		ps, pErr := PruneProfile(ctx, store, p, opts)
		if pErr != nil {
			ps.Errors = append(ps.Errors, pErr.Error())
		}
		out.Profiles = append(out.Profiles, ps)
		out.TotalDeleted += ps.DeletedCount
		out.TotalMissing += ps.MissingCount
		out.TotalReclaimedBytes += ps.ReclaimedBytes
	}

	return out, nil
}
