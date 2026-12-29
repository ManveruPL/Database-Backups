package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/ManveruPL/Database-Backups/internal/crypto"
	_ "modernc.org/sqlite"
)

// Store wraps the SQLite database connection and secret vault.
type Store struct {
	db          *sql.DB
	vault       *crypto.Vault
	lockDir     string
	tempLockDir bool
}

const (
	// EnvDBPath overrides the default SQLite database location when set.
	EnvDBPath = "DATABASE_BACKUPS_DB"
	// ServiceModeMarker marks a system data directory initialized for shared UI/CLI/service access.
	ServiceModeMarker = ".service-mode"
)

// SystemDataDir returns the OS-conventional shared data directory for system service mode.
func SystemDataDir() string {
	switch runtime.GOOS {
	case "windows":
		base := os.Getenv("PROGRAMDATA")
		if base == "" {
			base = `C:\ProgramData`
		}
		return filepath.Join(base, "DatabaseBackups")
	case "darwin":
		return "/Library/Application Support/DatabaseBackups"
	default:
		return "/var/lib/database-backups"
	}
}

// DefaultKeyPath returns the shared service vault key path alongside the database file.
func DefaultKeyPath(dbPath string) string {
	return filepath.Join(filepath.Dir(dbPath), crypto.KeyFileName)
}

// DefaultDBPath returns the OS-conventional path for backups.db.
// Resolution order:
// 1. DATABASE_BACKUPS_DB environment variable.
// 2. Shared SystemDataDir()/backups.db when .service-mode marker exists and vault.key is readable.
// 3. Per-user OS app data directory.
func DefaultDBPath() (string, error) {
	if env := strings.TrimSpace(os.Getenv(EnvDBPath)); env != "" {
		return env, nil
	}

	sysDir := SystemDataDir()
	markerPath := filepath.Join(sysDir, ServiceModeMarker)
	keyPath := filepath.Join(sysDir, crypto.KeyFileName)
	if _, err := os.Stat(markerPath); err == nil {
		if f, oErr := os.Open(keyPath); oErr == nil {
			_ = f.Close()
			return filepath.Join(sysDir, "backups.db"), nil
		}
	}

	switch runtime.GOOS {
	case "windows":
		base := os.Getenv("LOCALAPPDATA")
		if base == "" {
			var err error
			base, err = os.UserCacheDir()
			if err != nil {
				return "", fmt.Errorf("storage: resolve LOCALAPPDATA: %w", err)
			}
		}
		return filepath.Join(base, "DatabaseBackups", "backups.db"), nil
	case "darwin":
		cfg, err := os.UserConfigDir()
		if err != nil {
			return "", fmt.Errorf("storage: resolve config dir: %w", err)
		}
		return filepath.Join(cfg, "DatabaseBackups", "backups.db"), nil
	default:
		cfg, err := os.UserConfigDir()
		if err != nil {
			return "", fmt.Errorf("storage: resolve config dir: %w", err)
		}
		return filepath.Join(cfg, "database-backups", "backups.db"), nil
	}
}

// DefaultSaltPath returns the passphrase vault salt path alongside the database file.
func DefaultSaltPath(dbPath string) string {
	return filepath.Join(filepath.Dir(dbPath), "vault.salt")
}

func buildSQLiteDSN(dbPath string) (string, bool, error) {
	if dbPath == ":memory:" {
		return "file::memory:?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)", true, nil
	}
	absPath, err := filepath.Abs(dbPath)
	if err != nil {
		return "", false, fmt.Errorf("storage: resolve db path: %w", err)
	}
	slash := filepath.ToSlash(absPath)
	if !strings.HasPrefix(slash, "/") {
		slash = "/" + slash
	}
	u := url.URL{
		Scheme:   "file",
		Path:     slash,
		RawQuery: "_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)",
	}
	return u.String(), false, nil
}

// Open opens (and migrates) the SQLite database at dbPath, applying required PRAGMAs
// on every pooled connection and sweeping stale 'running' records left by crashes.
func Open(dbPath string, vault *crypto.Vault) (*Store, error) {
	if vault == nil {
		return nil, errors.New("storage: vault cannot be nil")
	}

	dsn, isMemory, err := buildSQLiteDSN(dbPath)
	if err != nil {
		return nil, err
	}
	if !isMemory {
		if err := os.MkdirAll(filepath.Dir(dbPath), 0o700); err != nil {
			return nil, fmt.Errorf("storage: create database directory: %w", err)
		}
	}

	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("storage: open sqlite: %w", err)
	}
	if isMemory {
		db.SetMaxOpenConns(1)
	} else {
		db.SetMaxOpenConns(4)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	var fk int
	if err := db.QueryRowContext(ctx, "PRAGMA foreign_keys;").Scan(&fk); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("storage: check foreign_keys pragma: %w", err)
	}
	if fk != 1 {
		_ = db.Close()
		return nil, errors.New("storage: PRAGMA foreign_keys is not enabled")
	}

	var lockDir string
	var tempLockDir bool
	if isMemory {
		lockDir, err = os.MkdirTemp("", "netivo-locks-*")
		if err != nil {
			_ = db.Close()
			return nil, fmt.Errorf("storage: create temp lock dir: %w", err)
		}
		tempLockDir = true
	} else {
		lockDir = filepath.Join(filepath.Dir(dbPath), "locks")
	}

	s := &Store{db: db, vault: vault, lockDir: lockDir, tempLockDir: tempLockDir}
	if err := s.migrate(ctx); err != nil {
		_ = s.Close()
		return nil, err
	}
	if _, err := s.RecoverStaleRuns(ctx); err != nil {
		_ = s.Close()
		return nil, err
	}
	return s, nil
}

