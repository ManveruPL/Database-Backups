//go:build integration

package backup

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/klauspost/compress/gzip"
	"github.com/ManveruPL/Database-Backups/internal/models"
)

const (
	dockerDBPass  = `s3cr3t!'"$&;`
	dockerSSHPass = "ssh-test-pass"
)

func restoreIntoDockerMySQL(t *testing.T, dbName, gzPath string) {
	t.Helper()
	if err := exec.Command("docker", "exec", "netivo-test-mysql-restore", "mysql", "-uroot", "-prootpass", "-e",
		"DROP DATABASE IF EXISTS "+dbName+"; CREATE DATABASE "+dbName+" CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;").Run(); err != nil {
		t.Fatalf("create restore db %s: %v", dbName, err)
	}

	f, err := os.Open(gzPath)
	if err != nil {
		t.Fatalf("open %s: %v", gzPath, err)
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		t.Fatalf("gzip.NewReader: %v", err)
	}
	defer gz.Close()

	cmd := exec.Command("docker", "exec", "-i", "netivo-test-mysql-restore", "mysql", "-uroot", "-prootpass", "--default-character-set=utf8mb4", dbName)
	cmd.Stdin = gz
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("restore %s failed: %v (%s)", dbName, err, string(out))
	}
}

func queryHexPosts(t *testing.T, container, dbName string) string {
	t.Helper()
	out, err := exec.Command("docker", "exec", container, "mysql", "-uroot", "-prootpass", "--default-character-set=utf8mb4", dbName,
		"-N", "-B", "-e", "SELECT id, HEX(post_title), HEX(post_content), HEX(meta_serialized) FROM wp_posts ORDER BY id;").Output()
	if err != nil {
		t.Fatalf("query %s.%s: %v", container, dbName, err)
	}
	return strings.TrimSpace(string(out))
}

func TestDockerDirectModeAndRestore(t *testing.T) {
	ctx := context.Background()
	eng, store := newTestEngine(t)

	wrapper, err := filepath.Abs(filepath.Join("..", "..", "testenv", "bin", "docker-mysqldump.cmd"))
	if err != nil {
		t.Fatalf("resolve wrapper: %v", err)
	}
	settings := models.DefaultAppSettings()
	settings.MysqldumpPath = wrapper
	if err := store.SaveAppSettings(ctx, settings); err != nil {
		t.Fatalf("SaveAppSettings: %v", err)
	}

	p := models.NewDefaultProfile()
	p.Name = "Docker Direct"
	p.TransferMode = models.TransferModeDirect
	p.DBHost = "127.0.0.1"
	p.DBPort = 3306
	p.DBName = "wp_test"
	p.DBUser = "wp_user"
	p.LocalDest = t.TempDir()
	created, err := store.CreateProfile(ctx, &p, models.ProfileSecrets{DBPassword: dockerDBPass})
	if err != nil {
		t.Fatalf("CreateProfile: %v", err)
	}

	runRes, err := eng.RunBackup(ctx, created.ID, models.RunTriggerCLI, nil)
	if err != nil {
		t.Fatalf("RunBackup direct failed: %v", err)
	}
	if runRes.Status != models.RunStatusSuccess || !runRes.CRCVerified {
		t.Fatalf("unexpected run result: %+v", runRes)
	}

	restoreIntoDockerMySQL(t, "restore_go_direct", runRes.FilePath)
	src := queryHexPosts(t, "netivo-test-mysql-source", "wp_test")
	dst := queryHexPosts(t, "netivo-test-mysql-restore", "restore_go_direct")
	if src != dst {
		t.Fatalf("UTF-8/emoji mismatch after direct restore:\nsrc=%s\ndst=%s", src, dst)
	}
	assertNoPartFiles(t, p.LocalDest)
}

