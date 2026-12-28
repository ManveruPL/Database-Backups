package storage

import (
	"context"
	"strings"
	"testing"

	"github.com/ManveruPL/Database-Backups/internal/models"
)

func TestNotificationSettingsEncryptionAndPartialUpdates(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t, ":memory:")

	def, err := s.GetNotificationSettings(ctx)
	if err != nil {
		t.Fatalf("GetNotificationSettings defaults: %v", err)
	}
	if def.Enabled || !def.NotifyOnWarnings || def.SMTPPort != 587 || def.SMTPSecurity != "starttls" {
		t.Fatalf("unexpected defaults: %+v", def)
	}

	smtpPass := "smtp-app-password-secret"
	gchatURL := "https://chat.googleapis.com/v1/spaces/AAA/messages?key=k1&token=t1"
	slackURL := "https://hooks.slack.com/services/T00/B00/SECRETTOKEN"

	in := models.NotificationSettings{
		Enabled:           true,
		NotifyOnCancelled: true,
		SMTPEnabled:       true,
		SMTPHost:          "smtp.gmail.com",
		SMTPPort:          465,
		SMTPSecurity:      "tls",
		SMTPUser:          "alerts@example.com",
		SMTPFrom:          "alerts@example.com",
		SMTPTo:            "ops@example.com, dev@example.com",
		GoogleChatEnabled: true,
		SlackEnabled:      true,
	}
	saved, err := s.SaveNotificationSettings(ctx, in, models.NotificationSecretUpdates{
		SMTPPassword:      &smtpPass,
		GoogleChatWebhook: &gchatURL,
		SlackWebhook:      &slackURL,
	})
	if err != nil {
		t.Fatalf("SaveNotificationSettings: %v", err)
	}
	if !saved.HasSMTPPassword || !saved.HasGoogleChatWebhook || !saved.HasSlackWebhook {
		t.Fatalf("expected all Has* flags true: %+v", saved)
	}

	// Ensure plaintext secrets are NOT stored raw in SQLite settings table.
	for _, tc := range []struct {
		key    string
		secret string
	}{
		{keyNotificationsSMTPPassEnc, smtpPass},
		{keyNotificationsGChatEnc, gchatURL},
		{keyNotificationsSlackEnc, slackURL},
	} {
		var raw string
		if err := s.DB().QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, tc.key).Scan(&raw); err != nil {
			t.Fatalf("query raw setting %s: %v", tc.key, err)
		}
		if strings.Contains(raw, tc.secret) {
			t.Fatalf("plaintext secret leaked in SQLite setting %s", tc.key)
		}
	}

	sec, err := s.GetNotificationSecrets(ctx)
	if err != nil {
		t.Fatalf("GetNotificationSecrets: %v", err)
	}
	if sec.SMTPPassword != smtpPass || sec.GoogleChatWebhook != gchatURL || sec.SlackWebhook != slackURL {
		t.Fatalf("decrypted secrets mismatch: %+v", sec)
	}

	// Saving with nil updates must preserve existing secrets.
	saved.SMTPHost = "smtp.office365.com"
	saved2, err := s.SaveNotificationSettings(ctx, saved, models.NotificationSecretUpdates{})
	if err != nil {
		t.Fatalf("SaveNotificationSettings preserve: %v", err)
	}
	if saved2.SMTPHost != "smtp.office365.com" || !saved2.HasSMTPPassword || !saved2.HasGoogleChatWebhook || !saved2.HasSlackWebhook {
		t.Fatalf("unexpected preserved settings: %+v", saved2)
	}

	// Clearing Slack webhook explicitly via empty string pointer.
	empty := ""
	saved3, err := s.SaveNotificationSettings(ctx, saved2, models.NotificationSecretUpdates{
		SlackWebhook: &empty,
	})
	if err != nil {
		t.Fatalf("SaveNotificationSettings clear: %v", err)
	}
	if saved3.HasSlackWebhook || !saved3.HasSMTPPassword || !saved3.HasGoogleChatWebhook {
		t.Fatalf("unexpected Has* after clear: %+v", saved3)
	}
	secAfter, err := s.GetNotificationSecrets(ctx)
	if err != nil {
		t.Fatalf("GetNotificationSecrets after clear: %v", err)
	}
	if secAfter.SlackWebhook != "" || secAfter.SMTPPassword != smtpPass {
		t.Fatalf("unexpected secrets after clear: %+v", secAfter)
	}

	// Saving explicit NotifyOnWarnings=false must persist cleanly.
	saved3.NotifyOnWarnings = false
	saved4, err := s.SaveNotificationSettings(ctx, saved3, models.NotificationSecretUpdates{})
	if err != nil {
		t.Fatalf("SaveNotificationSettings warn false: %v", err)
	}
	if saved4.NotifyOnWarnings {
		t.Fatal("expected NotifyOnWarnings=false to persist")
	}

	// Invalid port and security must be rejected.
	bad := saved3
	bad.SMTPPort = 99999
	if _, err := s.SaveNotificationSettings(ctx, bad, models.NotificationSecretUpdates{}); err == nil {
		t.Fatal("expected error for invalid SMTP port")
	}
	bad.SMTPPort = 587
	bad.SMTPSecurity = "sslv2"
	if _, err := s.SaveNotificationSettings(ctx, bad, models.NotificationSecretUpdates{}); err == nil {
		t.Fatal("expected error for invalid SMTP security")
	}
}
