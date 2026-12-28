package storage

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"

	"github.com/ManveruPL/Database-Backups/internal/models"
)

const (
	keyNotificationsConfig      = "notifications_config"
	keyNotificationsSMTPPassEnc = "notifications_smtp_password_enc"
	keyNotificationsGChatEnc    = "notifications_gchat_webhook_enc"
	keyNotificationsSlackEnc    = "notifications_slack_webhook_enc"
)

type storedNotificationConfig struct {
	Enabled           bool   `json:"enabled"`
	NotifyOnCancelled bool   `json:"notifyOnCancelled"`
	NotifyOnWarnings  *bool  `json:"notifyOnWarnings,omitempty"`
	SMTPEnabled       bool   `json:"smtpEnabled"`
	SMTPHost          string `json:"smtpHost"`
	SMTPPort          int    `json:"smtpPort"`
	SMTPSecurity      string `json:"smtpSecurity"`
	SMTPUser          string `json:"smtpUser"`
	SMTPFrom          string `json:"smtpFrom"`
	SMTPTo            string `json:"smtpTo"`
	GoogleChatEnabled bool   `json:"googleChatEnabled"`
	SlackEnabled      bool   `json:"slackEnabled"`
}

func (s *Store) getEncryptedStringSetting(ctx context.Context, key string) (encoded string, exists bool, err error) {
	ok, err := s.GetSetting(ctx, key, &encoded)
	if err != nil {
		return "", false, err
	}
	if !ok || encoded == "" {
		return "", false, nil
	}
	return encoded, true, nil
}

func (s *Store) setEncryptedStringSetting(ctx context.Context, key, plaintext string) (bool, error) {
	if plaintext == "" {
		return false, s.SetSetting(ctx, key, "")
	}
	blob, err := s.vault.Encrypt(plaintext)
	if err != nil {
		return false, fmt.Errorf("storage: encrypt setting %q: %w", key, err)
	}
	return true, s.SetSetting(ctx, key, base64.StdEncoding.EncodeToString(blob))
}

func (s *Store) decryptStringSetting(ctx context.Context, key string) (string, error) {
	encoded, ok, err := s.getEncryptedStringSetting(ctx, key)
	if err != nil || !ok {
		return "", err
	}
	blob, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return "", fmt.Errorf("storage: decode encrypted setting %q: %w", key, err)
	}
	plain, err := s.vault.Decrypt(blob)
	if err != nil {
		return "", fmt.Errorf("storage: decrypt setting %q: %w", key, err)
	}
	return plain, nil
}

// GetNotificationSettings loads notification configuration merged with defaults
// and populates Has* flags without exposing any raw secrets.
func (s *Store) GetNotificationSettings(ctx context.Context) (models.NotificationSettings, error) {
	out := models.DefaultNotificationSettings()
	var cfg storedNotificationConfig
	ok, err := s.GetSetting(ctx, keyNotificationsConfig, &cfg)
	if err != nil {
		return out, err
	}
	if ok {
		out.Enabled = cfg.Enabled
		out.NotifyOnCancelled = cfg.NotifyOnCancelled
		if cfg.NotifyOnWarnings != nil {
			out.NotifyOnWarnings = *cfg.NotifyOnWarnings
		}
		out.SMTPEnabled = cfg.SMTPEnabled
		out.SMTPHost = cfg.SMTPHost
		if cfg.SMTPPort > 0 {
			out.SMTPPort = cfg.SMTPPort
		}
		if cfg.SMTPSecurity != "" {
			out.SMTPSecurity = cfg.SMTPSecurity
		}
		out.SMTPUser = cfg.SMTPUser
		out.SMTPFrom = cfg.SMTPFrom
		out.SMTPTo = cfg.SMTPTo
		out.GoogleChatEnabled = cfg.GoogleChatEnabled
		out.SlackEnabled = cfg.SlackEnabled
	}

	_, hasSMTP, err := s.getEncryptedStringSetting(ctx, keyNotificationsSMTPPassEnc)
	if err != nil {
		return out, err
	}
	_, hasGChat, err := s.getEncryptedStringSetting(ctx, keyNotificationsGChatEnc)
	if err != nil {
		return out, err
	}
	_, hasSlack, err := s.getEncryptedStringSetting(ctx, keyNotificationsSlackEnc)
	if err != nil {
		return out, err
	}

	out.HasSMTPPassword = hasSMTP
	out.HasGoogleChatWebhook = hasGChat
	out.HasSlackWebhook = hasSlack
	return out, nil
}

