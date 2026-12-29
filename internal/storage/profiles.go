package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/ManveruPL/Database-Backups/internal/models"
	"github.com/google/uuid"
)

// ErrNotFound is returned when a requested record does not exist.
var ErrNotFound = errors.New("storage: record not found")

// ValidateProfile checks required fields and safe values on a backup profile.
func ValidateProfile(p *models.Profile) error {
	if p == nil {
		return errors.New("profile is nil")
	}
	if strings.TrimSpace(p.Name) == "" {
		return errors.New("profile name is required")
	}
	if strings.TrimSpace(p.DBName) == "" {
		return errors.New("database name is required")
	}
	if strings.HasPrefix(p.DBName, "-") || strings.ContainsAny(p.DBName, "\x00\r\n") {
		return errors.New("database name cannot start with '-' or contain control characters")
	}
	if strings.TrimSpace(p.DBUser) == "" {
		return errors.New("database user is required")
	}
	if strings.TrimSpace(p.LocalDest) == "" {
		return errors.New("local destination directory is required")
	}
	switch p.TransferMode {
	case models.TransferModeSSHStream, models.TransferModeSSHSFTP, models.TransferModeDirect:
	default:
		return fmt.Errorf("invalid transfer mode %q (expected ssh_stream, ssh_sftp, or direct)", p.TransferMode)
	}
	if p.GzipLevel < 1 || p.GzipLevel > 9 {
		return fmt.Errorf("gzip level must be between 1 and 9, got %d", p.GzipLevel)
	}
	if p.DBPort < 1 || p.DBPort > 65535 {
		return fmt.Errorf("database port must be between 1 and 65535, got %d", p.DBPort)
	}
	switch p.RetentionMode {
	case models.RetentionModeDays, models.RetentionModeCount, models.RetentionModeBoth, models.RetentionModeGFS:
	default:
		return fmt.Errorf("invalid retention mode %q (expected days, count, both, or gfs)", p.RetentionMode)
	}
	if p.RetentionDays < 0 {
		return fmt.Errorf("retention days cannot be negative, got %d", p.RetentionDays)
	}
	if p.RetentionCount < 0 {
		return fmt.Errorf("retention count cannot be negative, got %d", p.RetentionCount)
	}
	if p.RetentionMinKeep < 0 {
		return fmt.Errorf("retention min keep cannot be negative, got %d", p.RetentionMinKeep)
	}
	if p.RetentionMode == models.RetentionModeGFS && p.RetentionGFS == nil {
		return errors.New("retention GFS settings are required for gfs mode")
	}
	if p.RetentionGFS != nil {
		if p.RetentionGFS.Daily < 0 || p.RetentionGFS.Weekly < 0 || p.RetentionGFS.Monthly < 0 {
			return fmt.Errorf("retention GFS values cannot be negative, got %+v", *p.RetentionGFS)
		}
	}
	if p.SizeChangeWarnPercent < 0 || p.SizeChangeWarnPercent > 1000 {
		return fmt.Errorf("size change warning percent must be between 0 and 1000, got %d", p.SizeChangeWarnPercent)
	}
	if p.TimeoutSeconds < 1 {
		return fmt.Errorf("timeout seconds must be positive, got %d", p.TimeoutSeconds)
	}
	if p.TransferMode != models.TransferModeDirect {
		if strings.TrimSpace(p.SSHHost) == "" {
			return errors.New("SSH host is required for SSH transfer modes")
		}
		if p.SSHPort < 1 || p.SSHPort > 65535 {
			return fmt.Errorf("SSH port must be between 1 and 65535, got %d", p.SSHPort)
		}
		if strings.TrimSpace(p.SSHUser) == "" {
			return errors.New("SSH user is required for SSH transfer modes")
		}
		switch p.SSHAuthType {
		case models.SSHAuthPassword, models.SSHAuthKey:
		default:
			return fmt.Errorf("invalid SSH auth type %q (expected password or key)", p.SSHAuthType)
		}
	}
	return nil
}

