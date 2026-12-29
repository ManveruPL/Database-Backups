package retention

import (
	"context"
	"errors"
	"os"
	"time"

	"github.com/ManveruPL/Database-Backups/internal/models"
	"github.com/ManveruPL/Database-Backups/internal/storage"
)

// PruneResult summarizes a retention pruning pass.
type PruneResult struct {
	PrunedRunIDs []string
	DeletedFiles []string
	MissingFiles []string
	Errors       []error
}

// PruneProfile keeps only the newest retentionCount verified successful backups
// for profileID, deleting older backup files strictly by stored backup_runs.file_path
// and recording pruned_at in SQLite.
//
// Safety rules:
//   - retentionCount <= 0 keeps all backups (no pruning).
//   - Never prunes if the most recent run did not finish with status='success' and crc_verified=true.
func PruneProfile(ctx context.Context, store *storage.Store, profileID string, retentionCount int) (*PruneResult, error) {
	result := &PruneResult{}
	if retentionCount <= 0 {
		return result, nil
	}

	recent, err := store.ListRunsByProfile(ctx, profileID, 1)
	if err != nil {
		return result, err
	}
	if len(recent) == 0 || recent[0].Status != models.RunStatusSuccess || !recent[0].CRCVerified {
		return result, nil
	}

	runs, err := store.ListUnprunedSuccessfulRuns(ctx, profileID)
	if err != nil {
		return result, err
	}
	if len(runs) <= retentionCount {
		return result, nil
	}

	now := time.Now().UTC().Format(time.RFC3339)
	for _, r := range runs[retentionCount:] {
		if r.FilePath != "" {
			if err := os.Remove(r.FilePath); err != nil {
				if errors.Is(err, os.ErrNotExist) {
					result.MissingFiles = append(result.MissingFiles, r.FilePath)
				} else {
					result.Errors = append(result.Errors, err)
					continue
				}
			} else {
				result.DeletedFiles = append(result.DeletedFiles, r.FilePath)
			}
		}
		if err := store.MarkRunPruned(ctx, r.ID, now, models.PrunedReasonCount); err != nil {
			result.Errors = append(result.Errors, err)
			continue
		}
		result.PrunedRunIDs = append(result.PrunedRunIDs, r.ID)
	}
	return result, nil
}
