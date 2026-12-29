package storage

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/ManveruPL/Database-Backups/internal/models"
)

func TestRestoreRunsMigrationAndCRUD(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t, ":memory:")

	var applied int
	if err := s.DB().QueryRowContext(ctx, `SELECT 1 FROM schema_migrations WHERE version = 4`).Scan(&applied); err != nil {
		t.Fatalf("expected migration v4 recorded: %v", err)
	}

	older := &models.RestoreRun{
		Operation:          models.RestoreOpVerifyFile,
		SourceFilePath:     `D:\Backups\site\a.sql.gz`,
		Status:             models.RunStatusRunning,
		Trigger:            models.RunTriggerManual,
		Warnings:           []string{"Contains DEFINER clauses"},
		StartedAt:          time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC).Format(time.RFC3339),
	}
	if err := s.CreateRestoreRun(ctx, older); err != nil {
		t.Fatalf("CreateRestoreRun older: %v", err)
	}
	if older.ID == "" {
		t.Fatal("expected generated UUID id for restore run")
	}

	// Update older run with completion metadata and multiple warnings.
	older.Status = models.RunStatusSuccess
	older.BytesProcessed = 4096
	older.TablesCount = 12
	older.Warnings = []string{"Contains DEFINER clauses", "MariaDB sandbox header detected"}
	older.FinishedAt = time.Date(2026, 12, 28, 10, 0, 2, 0, time.UTC).Format(time.RFC3339)
	older.DurationMs = 2000
	if err := s.UpdateRestoreRun(ctx, older); err != nil {
		t.Fatalf("UpdateRestoreRun: %v", err)
	}

	got, err := s.GetRestoreRun(ctx, older.ID)
	if err != nil {
		t.Fatalf("GetRestoreRun: %v", err)
	}
	if !reflect.DeepEqual(got.Warnings, older.Warnings) {
		t.Fatalf("warnings mismatch: got %v, want %v", got.Warnings, older.Warnings)
	}
	if got.TablesCount != 12 || got.BytesProcessed != 4096 || got.Status != models.RunStatusSuccess {
		t.Fatalf("unexpected fetched restore run: %+v", got)
	}

	newer := &models.RestoreRun{
		Operation:          models.RestoreOpRestore,
		SourceRunID:        "src-run-1",
		SourceProfileID:    "src-prof-1",
		SourceFilePath:     `D:\Backups\site\b.sql.gz`,
		TargetProfileID:    "dst-prof-2",
		TargetLabel:        "user@host:3306/wp_staging (via ssh_stream)",
		TargetTransferMode: models.TransferModeSSHStream,
		Status:             models.RunStatusSuccess,
		Trigger:            models.RunTriggerCLI,
		SafetyBackupRunID:  "safe-1",
		BytesProcessed:     8192,
		TablesCount:        15,
		StartedAt:          time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC).Format(time.RFC3339),
	}
	if err := s.CreateRestoreRun(ctx, newer); err != nil {
		t.Fatalf("CreateRestoreRun newer: %v", err)
	}

	list, err := s.ListRestoreRuns(ctx, 10)
	if err != nil {
		t.Fatalf("ListRestoreRuns: %v", err)
	}
	if len(list) != 2 {
		t.Fatalf("expected 2 restore runs, got %d", len(list))
	}
	if list[0].ID != newer.ID || list[1].ID != older.ID {
		t.Fatalf("expected newest-first ordering, got [%s, %s]", list[0].ID, list[1].ID)
	}
	if list[0].SafetyBackupRunID != "safe-1" {
		t.Fatalf("expected safetyBackupRunId 'safe-1', got %q", list[0].SafetyBackupRunID)
	}
	if list[0].Warnings == nil {
		t.Fatal("expected non-nil empty Warnings slice")
	}

	if _, err := s.GetRestoreRun(ctx, "does-not-exist"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
	if err := s.UpdateRestoreRun(ctx, &models.RestoreRun{ID: "does-not-exist"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound on update, got %v", err)
	}
}

func TestRecoverStaleRunsIncludesRestoreRuns(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t, ":memory:")

	p := sampleProfile("Recovery Site")
	created, err := s.CreateProfile(ctx, &p, models.ProfileSecrets{})
	if err != nil {
		t.Fatalf("CreateProfile: %v", err)
	}

	bRun := &models.BackupRun{
		ProfileID:    created.ID,
		Status:       models.RunStatusRunning,
		Trigger:      models.RunTriggerManual,
		TransferMode: models.TransferModeSSHStream,
		StartedAt:    time.Now().UTC().Format(time.RFC3339),
	}
	if err := s.CreateRun(ctx, bRun); err != nil {
		t.Fatalf("CreateRun: %v", err)
	}

	rRun := &models.RestoreRun{
		Operation:      models.RestoreOpTestRestore,
		SourceFilePath: `D:\Backups\site\a.sql.gz`,
		Status:         models.RunStatusRunning,
		Trigger:        models.RunTriggerManual,
		StartedAt:      time.Now().UTC().Format(time.RFC3339),
	}
	if err := s.CreateRestoreRun(ctx, rRun); err != nil {
		t.Fatalf("CreateRestoreRun: %v", err)
	}

	recovered, err := s.RecoverStaleRuns(ctx)
	if err != nil {
		t.Fatalf("RecoverStaleRuns: %v", err)
	}
	if recovered != 2 {
		t.Fatalf("expected 2 recovered rows, got %d", recovered)
	}

	gotB, err := s.GetRun(ctx, bRun.ID)
	if err != nil {
		t.Fatalf("GetRun: %v", err)
	}
	if gotB.Status != models.RunStatusFailed || gotB.FinishedAt == "" || gotB.ErrorMessage == "" {
		t.Fatalf("expected failed backup run with finishedAt and message, got %+v", gotB)
	}

	gotR, err := s.GetRestoreRun(ctx, rRun.ID)
	if err != nil {
		t.Fatalf("GetRestoreRun: %v", err)
	}
	if gotR.Status != models.RunStatusFailed || gotR.FinishedAt == "" || gotR.ErrorMessage == "" {
		t.Fatalf("expected failed restore run with finishedAt and message, got %+v", gotR)
	}
}
