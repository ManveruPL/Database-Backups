package notify

import (
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"
)

// FailureEvent describes a backup failure (or cancellation/test) to deliver to notifiers.
type FailureEvent struct {
	ProfileID    string
	ProfileName  string
	DBTarget     string
	TransferMode string
	Trigger      string
	Status       string
	ErrorMessage string
	Duration     time.Duration
	OccurredAt   time.Time
	Hostname     string
	IsTest       bool
}

func (e FailureEvent) title() string {
	if e.IsTest {
		return fmt.Sprintf("[Database Backups] Test notification — %s", e.ProfileName)
	}
	label := "Backup failed"
	switch e.Status {
	case "cancelled":
		label = "Backup cancelled"
	case "warning":
		label = "Backup warning"
	}
	return fmt.Sprintf("[Database Backups] %s: %s", label, e.ProfileName)
}

func (e FailureEvent) shortSummary() string {
	if e.IsTest {
		return fmt.Sprintf("Test notification from Database Backups on %s.", e.displayHost())
	}
	label := "failed"
	switch e.Status {
	case "cancelled":
		label = "was cancelled"
	case "warning":
		label = "completed with warning"
	}
	return fmt.Sprintf("Backup for %q (%s) %s: %s", e.ProfileName, e.DBTarget, label, e.displayError())
}

func (e FailureEvent) displayHost() string {
	if strings.TrimSpace(e.Hostname) != "" {
		return e.Hostname
	}
	return "unknown host"
}

func (e FailureEvent) displayError() string {
	msg := strings.TrimSpace(e.ErrorMessage)
	if msg == "" {
		return "no error details recorded"
	}
	if len(msg) > 1500 {
		return msg[:1497] + "..."
	}
	return msg
}

func (e FailureEvent) displayTime() string {
	ts := e.OccurredAt
	if ts.IsZero() {
		ts = time.Now().UTC()
	}
	return ts.UTC().Format(time.RFC3339)
}

func (e FailureEvent) displayDuration() string {
	if e.Duration <= 0 {
		return "—"
	}
	return e.Duration.Round(time.Millisecond).String()
}

func validateWebhookURL(rawURL string, allowHTTP bool) error {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return errors.New("webhook URL is required")
	}
	parsed, err := url.Parse(trimmed)
	if err != nil {
		return errors.New("webhook URL is invalid")
	}
	if parsed.Host == "" {
		return errors.New("webhook URL must include a host")
	}
	switch strings.ToLower(parsed.Scheme) {
	case "https":
		return nil
	case "http":
		if allowHTTP {
			return nil
		}
		return errors.New("webhook URL must use https://")
	default:
		return errors.New("webhook URL must use https://")
	}
}

// sanitizeURLError strips any webhook URL or query/token secret from network error text.
func sanitizeURLError(err error, secretURL string) string {
	if err == nil {
		return ""
	}
	msg := err.Error()
	if secretURL != "" {
		msg = strings.ReplaceAll(msg, secretURL, "<redacted-webhook>")
	}
	if parsed, pErr := url.Parse(secretURL); pErr == nil {
		if parsed.RawQuery != "" {
			msg = strings.ReplaceAll(msg, parsed.RawQuery, "<redacted>")
		}
		if parsed.RequestURI() != "" && parsed.RequestURI() != "/" {
			msg = strings.ReplaceAll(msg, parsed.RequestURI(), "<redacted>")
		}
	}
	return msg
}
