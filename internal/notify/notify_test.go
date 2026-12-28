package notify

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ManveruPL/Database-Backups/internal/crypto"
	"github.com/ManveruPL/Database-Backups/internal/models"
	"github.com/ManveruPL/Database-Backups/internal/storage"
)

func openNotifyTestStore(t *testing.T) *storage.Store {
	t.Helper()
	key := make([]byte, crypto.KeySize)
	if _, err := rand.Read(key); err != nil {
		t.Fatalf("rand.Read: %v", err)
	}
	vault, err := crypto.NewVaultWithKey(key)
	if err != nil {
		t.Fatalf("NewVaultWithKey: %v", err)
	}
	store, err := storage.Open(":memory:", vault)
	if err != nil {
		t.Fatalf("storage.Open: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store
}

type mockSMTPServer struct {
	mu       sync.Mutex
	addr     string
	authLine string
	mailFrom string
	rcptTo   []string
	data     string
}

func startMockSMTP(t *testing.T) *mockSMTPServer {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("net.Listen: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	s := &mockSMTPServer{addr: ln.Addr().String()}

	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		br := bufio.NewReader(conn)
		_, _ = io.WriteString(conn, "220 mock.local ESMTP ready\r\n")
		for {
			line, err := br.ReadString('\n')
			if err != nil {
				return
			}
			line = strings.TrimRight(line, "\r\n")
			upper := strings.ToUpper(line)
			switch {
			case strings.HasPrefix(upper, "EHLO"), strings.HasPrefix(upper, "HELO"):
				_, _ = io.WriteString(conn, "250-mock.local\r\n250 AUTH PLAIN\r\n")
			case strings.HasPrefix(upper, "AUTH PLAIN"):
				s.mu.Lock()
				s.authLine = line
				s.mu.Unlock()
				_, _ = io.WriteString(conn, "235 Authentication successful\r\n")
			case strings.HasPrefix(upper, "MAIL FROM:"):
				s.mu.Lock()
				s.mailFrom = line
				s.mu.Unlock()
				_, _ = io.WriteString(conn, "250 OK\r\n")
			case strings.HasPrefix(upper, "RCPT TO:"):
				s.mu.Lock()
				s.rcptTo = append(s.rcptTo, line)
				s.mu.Unlock()
				_, _ = io.WriteString(conn, "250 OK\r\n")
			case upper == "DATA":
				_, _ = io.WriteString(conn, "354 End data with <CR><LF>.<CR><LF>\r\n")
				var buf strings.Builder
				for {
					dl, err := br.ReadString('\n')
					if err != nil {
						return
					}
					if strings.TrimRight(dl, "\r\n") == "." {
						break
					}
					buf.WriteString(dl)
				}
				s.mu.Lock()
				s.data = buf.String()
				s.mu.Unlock()
				_, _ = io.WriteString(conn, "250 Queued\r\n")
			case upper == "QUIT":
				_, _ = io.WriteString(conn, "221 Bye\r\n")
				return
			default:
				_, _ = io.WriteString(conn, "250 OK\r\n")
			}
		}
	}()
	return s
}

func TestSendSMTPAndHeaderInjectionGuard(t *testing.T) {
	srv := startMockSMTP(t)
	host, portStr, _ := net.SplitHostPort(srv.addr)
	port, _ := strconv.Atoi(portStr)

	cfg := models.NotificationSettings{
		SMTPEnabled:  true,
		SMTPHost:     host,
		SMTPPort:     port,
		SMTPSecurity: "none",
		SMTPUser:     "alerts@example.com",
		SMTPFrom:     "alerts@example.com",
		SMTPTo:       "ops@example.com, dev@example.com",
	}
	ev := FailureEvent{
		ProfileName:  "Zażółć WP 🚀",
		DBTarget:     "wp_user@db:3306/wp_prod",
		TransferMode: models.TransferModeSSHStream,
		Trigger:      models.RunTriggerSchedule,
		Status:       models.RunStatusFailed,
		ErrorMessage: "Access denied",
		Duration:     1500 * time.Millisecond,
		OccurredAt:   time.Date(2026, 12, 29, 0, 15, 0, 0, time.UTC),
		Hostname:     "backup-pc",
	}
	if err := sendSMTP(context.Background(), cfg, "smtp-pass", ev); err != nil {
		t.Fatalf("sendSMTP: %v", err)
	}

	wantAuth := base64.StdEncoding.EncodeToString([]byte("\x00alerts@example.com\x00smtp-pass"))
	srv.mu.Lock()
	defer srv.mu.Unlock()
	if !strings.Contains(srv.authLine, wantAuth) {
		t.Fatalf("unexpected AUTH PLAIN line: %q", srv.authLine)
	}
	if len(srv.rcptTo) != 2 {
		t.Fatalf("expected 2 RCPT TO recipients, got %v", srv.rcptTo)
	}
	if !strings.Contains(srv.data, "Zażółć WP 🚀") || !strings.Contains(srv.data, "Access denied") {
		t.Fatalf("unexpected SMTP body: %s", srv.data)
	}

	// Header injection via CRLF must be rejected.
	bad := cfg
	bad.SMTPTo = "ops@example.com\r\nBcc: evil@attacker.invalid"
	if err := sendSMTP(context.Background(), bad, "smtp-pass", ev); err == nil {
		t.Fatal("expected error for CRLF header injection in SMTPTo")
	}
}

func TestGoogleChatAndSlackWebhooksAndHTTPSEnforcement(t *testing.T) {
	var gotGChat, gotSlack map[string]any

	gchatSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&gotGChat)
		w.WriteHeader(http.StatusOK)
	}))
	defer gchatSrv.Close()

	slackSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&gotSlack)
		w.WriteHeader(http.StatusOK)
	}))
	defer slackSrv.Close()

	ev := FailureEvent{
		ProfileName:  "Shop Site",
		DBTarget:     "shop@localhost:3306/shop_db",
		TransferMode: models.TransferModeSSHSFTP,
		Trigger:      models.RunTriggerManual,
		Status:       models.RunStatusFailed,
		ErrorMessage: "disk full",
	}

	// HTTPS enforcement rejects http:// when allowHTTP=false.
	if err := sendGoogleChat(context.Background(), gchatSrv.Client(), gchatSrv.URL+"?key=k&token=SECRET", false, ev); err == nil {
		t.Fatal("expected HTTPS enforcement error for Google Chat")
	}
	if err := sendSlack(context.Background(), slackSrv.Client(), slackSrv.URL+"/services/T/B/SECRET", false, ev); err == nil {
		t.Fatal("expected HTTPS enforcement error for Slack")
	}

	// Valid delivery with allowHTTP=true.
	if err := sendGoogleChat(context.Background(), gchatSrv.Client(), gchatSrv.URL+"?key=k&token=SECRET", true, ev); err != nil {
		t.Fatalf("sendGoogleChat: %v", err)
	}
	if gotGChat["text"] == nil || gotGChat["cardsV2"] == nil {
		t.Fatalf("unexpected Google Chat payload: %+v", gotGChat)
	}

	if err := sendSlack(context.Background(), slackSrv.Client(), slackSrv.URL+"/services/T/B/SECRET", true, ev); err != nil {
		t.Fatalf("sendSlack: %v", err)
	}
	if gotSlack["text"] == nil || gotSlack["blocks"] == nil {
		t.Fatalf("unexpected Slack payload: %+v", gotSlack)
	}

	// Ensure unreachable webhook errors never leak secret tokens.
	secretURL := "https://127.0.0.1:1/services/T00/B00/TOPSECRETTOKEN?token=QUERYSECRET"
	err := sendSlack(context.Background(), &http.Client{Timeout: 500 * time.Millisecond}, secretURL, false, ev)
	if err == nil {
		t.Fatal("expected network error")
	}
	if strings.Contains(err.Error(), "TOPSECRETTOKEN") || strings.Contains(err.Error(), "QUERYSECRET") {
		t.Fatalf("webhook secret leaked in error message: %s", err.Error())
	}
}

