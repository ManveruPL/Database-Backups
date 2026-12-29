package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/ManveruPL/Database-Backups/internal/models"
)

const runSelectColumns = `
	id, profile_id, status, trigger, transfer_mode, file_path,
	bytes_written, crc_verified, error_message, warning_message, started_at, finished_at, duration_ms, pruned_at, pruned_reason`

func scanRun(rs rowScanner) (models.BackupRun, error) {
	var r models.BackupRun
	var crc int
	err := rs.Scan(
		&r.ID, &r.ProfileID, &r.Status, &r.Trigger, &r.TransferMode, &r.FilePath,
		&r.BytesWritten, &crc, &r.ErrorMessage, &r.WarningMessage, &r.StartedAt, &r.FinishedAt, &r.DurationMs, &r.PrunedAt, &r.PrunedReason,
	)
	if err != nil {
		return models.BackupRun{}, err
	}
	r.CRCVerified = crc == 1
	return r, nil
}

// CreateRun inserts a new backup_runs row.
func (s *Store) CreateRun(ctx context.Context, r *models.BackupRun) error {
	if r.ID == "" {
		r.ID = uuid.NewString()
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO backup_runs (
			id, profile_id, status, trigger, transfer_mode, file_path,
			bytes_written, crc_verified, error_message, warning_message, started_at, finished_at, duration_ms, pruned_at, pruned_reason
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		r.ID, r.ProfileID, r.Status, r.Trigger, r.TransferMode, r.FilePath,
		r.BytesWritten, boolToInt(r.CRCVerified), r.ErrorMessage, r.WarningMessage, r.StartedAt, r.FinishedAt, r.DurationMs, r.PrunedAt, r.PrunedReason,
	)
	if err != nil {
		return fmt.Errorf("storage: insert backup run: %w", err)
	}
	return nil
}

// UpdateRun updates the mutable fields of an existing backup_runs row.
func (s *Store) UpdateRun(ctx context.Context, r *models.BackupRun) error {
	res, err := s.db.ExecContext(ctx, `
		UPDATE backup_runs SET
			status = ?, file_path = ?, bytes_written = ?, crc_verified = ?,
			error_message = ?, warning_message = ?, finished_at = ?, duration_ms = ?, pruned_at = ?, pruned_reason = ?
		WHERE id = ?`,
		r.Status, r.FilePath, r.BytesWritten, boolToInt(r.CRCVerified),
		r.ErrorMessage, r.WarningMessage, r.FinishedAt, r.DurationMs, r.PrunedAt, r.PrunedReason, r.ID,
	)
	if err != nil {
		return fmt.Errorf("storage: update backup run: %w", err)
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// GetRun retrieves a single backup run by ID.
func (s *Store) GetRun(ctx context.Context, id string) (*models.BackupRun, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+runSelectColumns+` FROM backup_runs WHERE id = ?`, id)
	r, err := scanRun(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("storage: get backup run: %w", err)
	}
	return &r, nil
}

// ListRunsByProfile lists recent runs for a specific profile ordered newest-first.
func (s *Store) ListRunsByProfile(ctx context.Context, profileID string, limit int) ([]models.BackupRun, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT `+runSelectColumns+` FROM backup_runs WHERE profile_id = ? ORDER BY started_at DESC LIMIT ?`,
		profileID, limit,
	)
	if err != nil {
		return nil, fmt.Errorf("storage: list runs by profile: %w", err)
	}
	defer rows.Close()
	return collectRuns(rows)
}

// ListRecentRuns lists recent runs across all profiles ordered newest-first.
func (s *Store) ListRecentRuns(ctx context.Context, limit int) ([]models.BackupRun, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT `+runSelectColumns+` FROM backup_runs ORDER BY started_at DESC LIMIT ?`,
		limit,
	)
	if err != nil {
		return nil, fmt.Errorf("storage: list recent runs: %w", err)
	}
	defer rows.Close()
	return collectRuns(rows)
}

// GetLastSuccessfulRun returns the newest verified successful backup run for a profile.
// Returns (nil, nil) if no verified successful run exists.
func (s *Store) GetLastSuccessfulRun(ctx context.Context, profileID string) (*models.BackupRun, error) {
	row := s.db.QueryRowContext(ctx,
		`SELECT `+runSelectColumns+`
		 FROM backup_runs
		 WHERE profile_id = ? AND status = 'success' AND crc_verified = 1
		 ORDER BY started_at DESC LIMIT 1`,
		profileID,
	)
	r, err := scanRun(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("storage: get last successful run: %w", err)
	}
	return &r, nil
}

// ListRecentSuccessfulRuns returns up to limit newest verified successful runs for profileID
// (including pruned runs so historical sizes remain available for anomaly baselines),
// excluding excludeRunID when non-empty.
func (s *Store) ListRecentSuccessfulRuns(ctx context.Context, profileID, excludeRunID string, limit int) ([]models.BackupRun, error) {
	if limit <= 0 {
		limit = 5
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT `+runSelectColumns+`
		 FROM backup_runs
		 WHERE profile_id = ? AND status = 'success' AND crc_verified = 1 AND bytes_written > 0 AND id != ?
		 ORDER BY started_at DESC LIMIT ?`,
		profileID, excludeRunID, limit,
	)
	if err != nil {
		return nil, fmt.Errorf("storage: list recent successful runs: %w", err)
	}
	defer rows.Close()
	return collectRuns(rows)
}

// ListUnprunedSuccessfulRuns returns all verified, unpruned successful runs for a profile ordered newest-first.
func (s *Store) ListUnprunedSuccessfulRuns(ctx context.Context, profileID string) ([]models.BackupRun, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT `+runSelectColumns+`
		 FROM backup_runs
		 WHERE profile_id = ? AND status = 'success' AND crc_verified = 1 AND pruned_at = ''
		 ORDER BY started_at DESC`,
		profileID,
	)
	if err != nil {
		return nil, fmt.Errorf("storage: list unpruned successful runs: %w", err)
	}
	defer rows.Close()
	return collectRuns(rows)
}

// MarkRunPruned records when a backup file was intentionally removed by retention pruning and why.
func (s *Store) MarkRunPruned(ctx context.Context, runID, prunedAt, reason string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE backup_runs SET pruned_at = ?, pruned_reason = ? WHERE id = ?`, prunedAt, reason, runID)
	if err != nil {
		return fmt.Errorf("storage: mark run pruned: %w", err)
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func collectRuns(rows *sql.Rows) ([]models.BackupRun, error) {
	var out []models.BackupRun
	for rows.Next() {
		r, err := scanRun(rows)
		if err != nil {
			return nil, fmt.Errorf("storage: scan backup run: %w", err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("storage: iterate backup runs: %w", err)
	}
	return out, nil
}