func TestDockerSSHStreamSFTPTofuAndCancel(t *testing.T) {
	ctx := context.Background()
	eng, store := newTestEngine(t)

	destDir := t.TempDir()
	p := models.NewDefaultProfile()
	p.Name = "Docker SSH Stream"
	p.TransferMode = models.TransferModeSSHStream
	p.DBHost = "mysql-source"
	p.DBPort = 3306
	p.DBName = "wp_test"
	p.DBUser = "wp_user"
	p.SSHHost = "127.0.0.1"
	p.SSHPort = 2222
	p.SSHUser = "backup"
	p.SSHAuthType = models.SSHAuthPassword
	p.LocalDest = destDir
	created, err := store.CreateProfile(ctx, &p, models.ProfileSecrets{
		DBPassword:  dockerDBPass,
		SSHPassword: dockerSSHPass,
	})
	if err != nil {
		t.Fatalf("CreateProfile: %v", err)
	}

	// First run pins TOFU host key fingerprint.
	runStream, err := eng.RunBackup(ctx, created.ID, models.RunTriggerManual, nil)
	if err != nil {
		t.Fatalf("ssh_stream failed: %v", err)
	}
	if !runStream.CRCVerified {
		t.Fatalf("expected CRCVerified=true: %+v", runStream)
	}

	pinned, err := store.GetProfile(ctx, created.ID)
	if err != nil || pinned.SSHHostKeyFingerprint == "" {
		t.Fatalf("expected TOFU fingerprint pinned, got %+v err=%v", pinned, err)
	}

	// Switch to ssh_sftp and confirm reuse of pinned fingerprint works cleanly.
	pinned.TransferMode = models.TransferModeSSHSFTP
	if _, err := store.UpdateProfile(ctx, pinned, models.SecretUpdates{}); err != nil {
		t.Fatalf("UpdateProfile ssh_sftp: %v", err)
	}
	runSFTP, err := eng.RunBackup(ctx, created.ID, models.RunTriggerManual, nil)
	if err != nil {
		t.Fatalf("ssh_sftp failed: %v", err)
	}
	if !runSFTP.CRCVerified {
		t.Fatalf("expected CRCVerified=true for ssh_sftp: %+v", runSFTP)
	}

	// Tampering with pinned fingerprint MUST reject connection with *HostKeyMismatchError.
	if err := store.UpdateHostKeyFingerprint(ctx, created.ID, "SHA256:TAMPERED_FINGERPRINT"); err != nil {
		t.Fatalf("UpdateHostKeyFingerprint: %v", err)
	}
	if _, err := eng.RunBackup(ctx, created.ID, models.RunTriggerManual, nil); err == nil {
		t.Fatal("expected HostKeyMismatchError for tampered fingerprint")
	} else {
		var mismatch *HostKeyMismatchError
		if !errors.As(err, &mismatch) {
			t.Fatalf("expected *HostKeyMismatchError, got %v", err)
		}
	}

	// Restore valid fingerprint and cancel a backup promptly.
	_ = store.UpdateHostKeyFingerprint(ctx, created.ID, pinned.SSHHostKeyFingerprint)
	cancelCtx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := eng.RunBackup(cancelCtx, created.ID, models.RunTriggerManual, nil); err == nil {
		t.Fatal("expected cancellation error")
	}
	assertNoPartFiles(t, destDir)

	out, _ := exec.Command("docker", "exec", "netivo-test-ssh", "sh", "-c", "ls -A /home/backup/tmp 2>/dev/null").Output()
	if strings.TrimSpace(string(out)) != "" {
		t.Fatalf("leftover remote temp files found: %q", string(out))
	}
}

func TestDockerSMTPFailureNotificationToMailpit(t *testing.T) {
	ctx := context.Background()
	eng, store := newTestEngine(t)

	// Clear existing Mailpit messages before test.
	req, _ := http.NewRequestWithContext(ctx, http.MethodDelete, "http://127.0.0.1:8025/api/v1/messages", nil)
	if resp, err := http.DefaultClient.Do(req); err == nil {
		_ = resp.Body.Close()
	}

	_, err := store.SaveNotificationSettings(ctx, models.NotificationSettings{
		Enabled:      true,
		SMTPEnabled:  true,
		SMTPHost:     "127.0.0.1",
		SMTPPort:     1025,
		SMTPSecurity: "none",
		SMTPFrom:     "alerts@netivo.local",
		SMTPTo:       "ops@netivo.local",
	}, models.NotificationSecretUpdates{})
	if err != nil {
		t.Fatalf("SaveNotificationSettings: %v", err)
	}

	p := models.NewDefaultProfile()
	p.Name = "Mailpit Alert Site"
	p.TransferMode = models.TransferModeSSHStream
	p.DBHost = "mysql-source"
	p.DBPort = 3306
	p.DBName = "wp_test"
	p.DBUser = "wp_user"
	p.SSHHost = "127.0.0.1"
	p.SSHPort = 2222
	p.SSHUser = "backup"
	p.SSHAuthType = models.SSHAuthPassword
	p.LocalDest = t.TempDir()
	created, err := store.CreateProfile(ctx, &p, models.ProfileSecrets{
		DBPassword:  "WRONG_PASSWORD",
		SSHPassword: dockerSSHPass,
	})
	if err != nil {
		t.Fatalf("CreateProfile: %v", err)
	}

	if _, err := eng.RunBackup(ctx, created.ID, models.RunTriggerCLI, nil); err == nil {
		t.Fatal("expected backup failure with wrong DB password")
	}

	// Verify alert email arrived in Mailpit REST API.
	resp, err := http.Get("http://127.0.0.1:8025/api/v1/messages")
	if err != nil {
		t.Fatalf("query Mailpit API: %v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)

	var list struct {
		Total    int `json:"total"`
		Messages []struct {
			ID      string `json:"ID"`
			Subject string `json:"Subject"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(body, &list); err != nil {
		t.Fatalf("parse Mailpit response: %v (%s)", err, string(body))
	}
	if list.Total < 1 {
		t.Fatalf("expected >= 1 Mailpit message, got 0 (body=%s)", string(body))
	}
	if !strings.Contains(list.Messages[0].Subject, "Mailpit Alert Site") {
		t.Fatalf("unexpected Mailpit subject: %q", list.Messages[0].Subject)
	}

	// Also verify message text contains MySQL error details.
	msgResp, err := http.Get("http://127.0.0.1:8025/api/v1/message/" + list.Messages[0].ID)
	if err != nil {
		t.Fatalf("fetch Mailpit message: %v", err)
	}
	defer msgResp.Body.Close()
	msgBody, _ := io.ReadAll(msgResp.Body)
	if !strings.Contains(strings.ToLower(string(msgBody)), "access denied") {
		t.Fatalf("expected 'Access denied' in Mailpit email body, got: %s", string(msgBody))
	}

	// Give Windows a brief moment on handle cleanup if needed.
	_ = time.Millisecond
}