func applyProfileDefaults(p *models.Profile) {
	if p.DBEngine == "" {
		p.DBEngine = "mysql"
	}
	if p.DBHost == "" {
		p.DBHost = "127.0.0.1"
	}
	if p.DBPort == 0 {
		p.DBPort = 3306
	}
	if p.TransferMode == "" {
		p.TransferMode = models.TransferModeSSHStream
	}
	if p.SSHPort == 0 {
		p.SSHPort = 22
	}
	if p.SSHAuthType == "" {
		p.SSHAuthType = models.SSHAuthPassword
	}
	if p.GzipLevel == 0 {
		p.GzipLevel = 3
	}
	if p.RetentionMode == "" {
		p.RetentionMode = models.RetentionModeCount
	}
	if p.TimeoutSeconds == 0 {
		p.TimeoutSeconds = 1800
	}
}

func marshalRetentionGFS(gfs *models.RetentionGFS) (string, error) {
	if gfs == nil {
		return "", nil
	}
	raw, err := json.Marshal(gfs)
	if err != nil {
		return "", fmt.Errorf("storage: encode retention_gfs_json: %w", err)
	}
	return string(raw), nil
}

func unmarshalRetentionGFS(raw string) (*models.RetentionGFS, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	var gfs models.RetentionGFS
	if err := json.Unmarshal([]byte(raw), &gfs); err != nil {
		return nil, fmt.Errorf("storage: decode retention_gfs_json: %w", err)
	}
	return &gfs, nil
}