// GetNotificationSecrets decrypts and returns notification credentials in memory.
func (s *Store) GetNotificationSecrets(ctx context.Context) (models.NotificationSecrets, error) {
	smtpPass, err := s.decryptStringSetting(ctx, keyNotificationsSMTPPassEnc)
	if err != nil {
		return models.NotificationSecrets{}, err
	}
	gchatHook, err := s.decryptStringSetting(ctx, keyNotificationsGChatEnc)
	if err != nil {
		return models.NotificationSecrets{}, err
	}
	slackHook, err := s.decryptStringSetting(ctx, keyNotificationsSlackEnc)
	if err != nil {
		return models.NotificationSecrets{}, err
	}
	return models.NotificationSecrets{
		SMTPPassword:      smtpPass,
		GoogleChatWebhook: gchatHook,
		SlackWebhook:      slackHook,
	}, nil
}

// SaveNotificationSettings validates and saves notification configuration along with
// optional encrypted secret updates (nil = keep, "" = clear, non-empty = replace).
func (s *Store) SaveNotificationSettings(ctx context.Context, cfg models.NotificationSettings, updates models.NotificationSecretUpdates) (models.NotificationSettings, error) {
	if cfg.SMTPPort == 0 {
		cfg.SMTPPort = 587
	}
	if cfg.SMTPPort < 1 || cfg.SMTPPort > 65535 {
		return cfg, fmt.Errorf("storage: SMTP port must be between 1 and 65535, got %d", cfg.SMTPPort)
	}
	cfg.SMTPSecurity = strings.ToLower(strings.TrimSpace(cfg.SMTPSecurity))
	if cfg.SMTPSecurity == "" {
		cfg.SMTPSecurity = "starttls"
	}
	switch cfg.SMTPSecurity {
	case "starttls", "tls", "none":
	default:
		return cfg, errors.New(`storage: SMTP security must be "starttls", "tls", or "none"`)
	}

	notifyWarnings := cfg.NotifyOnWarnings
	stored := storedNotificationConfig{
		Enabled:           cfg.Enabled,
		NotifyOnCancelled: cfg.NotifyOnCancelled,
		NotifyOnWarnings:  &notifyWarnings,
		SMTPEnabled:       cfg.SMTPEnabled,
		SMTPHost:          strings.TrimSpace(cfg.SMTPHost),
		SMTPPort:          cfg.SMTPPort,
		SMTPSecurity:      cfg.SMTPSecurity,
		SMTPUser:          strings.TrimSpace(cfg.SMTPUser),
		SMTPFrom:          strings.TrimSpace(cfg.SMTPFrom),
		SMTPTo:            strings.TrimSpace(cfg.SMTPTo),
		GoogleChatEnabled: cfg.GoogleChatEnabled,
		SlackEnabled:      cfg.SlackEnabled,
	}
	if err := s.SetSetting(ctx, keyNotificationsConfig, stored); err != nil {
		return cfg, err
	}

	if updates.SMTPPassword != nil {
		if _, err := s.setEncryptedStringSetting(ctx, keyNotificationsSMTPPassEnc, *updates.SMTPPassword); err != nil {
			return cfg, err
		}
	}
	if updates.GoogleChatWebhook != nil {
		if _, err := s.setEncryptedStringSetting(ctx, keyNotificationsGChatEnc, strings.TrimSpace(*updates.GoogleChatWebhook)); err != nil {
			return cfg, err
		}
	}
	if updates.SlackWebhook != nil {
		if _, err := s.setEncryptedStringSetting(ctx, keyNotificationsSlackEnc, strings.TrimSpace(*updates.SlackWebhook)); err != nil {
			return cfg, err
		}
	}
	return s.GetNotificationSettings(ctx)
}