func TestDispatcherSwitchesAndIsolation(t *testing.T) {
	ctx := context.Background()
	store := openNotifyTestStore(t)

	okSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer okSrv.Close()

	failSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "invalid token", http.StatusUnauthorized)
	}))
	defer failSrv.Close()

	okURL := okSrv.URL
	failURL := failSrv.URL
	_, err := store.SaveNotificationSettings(ctx, models.NotificationSettings{
		Enabled:           false,
		NotifyOnCancelled: false,
		GoogleChatEnabled: true,
		SlackEnabled:      true,
	}, models.NotificationSecretUpdates{
		GoogleChatWebhook: &failURL,
		SlackWebhook:      &okURL,
	})
	if err != nil {
		t.Fatalf("SaveNotificationSettings: %v", err)
	}

	disp := NewTestDispatcher(store, okSrv.Client())

	// Master switch off -> sends nothing.
	if res := disp.NotifyFailure(ctx, FailureEvent{Status: models.RunStatusFailed}); len(res) != 0 {
		t.Fatalf("expected no results when disabled, got %+v", res)
	}

	// Enable master switch, keep NotifyOnCancelled=false.
	cfg, _ := store.GetNotificationSettings(ctx)
	cfg.Enabled = true
	_, _ = store.SaveNotificationSettings(ctx, cfg, models.NotificationSecretUpdates{})

	if res := disp.NotifyFailure(ctx, FailureEvent{Status: models.RunStatusCancelled}); len(res) != 0 {
		t.Fatalf("expected no results for cancelled when NotifyOnCancelled=false, got %+v", res)
	}

	// Failure event triggers both channels; Google Chat fails, Slack still succeeds.
	res := disp.NotifyFailure(ctx, FailureEvent{ProfileName: "P1", Status: models.RunStatusFailed, ErrorMessage: "boom"})
	if len(res) != 2 {
		t.Fatalf("expected 2 results, got %+v", res)
	}
	if res[0].Channel != "google_chat" || res[0].Success {
		t.Fatalf("expected google_chat failure, got %+v", res[0])
	}
	if res[1].Channel != "slack" || !res[1].Success {
		t.Fatalf("expected slack success, got %+v", res[1])
	}

	// Warning event honors NotifyOnWarnings flag.
	cfg.NotifyOnWarnings = false
	_, _ = store.SaveNotificationSettings(ctx, cfg, models.NotificationSecretUpdates{})
	if res := disp.NotifyFailure(ctx, FailureEvent{ProfileName: "P1", Status: "warning", ErrorMessage: "size drop"}); len(res) != 0 {
		t.Fatalf("expected warning suppressed when NotifyOnWarnings=false, got %+v", res)
	}
	cfg.NotifyOnWarnings = true
	_, _ = store.SaveNotificationSettings(ctx, cfg, models.NotificationSecretUpdates{})
	if res := disp.NotifyFailure(ctx, FailureEvent{ProfileName: "P1", Status: "warning", ErrorMessage: "size drop"}); len(res) != 2 {
		t.Fatalf("expected warning delivered when NotifyOnWarnings=true, got %+v", res)
	}
}
