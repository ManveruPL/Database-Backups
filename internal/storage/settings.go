package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/ManveruPL/Database-Backups/internal/models"
)

// GetSetting reads a JSON-encoded setting value into dest.
// Returns (false, nil) if the key does not exist.
func (s *Store) GetSetting(ctx context.Context, key string, dest any) (bool, error) {
	var raw string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, key).Scan(&raw)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return false, nil
		}
		return false, fmt.Errorf("storage: get setting %q: %w", key, err)
	}
	if err := json.Unmarshal([]byte(raw), dest); err != nil {
		return false, fmt.Errorf("storage: decode setting %q: %w", key, err)
	}
	return true, nil
}

// SetSetting writes a JSON-encoded setting value (upsert).
func (s *Store) SetSetting(ctx context.Context, key string, val any) error {
	raw, err := json.Marshal(val)
	if err != nil {
		return fmt.Errorf("storage: encode setting %q: %w", key, err)
	}
	_, err = s.db.ExecContext(ctx, `
		INSERT INTO settings (key, value) VALUES (?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value`,
		key, string(raw),
	)
	if err != nil {
		return fmt.Errorf("storage: save setting %q: %w", key, err)
	}
	return nil
}

// GetAppSettings returns global application settings merged with defaults.
func (s *Store) GetAppSettings(ctx context.Context) (models.AppSettings, error) {
	cfg := models.DefaultAppSettings()
	if _, err := s.GetSetting(ctx, "max_concurrent_jobs", &cfg.MaxConcurrentJobs); err != nil {
		return cfg, err
	}
	if cfg.MaxConcurrentJobs < 1 {
		cfg.MaxConcurrentJobs = 1
	}
	if _, err := s.GetSetting(ctx, "min_free_disk_gb", &cfg.MinFreeDiskGB); err != nil {
		return cfg, err
	}
	if cfg.MinFreeDiskGB < 0 {
		cfg.MinFreeDiskGB = 0
	}
	if _, err := s.GetSetting(ctx, "hard_stop_on_low_disk", &cfg.HardStopOnLowDisk); err != nil {
		return cfg, err
	}
	if _, err := s.GetSetting(ctx, "mysqldump_path", &cfg.MysqldumpPath); err != nil {
		return cfg, err
	}
	if _, err := s.GetSetting(ctx, "start_minimized", &cfg.StartMinimized); err != nil {
		return cfg, err
	}
	if _, err := s.GetSetting(ctx, "start_on_login", &cfg.StartOnLogin); err != nil {
		return cfg, err
	}
	if _, err := s.GetSetting(ctx, "auto_cleanup_sweep_enabled", &cfg.AutoCleanupSweepEnabled); err != nil {
		return cfg, err
	}
	if _, err := s.GetSetting(ctx, "cleanup_cron", &cfg.CleanupCron); err != nil {
		return cfg, err
	}
	return cfg, nil
}

// SaveAppSettings persists all global application settings.
func (s *Store) SaveAppSettings(ctx context.Context, cfg models.AppSettings) error {
	if cfg.MaxConcurrentJobs < 1 {
		return errors.New("storage: max_concurrent_jobs must be at least 1")
	}
	if cfg.MinFreeDiskGB < 0 {
		return errors.New("storage: min_free_disk_gb cannot be negative")
	}
	pairs := []struct {
		k string
		v any
	}{
		{"max_concurrent_jobs", cfg.MaxConcurrentJobs},
		{"min_free_disk_gb", cfg.MinFreeDiskGB},
		{"hard_stop_on_low_disk", cfg.HardStopOnLowDisk},
		{"mysqldump_path", cfg.MysqldumpPath},
		{"start_minimized", cfg.StartMinimized},
		{"start_on_login", cfg.StartOnLogin},
		{"auto_cleanup_sweep_enabled", cfg.AutoCleanupSweepEnabled},
		{"cleanup_cron", cfg.CleanupCron},
	}
	for _, pair := range pairs {
		if err := s.SetSetting(ctx, pair.k, pair.v); err != nil {
			return err
		}
	}
	return nil
}
