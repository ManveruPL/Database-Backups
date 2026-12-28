package notify

import (
	"context"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/ManveruPL/Database-Backups/internal/models"
	"github.com/ManveruPL/Database-Backups/internal/storage"
)

const defaultHTTPTimeout = 15 * time.Second

// Dispatcher sends failure notifications across configured SMTP, Google Workspace Chat, and Slack channels.
type Dispatcher struct {
	store             *storage.Store
	httpClient        *http.Client
	allowInsecureHTTP bool
}

// NewDispatcher constructs a Dispatcher backed by store with strict HTTPS webhook enforcement.
func NewDispatcher(store *storage.Store) *Dispatcher {
	return &Dispatcher{
		store: store,
		httpClient: &http.Client{
			Timeout: defaultHTTPTimeout,
		},
	}
}

// NewTestDispatcher constructs a Dispatcher permitting http:// webhook URLs for local tests.
func NewTestDispatcher(store *storage.Store, client *http.Client) *Dispatcher {
	if client == nil {
		client = &http.Client{Timeout: defaultHTTPTimeout}
	}
	return &Dispatcher{
		store:             store,
		httpClient:        client,
		allowInsecureHTTP: true,
	}
}

func currentHostname() string {
	h, err := os.Hostname()
	if err != nil {
		return "unknown"
	}
	return h
}

// NotifyFailure loads stored notification settings and dispatches ev to every enabled channel.
// Individual channel failures are isolated so one broken channel never blocks the others.
func (d *Dispatcher) NotifyFailure(ctx context.Context, ev FailureEvent) []models.NotificationChannelResult {
	if d == nil || d.store == nil {
		return nil
	}
	cfg, err := d.store.GetNotificationSettings(ctx)
	if err != nil || !cfg.Enabled {
		return nil
	}
	if ev.Status == models.RunStatusCancelled && !cfg.NotifyOnCancelled && !ev.IsTest {
		return nil
	}
	if ev.Status == "warning" && !cfg.NotifyOnWarnings && !ev.IsTest {
		return nil
	}
	sec, err := d.store.GetNotificationSecrets(ctx)
	if err != nil {
		return []models.NotificationChannelResult{{
			Channel: "notifications",
			Success: false,
			Message: "Failed to decrypt notification credentials: " + err.Error(),
		}}
	}
	if ev.Hostname == "" {
		ev.Hostname = currentHostname()
	}
	if ev.OccurredAt.IsZero() {
		ev.OccurredAt = time.Now().UTC()
	}
	return d.dispatch(ctx, cfg, sec, ev, "enabled")
}

// SendTest delivers a synthetic test alert to the specified channel ("smtp", "google_chat", "slack", or "all").
func (d *Dispatcher) SendTest(
	ctx context.Context,
	cfg models.NotificationSettings,
	sec models.NotificationSecrets,
	channel string,
) []models.NotificationChannelResult {
	ev := FailureEvent{
		ProfileID:    "test-profile",
		ProfileName:  "Test Profile",
		DBTarget:     "wp_user@127.0.0.1:3306/wp_example",
		TransferMode: models.TransferModeSSHStream,
		Trigger:      models.RunTriggerManual,
		Status:       models.RunStatusFailed,
		ErrorMessage: "This is a test alert from Database Backups. No action is required.",
		Duration:     4200 * time.Millisecond,
		OccurredAt:   time.Now().UTC(),
		Hostname:     currentHostname(),
		IsTest:       true,
	}
	target := strings.ToLower(strings.TrimSpace(channel))
	if target == "" {
		target = "all"
	}
	return d.dispatch(ctx, cfg, sec, ev, target)
}

func (d *Dispatcher) dispatch(
	ctx context.Context,
	cfg models.NotificationSettings,
	sec models.NotificationSecrets,
	ev FailureEvent,
	target string,
) []models.NotificationChannelResult {
	want := func(name string, enabled bool) bool {
		switch target {
		case "enabled":
			return enabled
		case "all":
			return enabled
		default:
			return target == name
		}
	}

	var results []models.NotificationChannelResult
	if want("smtp", cfg.SMTPEnabled) {
		if err := sendSMTP(ctx, cfg, sec.SMTPPassword, ev); err != nil {
			results = append(results, models.NotificationChannelResult{Channel: "smtp", Success: false, Message: err.Error()})
		} else {
			results = append(results, models.NotificationChannelResult{Channel: "smtp", Success: true, Message: "Email sent successfully"})
		}
	}
	if want("google_chat", cfg.GoogleChatEnabled) {
		if err := sendGoogleChat(ctx, d.httpClient, sec.GoogleChatWebhook, d.allowInsecureHTTP, ev); err != nil {
			results = append(results, models.NotificationChannelResult{Channel: "google_chat", Success: false, Message: err.Error()})
		} else {
			results = append(results, models.NotificationChannelResult{Channel: "google_chat", Success: true, Message: "Google Workspace Chat alert delivered"})
		}
	}
	if want("slack", cfg.SlackEnabled) {
		if err := sendSlack(ctx, d.httpClient, sec.SlackWebhook, d.allowInsecureHTTP, ev); err != nil {
			results = append(results, models.NotificationChannelResult{Channel: "slack", Success: false, Message: err.Error()})
		} else {
			results = append(results, models.NotificationChannelResult{Channel: "slack", Success: true, Message: "Slack alert delivered"})
		}
	}
	return results
}
