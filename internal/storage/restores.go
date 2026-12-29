package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/ManveruPL/Database-Backups/internal/models"
	"github.com/google/uuid"
)

const restoreRunSelectColumns = `
	id, operation, source_run_id, source_profile_id, source_file_path,
	target_profile_id, target_label, target_transfer_mode, status, trigger,
	safety_backup_run_id, bytes_processed, tables_count, warnings_json,
	error_message, started_at, finished_at, duration_ms`

func marshalWarningsJSON(warnings []string) (string, error) {
	if len(warnings) == 0 {
		return "[]", nil
	}
	b, err := json.Marshal(warnings)
	if err != nil {
		return "", fmt.Errorf("storage: marshal restore warnings: %w", err)
	}
	return string(b), nil
}

func unmarshalWarningsJSON(raw string) []string {
	if raw == "" || raw == "[]" {
		return []string{}
	}
	var out []string
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return []string{}
	}
	if out == nil {
		return []string{}
	}
	return out
}

func scanRestoreRun(rs rowScanner) (models.RestoreRun, error) {
	var r models.RestoreRun
	var warningsRaw string
	err := rs.Scan(
		&r.ID, &r.Operation, &r.SourceRunID, &r.SourceProfileID, &r.SourceFilePath,
		&r.TargetProfileID, &r.TargetLabel, &r.TargetTransferMode, &r.Status, &r.Trigger,
		&r.SafetyBackupRunID, &r.BytesProcessed, &r.TablesCount, &warningsRaw,
		&r.ErrorMessage, &r.StartedAt, &r.FinishedAt, &r.DurationMs,
	)
	if err != nil {
		return models.RestoreRun{}, err
	}
	r.Warnings = unmarshalWarningsJSON(warningsRaw)
	return r, nil
}

// CreateRestoreRun inserts a new restore_runs audit row.
func (s *Store) CreateRestoreRun(ctx context.Context, r *models.RestoreRun) error {
	if r.ID == "" {
		r.ID = uuid.NewString()
	}
	warningsJSON, err := marshalWarningsJSON(r.Warnings)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `
		INSERT INTO restore_runs (
			id, operation, source_run_id, source_profile_id, source_file_path,
			target_profile_id, target_label, target_transfer_mode, status, trigger,
			safety_backup_run_id, bytes_processed, tables_count, warnings_json,
			error_message, started_at, finished_at, duration_ms
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		r.ID, r.Operation, r.SourceRunID, r.SourceProfileID, r.SourceFilePath,
		r.TargetProfileID, r.TargetLabel, r.TargetTransferMode, r.Status, r.Trigger,
		r.SafetyBackupRunID, r.BytesProcessed, r.TablesCount, warningsJSON,
		r.ErrorMessage, r.StartedAt, r.FinishedAt, r.DurationMs,
	)
	if err != nil {
		return fmt.Errorf("storage: insert restore run: %w", err)
	}
	return nil
}

// UpdateRestoreRun updates the mutable fields of an existing restore_runs row.
func (s *Store) UpdateRestoreRun(ctx context.Context, r *models.RestoreRun) error {
	warningsJSON, err := marshalWarningsJSON(r.Warnings)
	if err != nil {
		return err
	}
	res, err := s.db.ExecContext(ctx, `
		UPDATE restore_runs SET
			target_profile_id = ?, target_label = ?, target_transfer_mode = ?,
			status = ?, safety_backup_run_id = ?, bytes_processed = ?,
			tables_count = ?, warnings_json = ?, error_message = ?,
			finished_at = ?, duration_ms = ?
		WHERE id = ?`,
		r.TargetProfileID, r.TargetLabel, r.TargetTransferMode,
		r.Status, r.SafetyBackupRunID, r.BytesProcessed,
		r.TablesCount, warningsJSON, r.ErrorMessage,
		r.FinishedAt, r.DurationMs, r.ID,
	)
	if err != nil {
		return fmt.Errorf("storage: update restore run: %w", err)
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// GetRestoreRun retrieves a single restore_runs record by ID.
func (s *Store) GetRestoreRun(ctx context.Context, id string) (*models.RestoreRun, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+restoreRunSelectColumns+` FROM restore_runs WHERE id = ?`, id)
	r, err := scanRestoreRun(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("storage: get restore run: %w", err)
	}
	return &r, nil
}

// ListRestoreRuns returns recent restore/verify runs ordered newest-first.
func (s *Store) ListRestoreRuns(ctx context.Context, limit int) ([]models.RestoreRun, error) {
	if limit <= 0 {
		limit = 100
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT `+restoreRunSelectColumns+` FROM restore_runs ORDER BY started_at DESC LIMIT ?`,
		limit,
	)
	if err != nil {
		return nil, fmt.Errorf("storage: list restore runs: %w", err)
	}
	defer rows.Close()

	var out []models.RestoreRun
	for rows.Next() {
		r, err := scanRestoreRun(rows)
		if err != nil {
			return nil, fmt.Errorf("storage: scan restore run: %w", err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("storage: iterate restore runs: %w", err)
	}
	return out, nil
}