// CreateProfile inserts a new profile with AES-256-GCM encrypted secrets.
func (s *Store) CreateProfile(ctx context.Context, p *models.Profile, secrets models.ProfileSecrets) (*models.Profile, error) {
	cp := *p
	applyProfileDefaults(&cp)
	if err := ValidateProfile(&cp); err != nil {
		return nil, fmt.Errorf("storage: invalid profile: %w", err)
	}
	if cp.ID == "" {
		cp.ID = uuid.NewString()
	}
	now := time.Now().UTC().Format(time.RFC3339)
	cp.CreatedAt = now
	cp.UpdatedAt = now

	dbPassEnc, err := s.vault.Encrypt(secrets.DBPassword)
	if err != nil {
		return nil, fmt.Errorf("storage: encrypt db password: %w", err)
	}
	sshPassEnc, err := s.vault.Encrypt(secrets.SSHPassword)
	if err != nil {
		return nil, fmt.Errorf("storage: encrypt ssh password: %w", err)
	}
	sshKeyPassEnc, err := s.vault.Encrypt(secrets.SSHKeyPassphrase)
	if err != nil {
		return nil, fmt.Errorf("storage: encrypt ssh key passphrase: %w", err)
	}
	gfsJSON, err := marshalRetentionGFS(cp.RetentionGFS)
	if err != nil {
		return nil, err
	}

	_, err = s.db.ExecContext(ctx, `
		INSERT INTO profiles (
			id, name, enabled, db_engine, db_host, db_port, db_name, db_user, db_password_enc,
			transfer_mode, ssh_host, ssh_port, ssh_user, ssh_auth_type, ssh_password_enc,
			ssh_key_path, ssh_key_passphrase_enc, ssh_host_key_fingerprint, ssh_remote_tmp,
			local_dest, gzip_level, dump_routines, dump_triggers, dump_events,
			cron_expr, run_missed_on_startup,
			auto_cleanup, retention_mode, retention_days, retention_count, retention_min_keep, retention_gfs_json,
			size_change_warn_percent, timeout_seconds,
			created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		cp.ID, cp.Name, boolToInt(cp.Enabled), cp.DBEngine, cp.DBHost, cp.DBPort, cp.DBName, cp.DBUser, dbPassEnc,
		cp.TransferMode, cp.SSHHost, cp.SSHPort, cp.SSHUser, cp.SSHAuthType, sshPassEnc,
		cp.SSHKeyPath, sshKeyPassEnc, cp.SSHHostKeyFingerprint, cp.SSHRemoteTmp,
		cp.LocalDest, cp.GzipLevel, boolToInt(cp.DumpRoutines), boolToInt(cp.DumpTriggers), boolToInt(cp.DumpEvents),
		cp.CronExpr, boolToInt(cp.RunMissedOnStartup),
		boolToInt(cp.AutoCleanup), cp.RetentionMode, cp.RetentionDays, cp.RetentionCount, cp.RetentionMinKeep, gfsJSON,
		cp.SizeChangeWarnPercent, cp.TimeoutSeconds,
		cp.CreatedAt, cp.UpdatedAt,
	)
	if err != nil {
		return nil, fmt.Errorf("storage: insert profile: %w", err)
	}

	cp.HasDBPassword = len(dbPassEnc) > 0
	cp.HasSSHPassword = len(sshPassEnc) > 0
	cp.HasSSHKeyPassphrase = len(sshKeyPassEnc) > 0
	return &cp, nil
}

// UpdateProfile updates profile metadata and optionally updates/clears secrets.
// Existing encrypted secret blobs are preserved when the corresponding SecretUpdates field is nil.
func (s *Store) UpdateProfile(ctx context.Context, p *models.Profile, updates models.SecretUpdates) (*models.Profile, error) {
	cp := *p
	applyProfileDefaults(&cp)
	if cp.ID == "" {
		return nil, errors.New("storage: profile id is required for update")
	}
	if err := ValidateProfile(&cp); err != nil {
		return nil, fmt.Errorf("storage: invalid profile: %w", err)
	}

	var curDBPass, curSSHPass, curSSHKeyPass []byte
	var createdAt string
	err := s.db.QueryRowContext(ctx, `
		SELECT db_password_enc, ssh_password_enc, ssh_key_passphrase_enc, created_at
		FROM profiles WHERE id = ?`, cp.ID,
	).Scan(&curDBPass, &curSSHPass, &curSSHKeyPass, &createdAt)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("storage: load existing profile secrets: %w", err)
	}

	if updates.DBPassword != nil {
		curDBPass, err = s.vault.Encrypt(*updates.DBPassword)
		if err != nil {
			return nil, fmt.Errorf("storage: encrypt db password: %w", err)
		}
	}
	if updates.SSHPassword != nil {
		curSSHPass, err = s.vault.Encrypt(*updates.SSHPassword)
		if err != nil {
			return nil, fmt.Errorf("storage: encrypt ssh password: %w", err)
		}
	}
	if updates.SSHKeyPassphrase != nil {
		curSSHKeyPass, err = s.vault.Encrypt(*updates.SSHKeyPassphrase)
		if err != nil {
			return nil, fmt.Errorf("storage: encrypt ssh key passphrase: %w", err)
		}
	}

	gfsJSON, err := marshalRetentionGFS(cp.RetentionGFS)
	if err != nil {
		return nil, err
	}

	cp.CreatedAt = createdAt
	cp.UpdatedAt = time.Now().UTC().Format(time.RFC3339)

	_, err = s.db.ExecContext(ctx, `
		UPDATE profiles SET
			name = ?, enabled = ?, db_engine = ?, db_host = ?, db_port = ?, db_name = ?, db_user = ?, db_password_enc = ?,
			transfer_mode = ?, ssh_host = ?, ssh_port = ?, ssh_user = ?, ssh_auth_type = ?, ssh_password_enc = ?,
			ssh_key_path = ?, ssh_key_passphrase_enc = ?, ssh_host_key_fingerprint = ?, ssh_remote_tmp = ?,
			local_dest = ?, gzip_level = ?, dump_routines = ?, dump_triggers = ?, dump_events = ?,
			cron_expr = ?, run_missed_on_startup = ?,
			auto_cleanup = ?, retention_mode = ?, retention_days = ?, retention_count = ?, retention_min_keep = ?, retention_gfs_json = ?,
			size_change_warn_percent = ?, timeout_seconds = ?,
			updated_at = ?
		WHERE id = ?`,
		cp.Name, boolToInt(cp.Enabled), cp.DBEngine, cp.DBHost, cp.DBPort, cp.DBName, cp.DBUser, curDBPass,
		cp.TransferMode, cp.SSHHost, cp.SSHPort, cp.SSHUser, cp.SSHAuthType, curSSHPass,
		cp.SSHKeyPath, curSSHKeyPass, cp.SSHHostKeyFingerprint, cp.SSHRemoteTmp,
		cp.LocalDest, cp.GzipLevel, boolToInt(cp.DumpRoutines), boolToInt(cp.DumpTriggers), boolToInt(cp.DumpEvents),
		cp.CronExpr, boolToInt(cp.RunMissedOnStartup),
		boolToInt(cp.AutoCleanup), cp.RetentionMode, cp.RetentionDays, cp.RetentionCount, cp.RetentionMinKeep, gfsJSON,
		cp.SizeChangeWarnPercent, cp.TimeoutSeconds,
		cp.UpdatedAt, cp.ID,
	)
	if err != nil {
		return nil, fmt.Errorf("storage: update profile: %w", err)
	}

	cp.HasDBPassword = len(curDBPass) > 0
	cp.HasSSHPassword = len(curSSHPass) > 0
	cp.HasSSHKeyPassphrase = len(curSSHKeyPass) > 0
	return &cp, nil
}

// UpdateHostKeyFingerprint pins or resets the SHA-256 SSH host key fingerprint for a profile.
func (s *Store) UpdateHostKeyFingerprint(ctx context.Context, id, fingerprint string) error {
	now := time.Now().UTC().Format(time.RFC3339)
	res, err := s.db.ExecContext(ctx,
		`UPDATE profiles SET ssh_host_key_fingerprint = ?, updated_at = ? WHERE id = ?`,
		fingerprint, now, id,
	)
	if err != nil {
		return fmt.Errorf("storage: update host key fingerprint: %w", err)
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

const profileSelectColumns = `
	id, name, enabled, db_engine, db_host, db_port, db_name, db_user,
	CASE WHEN db_password_enc IS NOT NULL AND length(db_password_enc) > 0 THEN 1 ELSE 0 END,
	transfer_mode, ssh_host, ssh_port, ssh_user, ssh_auth_type,
	CASE WHEN ssh_password_enc IS NOT NULL AND length(ssh_password_enc) > 0 THEN 1 ELSE 0 END,
	ssh_key_path,
	CASE WHEN ssh_key_passphrase_enc IS NOT NULL AND length(ssh_key_passphrase_enc) > 0 THEN 1 ELSE 0 END,
	ssh_host_key_fingerprint, ssh_remote_tmp, local_dest, gzip_level,
	dump_routines, dump_triggers, dump_events, cron_expr, run_missed_on_startup,
	auto_cleanup, retention_mode, retention_days, retention_count, retention_min_keep, retention_gfs_json,
	size_change_warn_percent, timeout_seconds, created_at, updated_at`

type rowScanner interface {
	Scan(dest ...any) error
}

func scanProfile(rs rowScanner) (models.Profile, error) {
	var p models.Profile
	var enabled, hasDBPass, hasSSHPass, hasSSHKeyPass, routines, triggers, events, runMissed, autoCleanup int
	var gfsJSON string
	err := rs.Scan(
		&p.ID, &p.Name, &enabled, &p.DBEngine, &p.DBHost, &p.DBPort, &p.DBName, &p.DBUser,
		&hasDBPass,
		&p.TransferMode, &p.SSHHost, &p.SSHPort, &p.SSHUser, &p.SSHAuthType,
		&hasSSHPass,
		&p.SSHKeyPath,
		&hasSSHKeyPass,
		&p.SSHHostKeyFingerprint, &p.SSHRemoteTmp, &p.LocalDest, &p.GzipLevel,
		&routines, &triggers, &events, &p.CronExpr, &runMissed,
		&autoCleanup, &p.RetentionMode, &p.RetentionDays, &p.RetentionCount, &p.RetentionMinKeep, &gfsJSON,
		&p.SizeChangeWarnPercent, &p.TimeoutSeconds, &p.CreatedAt, &p.UpdatedAt,
	)
	if err != nil {
		return models.Profile{}, err
	}
	gfs, err := unmarshalRetentionGFS(gfsJSON)
	if err != nil {
		return models.Profile{}, err
	}
	p.Enabled = enabled == 1
	p.HasDBPassword = hasDBPass == 1
	p.HasSSHPassword = hasSSHPass == 1
	p.HasSSHKeyPassphrase = hasSSHKeyPass == 1
	p.DumpRoutines = routines == 1
	p.DumpTriggers = triggers == 1
	p.DumpEvents = events == 1
	p.RunMissedOnStartup = runMissed == 1
	p.AutoCleanup = autoCleanup == 1
	p.RetentionGFS = gfs
	return p, nil
}

// GetProfile fetches a single profile by its UUID id.
func (s *Store) GetProfile(ctx context.Context, id string) (*models.Profile, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+profileSelectColumns+` FROM profiles WHERE id = ?`, id)
	p, err := scanProfile(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("storage: get profile: %w", err)
	}
	return &p, nil
}

// GetProfileByName fetches a single profile by its unique display name.
func (s *Store) GetProfileByName(ctx context.Context, name string) (*models.Profile, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+profileSelectColumns+` FROM profiles WHERE name = ?`, name)
	p, err := scanProfile(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("storage: get profile by name: %w", err)
	}
	return &p, nil
}

// GetProfileByIDOrName looks up a profile first by UUID id, then by exact name.
func (s *Store) GetProfileByIDOrName(ctx context.Context, key string) (*models.Profile, error) {
	p, err := s.GetProfile(ctx, key)
	if err == nil {
		return p, nil
	}
	if !errors.Is(err, ErrNotFound) {
		return nil, err
	}
	return s.GetProfileByName(ctx, key)
}

// GetProfileSecrets decrypts and returns the profile's stored credentials in memory.
func (s *Store) GetProfileSecrets(ctx context.Context, id string) (models.ProfileSecrets, error) {
	var dbPassEnc, sshPassEnc, sshKeyPassEnc []byte
	err := s.db.QueryRowContext(ctx,
		`SELECT db_password_enc, ssh_password_enc, ssh_key_passphrase_enc FROM profiles WHERE id = ?`, id,
	).Scan(&dbPassEnc, &sshPassEnc, &sshKeyPassEnc)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return models.ProfileSecrets{}, ErrNotFound
		}
		return models.ProfileSecrets{}, fmt.Errorf("storage: load secrets: %w", err)
	}
	dbPass, err := s.vault.Decrypt(dbPassEnc)
	if err != nil {
		return models.ProfileSecrets{}, fmt.Errorf("storage: decrypt db password: %w", err)
	}
	sshPass, err := s.vault.Decrypt(sshPassEnc)
	if err != nil {
		return models.ProfileSecrets{}, fmt.Errorf("storage: decrypt ssh password: %w", err)
	}
	sshKeyPass, err := s.vault.Decrypt(sshKeyPassEnc)
	if err != nil {
		return models.ProfileSecrets{}, fmt.Errorf("storage: decrypt ssh key passphrase: %w", err)
	}
	return models.ProfileSecrets{
		DBPassword:       dbPass,
		SSHPassword:      sshPass,
		SSHKeyPassphrase: sshKeyPass,
	}, nil
}

// ListProfiles returns all profiles ordered alphabetically by name.
func (s *Store) ListProfiles(ctx context.Context) ([]models.Profile, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+profileSelectColumns+` FROM profiles ORDER BY name ASC`)
	if err != nil {
		return nil, fmt.Errorf("storage: list profiles: %w", err)
	}
	defer rows.Close()

	var out []models.Profile
	for rows.Next() {
		p, err := scanProfile(rows)
		if err != nil {
			return nil, fmt.Errorf("storage: scan profile: %w", err)
		}
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("storage: iterate profiles: %w", err)
	}
	return out, nil
}

// DeleteProfile deletes a profile by immutable UUID id (cascading to backup_runs).
func (s *Store) DeleteProfile(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM profiles WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("storage: delete profile: %w", err)
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}
