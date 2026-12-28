package notify

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/smtp"
	"strconv"
	"strings"
	"time"

	"github.com/ManveruPL/Database-Backups/internal/models"
)

const smtpTimeout = 15 * time.Second

func validateHeaderValue(field, v string) error {
	if strings.ContainsAny(v, "\r\n") {
		return fmt.Errorf("SMTP %s contains invalid newline characters", field)
	}
	return nil
}

func parseRecipients(raw string) ([]string, error) {
	if err := validateHeaderValue("recipients", raw); err != nil {
		return nil, err
	}
	fields := strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == ';'
	})
	out := make([]string, 0, len(fields))
	for _, f := range fields {
		addr := strings.TrimSpace(f)
		if addr == "" {
			continue
		}
		if !strings.Contains(addr, "@") {
			return nil, fmt.Errorf("invalid recipient email address %q", addr)
		}
		out = append(out, addr)
	}
	if len(out) == 0 {
		return nil, errors.New("at least one SMTP recipient is required")
	}
	return out, nil
}

// plainAuthAnyTransport implements SMTP AUTH PLAIN allowing explicit unencrypted relays
// when the user intentionally selected SMTP security "none".
type plainAuthAnyTransport struct {
	username string
	password string
}

func (a plainAuthAnyTransport) Start(_ *smtp.ServerInfo) (string, []byte, error) {
	resp := []byte("\x00" + a.username + "\x00" + a.password)
	return "PLAIN", resp, nil
}

func (a plainAuthAnyTransport) Next(fromServer []byte, more bool) ([]byte, error) {
	if more {
		return nil, fmt.Errorf("unexpected SMTP auth challenge: %s", string(fromServer))
	}
	return nil, nil
}

func buildEmailMessage(from string, to []string, ev FailureEvent) ([]byte, error) {
	subject := ev.title()
	if err := validateHeaderValue("subject", subject); err != nil {
		return nil, err
	}
	body := strings.Join([]string{
		ev.shortSummary(),
		"",
		fmt.Sprintf("Profile:  %s", ev.ProfileName),
		fmt.Sprintf("Database: %s", ev.DBTarget),
		fmt.Sprintf("Mode:     %s", ev.TransferMode),
		fmt.Sprintf("Trigger:  %s", ev.Trigger),
		fmt.Sprintf("Status:   %s", ev.Status),
		fmt.Sprintf("Host:     %s", ev.displayHost()),
		fmt.Sprintf("Time:     %s", ev.displayTime()),
		fmt.Sprintf("Duration: %s", ev.displayDuration()),
		"",
		"Error:",
		ev.displayError(),
		"",
	}, "\r\n")

	headers := []string{
		fmt.Sprintf("From: %s", from),
		fmt.Sprintf("To: %s", strings.Join(to, ", ")),
		fmt.Sprintf("Subject: %s", subject),
		fmt.Sprintf("Date: %s", time.Now().UTC().Format(time.RFC1123Z)),
		"MIME-Version: 1.0",
		"Content-Type: text/plain; charset=UTF-8",
		"Content-Transfer-Encoding: 8bit",
		"",
		body,
	}
	return []byte(strings.Join(headers, "\r\n")), nil
}

func sendSMTP(ctx context.Context, cfg models.NotificationSettings, password string, ev FailureEvent) error {
	host := strings.TrimSpace(cfg.SMTPHost)
	if host == "" {
		return errors.New("SMTP host is required")
	}
	if cfg.SMTPPort < 1 || cfg.SMTPPort > 65535 {
		return fmt.Errorf("invalid SMTP port %d", cfg.SMTPPort)
	}
	from := strings.TrimSpace(cfg.SMTPFrom)
	if from == "" || !strings.Contains(from, "@") {
		return errors.New("a valid SMTP From address is required")
	}
	if err := validateHeaderValue("from", from); err != nil {
		return err
	}
	to, err := parseRecipients(cfg.SMTPTo)
	if err != nil {
		return err
	}

	msg, err := buildEmailMessage(from, to, ev)
	if err != nil {
		return err
	}

	security := strings.ToLower(strings.TrimSpace(cfg.SMTPSecurity))
	if security == "" {
		security = "starttls"
	}
	addr := net.JoinHostPort(host, strconv.Itoa(cfg.SMTPPort))

	dialer := &net.Dialer{Timeout: smtpTimeout}
	var conn net.Conn
	if security == "tls" {
		tlsDialer := &tls.Dialer{
			NetDialer: dialer,
			Config:    &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12},
		}
		conn, err = tlsDialer.DialContext(ctx, "tcp", addr)
	} else {
		conn, err = dialer.DialContext(ctx, "tcp", addr)
	}
	if err != nil {
		return fmt.Errorf("SMTP connect %s: %w", addr, err)
	}
	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	} else {
		_ = conn.SetDeadline(time.Now().Add(smtpTimeout))
	}

	client, err := smtp.NewClient(conn, host)
	if err != nil {
		_ = conn.Close()
		return fmt.Errorf("SMTP handshake %s: %w", addr, err)
	}
	defer func() { _ = client.Close() }()

	if security == "starttls" {
		tlsCfg := &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}
		if err := client.StartTLS(tlsCfg); err != nil {
			return fmt.Errorf("SMTP STARTTLS failed: %w", err)
		}
	} else if security != "tls" && security != "none" {
		return fmt.Errorf("unsupported SMTP security mode %q", security)
	}

	if user := strings.TrimSpace(cfg.SMTPUser); user != "" {
		var auth smtp.Auth
		if security == "none" {
			auth = plainAuthAnyTransport{username: user, password: password}
		} else {
			auth = smtp.PlainAuth("", user, password, host)
		}
		if err := client.Auth(auth); err != nil {
			return fmt.Errorf("SMTP authentication failed: %w", err)
		}
	}

	if err := client.Mail(from); err != nil {
		return fmt.Errorf("SMTP MAIL FROM failed: %w", err)
	}
	for _, rcpt := range to {
		if err := client.Rcpt(rcpt); err != nil {
			return fmt.Errorf("SMTP RCPT TO %s failed: %w", rcpt, err)
		}
	}

	w, err := client.Data()
	if err != nil {
		return fmt.Errorf("SMTP DATA failed: %w", err)
	}
	if _, err := w.Write(msg); err != nil {
		_ = w.Close()
		return fmt.Errorf("SMTP write message failed: %w", err)
	}
	if err := w.Close(); err != nil {
		return fmt.Errorf("SMTP commit message failed: %w", err)
	}
	_ = client.Quit()
	return nil
}