// Close closes the underlying SQLite connection pool and cleans up temporary lock dirs.
func (s *Store) Close() error {
	if s == nil {
		return nil
	}
	var err error
	if s.db != nil {
		err = s.db.Close()
	}
	if s.tempLockDir && s.lockDir != "" {
		_ = os.RemoveAll(s.lockDir)
	}
	return err
}

// LockDir returns the directory used for cross-process profile lockfiles.
func (s *Store) LockDir() string {
	if s == nil {
		return ""
	}
	return s.lockDir
}

// DB exposes the underlying *sql.DB for diagnostics and tests.
func (s *Store) DB() *sql.DB {
	return s.db
}

// RecoverStaleRuns marks any leftover 'running' backup_runs and restore_runs rows as 'failed'
// (for example after an unexpected crash or power loss).
func (s *Store) RecoverStaleRuns(ctx context.Context) (int64, error) {
	now := time.Now().UTC().Format(time.RFC3339)
	res, err := s.db.ExecContext(ctx, `
		UPDATE backup_runs
		SET status = 'failed',
		    error_message = CASE
		        WHEN error_message IS NULL OR error_message = '' THEN 'Backup interrupted by application shutdown or crash'
		        ELSE error_message
		    END,
		    finished_at = ?
		WHERE status = 'running'`,
		now,
	)
	if err != nil {
		return 0, fmt.Errorf("storage: recover stale runs: %w", err)
	}
	n, _ := res.RowsAffected()

	rRes, err := s.db.ExecContext(ctx, `
		UPDATE restore_runs
		SET status = 'failed',
		    error_message = CASE
		        WHEN error_message IS NULL OR error_message = '' THEN 'Restore/verification interrupted by application shutdown or crash'
		        ELSE error_message
		    END,
		    finished_at = ?
		WHERE status = 'running'`,
		now,
	)
	if err != nil {
		return n, fmt.Errorf("storage: recover stale restore runs: %w", err)
	}
	rn, _ := rRes.RowsAffected()
	return n + rn, nil
}

type migration struct {
	version int
	sql     string
}

var migrations = []migration{
	{
		version: 1,
		sql: `
CREATE TABLE IF NOT EXISTS profiles (
	id TEXT PRIMARY KEY,
	name TEXT NOT NULL UNIQUE,
	enabled INTEGER NOT NULL DEFAULT 1,
	db_engine TEXT NOT NULL DEFAULT 'mysql',
	db_host TEXT NOT NULL DEFAULT '127.0.0.1',
	db_port INTEGER NOT NULL DEFAULT 3306,
	db_name TEXT NOT NULL,
	db_user TEXT NOT NULL,
	db_password_enc BLOB,
	transfer_mode TEXT NOT NULL DEFAULT 'ssh_stream'
		CHECK (transfer_mode IN ('ssh_stream','ssh_sftp','direct')),
	ssh_host TEXT NOT NULL DEFAULT '',
	ssh_port INTEGER NOT NULL DEFAULT 22,
	ssh_user TEXT NOT NULL DEFAULT '',
	ssh_auth_type TEXT NOT NULL DEFAULT 'password',
	ssh_password_enc BLOB,
	ssh_key_path TEXT NOT NULL DEFAULT '',
	ssh_key_passphrase_enc BLOB,
	ssh_host_key_fingerprint TEXT NOT NULL DEFAULT '',
	ssh_remote_tmp TEXT NOT NULL DEFAULT '',
	local_dest TEXT NOT NULL,
	gzip_level INTEGER NOT NULL DEFAULT 3
		CHECK (gzip_level BETWEEN 1 AND 9),
	dump_routines INTEGER NOT NULL DEFAULT 0,
	dump_triggers INTEGER NOT NULL DEFAULT 1,
	dump_events INTEGER NOT NULL DEFAULT 0,
	cron_expr TEXT NOT NULL DEFAULT '',
	run_missed_on_startup INTEGER NOT NULL DEFAULT 1,
	retention_count INTEGER NOT NULL DEFAULT 14,
	timeout_seconds INTEGER NOT NULL DEFAULT 1800,
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS backup_runs (
	id TEXT PRIMARY KEY,
	profile_id TEXT NOT NULL,
	status TEXT NOT NULL CHECK (status IN ('running','success','failed','cancelled')),
	trigger TEXT NOT NULL CHECK (trigger IN ('manual','schedule','cli')),
	transfer_mode TEXT NOT NULL,
	file_path TEXT NOT NULL DEFAULT '',
	bytes_written INTEGER NOT NULL DEFAULT 0,
	crc_verified INTEGER NOT NULL DEFAULT 0,
	error_message TEXT NOT NULL DEFAULT '',
	started_at TEXT NOT NULL,
	finished_at TEXT NOT NULL DEFAULT '',
	duration_ms INTEGER NOT NULL DEFAULT 0,
	pruned_at TEXT NOT NULL DEFAULT '',
	FOREIGN KEY (profile_id) REFERENCES profiles(id) ON DELETE CASCADE
);

CREATE INDEX IF NOT EXISTS idx_backup_runs_profile_started
	ON backup_runs(profile_id, started_at DESC);

CREATE TABLE IF NOT EXISTS settings (
	key TEXT PRIMARY KEY,
	value TEXT NOT NULL
);
`,
	},
	{
		version: 2,
		sql: `
ALTER TABLE profiles ADD COLUMN size_change_warn_percent INTEGER NOT NULL DEFAULT 20
	CHECK (size_change_warn_percent >= 0 AND size_change_warn_percent <= 1000);
ALTER TABLE backup_runs ADD COLUMN warning_message TEXT NOT NULL DEFAULT '';
`,
	},
	{
		version: 3,
		sql: `
ALTER TABLE profiles ADD COLUMN auto_cleanup INTEGER NOT NULL DEFAULT 1;
ALTER TABLE profiles ADD COLUMN retention_mode TEXT NOT NULL DEFAULT 'count'
	CHECK (retention_mode IN ('days','count','both','gfs'));
ALTER TABLE profiles ADD COLUMN retention_days INTEGER NOT NULL DEFAULT 30;
ALTER TABLE profiles ADD COLUMN retention_min_keep INTEGER NOT NULL DEFAULT 1;
ALTER TABLE profiles ADD COLUMN retention_gfs_json TEXT NOT NULL DEFAULT '';

-- Preserve existing "0 = Keep All" profiles without surprise deletions after upgrade.
UPDATE profiles SET auto_cleanup = 0 WHERE retention_count = 0;

ALTER TABLE backup_runs ADD COLUMN pruned_reason TEXT NOT NULL DEFAULT '';
`,
	},
	{
		version: 4,
		sql: `
CREATE TABLE IF NOT EXISTS restore_runs (
	id TEXT PRIMARY KEY,
	operation TEXT NOT NULL CHECK (operation IN ('verify_file','test_restore','restore')),
	source_run_id TEXT NOT NULL DEFAULT '',
	source_profile_id TEXT NOT NULL DEFAULT '',
	source_file_path TEXT NOT NULL,
	target_profile_id TEXT NOT NULL DEFAULT '',
	target_label TEXT NOT NULL DEFAULT '',
	target_transfer_mode TEXT NOT NULL DEFAULT '',
	status TEXT NOT NULL CHECK (status IN ('running','success','failed','cancelled')),
	trigger TEXT NOT NULL CHECK (trigger IN ('manual','cli')),
	safety_backup_run_id TEXT NOT NULL DEFAULT '',
	bytes_processed INTEGER NOT NULL DEFAULT 0,
	tables_count INTEGER NOT NULL DEFAULT 0,
	warnings_json TEXT NOT NULL DEFAULT '[]',
	error_message TEXT NOT NULL DEFAULT '',
	started_at TEXT NOT NULL,
	finished_at TEXT NOT NULL DEFAULT '',
	duration_ms INTEGER NOT NULL DEFAULT 0
);

CREATE INDEX IF NOT EXISTS idx_restore_runs_started
	ON restore_runs(started_at DESC);
`,
	},
}

func (s *Store) migrate(ctx context.Context) error {
	if _, err := s.db.ExecContext(ctx, `
		CREATE TABLE IF NOT EXISTS schema_migrations (
			version INTEGER PRIMARY KEY,
			applied_at TEXT NOT NULL
		)`); err != nil {
		return fmt.Errorf("storage: create schema_migrations: %w", err)
	}

	for _, m := range migrations {
		var exists int
		err := s.db.QueryRowContext(ctx, `SELECT 1 FROM schema_migrations WHERE version = ?`, m.version).Scan(&exists)
		if err == nil {
			continue
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("storage: check migration %d: %w", m.version, err)
		}

		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			return fmt.Errorf("storage: begin migration %d: %w", m.version, err)
		}
		if _, err := tx.ExecContext(ctx, m.sql); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("storage: apply migration %d: %w", m.version, err)
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO schema_migrations (version, applied_at) VALUES (?, ?)`,
			m.version, time.Now().UTC().Format(time.RFC3339),
		); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("storage: record migration %d: %w", m.version, err)
		}
		if err := tx.Commit(); err != nil {
			return fmt.Errorf("storage: commit migration %d: %w", m.version, err)
		}
	}
	return nil
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
