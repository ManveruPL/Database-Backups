package backup

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/klauspost/compress/gzip"
	"github.com/ManveruPL/Database-Backups/internal/crypto"
	"github.com/ManveruPL/Database-Backups/internal/models"
	"github.com/ManveruPL/Database-Backups/internal/notify"
	"github.com/ManveruPL/Database-Backups/internal/retention"
	"github.com/ManveruPL/Database-Backups/internal/storage"
	"golang.org/x/crypto/ssh"
)

const testUTF8Payload = "-- MySQL dump 10.13\n" +
	"CREATE TABLE wp_posts (id INT, content TEXT);\n" +
	"INSERT INTO wp_posts VALUES (1, 'zażółć gęślą jaźń 🚀🔥✅');\n" +
	"-- Dump completed on 2026-12-28 21:30:00\n"

// TestMain intercepts GO_WANT_HELPER_PROCESS=1 to emulate mysqldump in Direct mode tests.
func TestMain(m *testing.M) {
	if os.Getenv("GO_WANT_LOCK_HELPER") == "1" {
		lockDir := os.Getenv("HELPER_LOCK_DIR")
		profileID := os.Getenv("HELPER_LOCK_PROFILE")
		lock, err := TryAcquireProfileLock(lockDir, profileID)
		if err != nil {
			fmt.Fprintf(os.Stderr, "helper lock failed: %v\n", err)
			os.Exit(2)
		}
		fmt.Println("LOCKED")
		_, _ = io.ReadAll(os.Stdin)
		_ = lock.Release()
		os.Exit(0)
	}
	if os.Getenv("GO_WANT_HELPER_PROCESS") == "1" {
		mode := os.Getenv("HELPER_DUMP_MODE")
		if len(os.Args) > 1 && os.Args[1] == "--version" {
			fmt.Println("mysqldump  Ver 8.0.36 for Win64 on x86_64")
			os.Exit(0)
		}
		// Ensure password was passed via MYSQL_PWD env var and never in argv.
		for _, arg := range os.Args[1:] {
			if strings.Contains(arg, os.Getenv("MYSQL_PWD")) && os.Getenv("MYSQL_PWD") != "" {
				fmt.Fprintln(os.Stderr, "password leaked in argv!")
				os.Exit(99)
			}
		}
		switch mode {
		case "ok":
			if os.Getenv("MYSQL_PWD") != "s3cr3t!'$" {
				fmt.Fprintf(os.Stderr, "missing/wrong MYSQL_PWD: %q\n", os.Getenv("MYSQL_PWD"))
				os.Exit(2)
			}
			_, _ = os.Stdout.WriteString(testUTF8Payload)
			os.Exit(0)
		case "large":
			var buf bytes.Buffer
			buf.WriteString("-- MySQL dump 10.13\n")
			for i := 0; i < 200; i++ {
				fmt.Fprintf(&buf, "INSERT INTO wp_posts VALUES (%d, 'unique-row-%06d-salt-%d');\n", i, i, i*7919)
			}
			buf.WriteString("-- Dump completed on 2026-12-28 21:30:00\n")
			_, _ = os.Stdout.Write(buf.Bytes())
			os.Exit(0)
		case "fail":
			fmt.Fprintln(os.Stderr, "mysqldump: Got error: 1045: Access denied")
			os.Exit(2)
		case "truncated":
			_, _ = os.Stdout.WriteString("-- MySQL dump\nINSERT INTO t VALUES (1);\n")
			os.Exit(0)
		case "hang":
			time.Sleep(30 * time.Second)
			os.Exit(0)
		}
		os.Exit(1)
	}
	os.Exit(m.Run())
}

func newTestEngine(t *testing.T) (*Engine, *storage.Store) {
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
	eng := NewEngine(store)
	eng.SetKnownHostsPath(filepath.Join(t.TempDir(), "known_hosts"))
	return eng, store
}

func assertNoPartFiles(t *testing.T, root string) {
	t.Helper()
	_ = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(path, ".part") {
			t.Errorf("leftover .part file found: %s", path)
		}
		return nil
	})
}

func decompressFile(t *testing.T, path string) string {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatalf("open %s: %v", path, err)
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		t.Fatalf("gzip.NewReader: %v", err)
	}
	defer gz.Close()
	data, err := io.ReadAll(gz)
	if err != nil {
		t.Fatalf("ReadAll: %v", err)
	}
	return string(data)
}

func TestEngineDirectModeEndToEnd(t *testing.T) {
	ctx := context.Background()
	eng, store := newTestEngine(t)

	destDir := t.TempDir()
	testExe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	settings := models.DefaultAppSettings()
	settings.MysqldumpPath = testExe
	if err := store.SaveAppSettings(ctx, settings); err != nil {
		t.Fatalf("SaveAppSettings: %v", err)
	}

	p := models.NewDefaultProfile()
	p.Name = "Direct WP"
	p.TransferMode = models.TransferModeDirect
	p.DBName = "wp_test"
	p.DBUser = "wp_user"
	p.LocalDest = destDir
	created, err := store.CreateProfile(ctx, &p, models.ProfileSecrets{DBPassword: "s3cr3t!'$"})
	if err != nil {
		t.Fatalf("CreateProfile: %v", err)
	}

	t.Setenv("GO_WANT_HELPER_PROCESS", "1")

	// 1. Happy path with Polish UTF-8 + 4-byte emojis.
	t.Setenv("HELPER_DUMP_MODE", "ok")
	runRes, err := eng.RunBackup(ctx, created.ID, models.RunTriggerCLI, nil)
	if err != nil {
		t.Fatalf("RunBackup ok failed: %v", err)
	}
	if runRes.Status != models.RunStatusSuccess || !runRes.CRCVerified {
		t.Fatalf("unexpected success run: %+v", runRes)
	}
	if got := decompressFile(t, runRes.FilePath); got != testUTF8Payload {
		t.Fatalf("decompressed payload mismatch:\ngot:  %q\nwant: %q", got, testUTF8Payload)
	}
	assertNoPartFiles(t, destDir)

	// 2. Non-zero exit code -> failed, stderr captured, .part deleted.
	t.Setenv("HELPER_DUMP_MODE", "fail")
	runFail, err := eng.RunBackup(ctx, created.ID, models.RunTriggerCLI, nil)
	if err == nil || runFail.Status != models.RunStatusFailed {
		t.Fatalf("expected failed run, got run=%+v err=%v", runFail, err)
	}
	if !strings.Contains(runFail.ErrorMessage, "Access denied") {
		t.Fatalf("expected stderr detail in error message, got: %s", runFail.ErrorMessage)
	}
	assertNoPartFiles(t, destDir)

	// 3. Truncated SQL (missing trailer) -> verification fails, .part deleted.
	t.Setenv("HELPER_DUMP_MODE", "truncated")
	runTrunc, err := eng.RunBackup(ctx, created.ID, models.RunTriggerCLI, nil)
	if err == nil || runTrunc.Status != models.RunStatusFailed || runTrunc.CRCVerified {
		t.Fatalf("expected verification failure, got run=%+v err=%v", runTrunc, err)
	}
	assertNoPartFiles(t, destDir)

	// 4. Context cancellation -> cancelled, .part deleted.
	t.Setenv("HELPER_DUMP_MODE", "hang")
	cancelCtx, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
	defer cancel()
	runCancel, err := eng.RunBackup(cancelCtx, created.ID, models.RunTriggerCLI, nil)
	if err == nil || runCancel.Status != models.RunStatusFailed && runCancel.Status != models.RunStatusCancelled {
		t.Fatalf("expected cancelled/failed run on timeout, got run=%+v err=%v", runCancel, err)
	}
	assertNoPartFiles(t, destDir)
}

func startInProcessSSHServer(t *testing.T, expectedUser, expectedPass, expectedDBPass string) (addr string, hostFP string, gotPTY *bool) {
	t.Helper()
	_, hostPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	signer, err := ssh.NewSignerFromKey(hostPriv)
	if err != nil {
		t.Fatalf("NewSignerFromKey: %v", err)
	}
	hostFP = ssh.FingerprintSHA256(signer.PublicKey())

	var ptyRequested bool
	gotPTY = &ptyRequested

	cfg := &ssh.ServerConfig{
		PasswordCallback: func(c ssh.ConnMetadata, pass []byte) (*ssh.Permissions, error) {
			if c.User() == expectedUser && string(pass) == expectedPass {
				return nil, nil
			}
			return nil, fmt.Errorf("rejected")
		},
	}
	cfg.AddHostKey(signer)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("net.Listen: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })

	go func() {
		for {
			raw, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				sshConn, chans, reqs, err := ssh.NewServerConn(raw, cfg)
				if err != nil {
					return
				}
				defer sshConn.Close()
				go ssh.DiscardRequests(reqs)
				for newChan := range chans {
					if newChan.ChannelType() != "session" {
						_ = newChan.Reject(ssh.UnknownChannelType, "unsupported")
						continue
					}
					ch, requests, err := newChan.Accept()
					if err != nil {
						continue
					}
					go func() {
						defer ch.Close()
						for req := range requests {
							switch req.Type {
							case "pty-req":
								ptyRequested = true
								_ = req.Reply(false, nil)
							case "exec":
								if len(req.Payload) < 4 {
									_ = req.Reply(false, nil)
									return
								}
								cmdLen := int(req.Payload[0])<<24 | int(req.Payload[1])<<16 | int(req.Payload[2])<<8 | int(req.Payload[3])
								cmd := string(req.Payload[4 : 4+cmdLen])
								_ = req.Reply(true, nil)

								if strings.Contains(cmd, "DUMP_BIN=") {
									_, _ = io.WriteString(ch, "DUMP_BIN=mysqldump\nDUMP_VER=mysqldump Ver 8.0.36\nGZIP_BIN=OK\n")
								} else if strings.Contains(cmd, "mysqldump") {
									line, _ := readLineFromReader(ch)
									if strings.TrimSuffix(line, "\n") != expectedDBPass {
										_, _ = io.WriteString(ch.Stderr(), "bad db password on stdin")
										_, _ = ch.SendRequest("exit-status", false, []byte{0, 0, 0, 2})
										return
									}
									var buf bytes.Buffer
									gw := gzip.NewWriter(&buf)
									_, _ = gw.Write([]byte(testUTF8Payload))
									_ = gw.Close()
									_, _ = ch.Write(buf.Bytes())
								}
								_, _ = ch.SendRequest("exit-status", false, []byte{0, 0, 0, 0})
								return
							default:
								_ = req.Reply(false, nil)
							}
						}
					}()
				}
			}()
		}
	}()

	return ln.Addr().String(), hostFP, gotPTY
}

func readLineFromReader(r io.Reader) (string, error) {
	var out []byte
	buf := make([]byte, 1)
	for {
		n, err := r.Read(buf)
		if n > 0 {
			out = append(out, buf[0])
			if buf[0] == '\n' {
				return string(out), nil
			}
		}
		if err != nil {
			return string(out), err
		}
	}
}

func TestEngineSSHStreamEndToEnd(t *testing.T) {
	ctx := context.Background()
	eng, store := newTestEngine(t)

	addr, hostFP, gotPTY := startInProcessSSHServer(t, "backup", "ssh-pass", "db-pass-'$")
	host, portStr, _ := net.SplitHostPort(addr)
	var port int
	_, _ = fmt.Sscanf(portStr, "%d", &port)

	destDir := t.TempDir()
	p := models.NewDefaultProfile()
	p.Name = "SSH Stream Site"
	p.TransferMode = models.TransferModeSSHStream
	p.DBName = "wp_remote"
	p.DBUser = "wp_user"
	p.SSHHost = host
	p.SSHPort = port
	p.SSHUser = "backup"
	p.SSHAuthType = models.SSHAuthPassword
	p.LocalDest = destDir

	created, err := store.CreateProfile(ctx, &p, models.ProfileSecrets{
		DBPassword:  "db-pass-'$",
		SSHPassword: "ssh-pass",
	})
	if err != nil {
		t.Fatalf("CreateProfile: %v", err)
	}

	runRes, err := eng.RunBackup(ctx, created.ID, models.RunTriggerManual, nil)
	if err != nil {
		t.Fatalf("RunBackup ssh_stream failed: %v", err)
	}
	if runRes.Status != models.RunStatusSuccess || !runRes.CRCVerified {
		t.Fatalf("unexpected run result: %+v", runRes)
	}
	if *gotPTY {
		t.Fatal("SSH stream session must NEVER request a PTY")
	}
	if got := decompressFile(t, runRes.FilePath); got != testUTF8Payload {
		t.Fatalf("decompressed SSH stream payload mismatch:\ngot:  %q\nwant: %q", got, testUTF8Payload)
	}

	// Verify TOFU fingerprint was persisted to SQLite.
	after, err := store.GetProfile(ctx, created.ID)
	if err != nil {
		t.Fatalf("GetProfile: %v", err)
	}
	if after.SSHHostKeyFingerprint != hostFP {
		t.Fatalf("expected pinned fingerprint %s, got %s", hostFP, after.SSHHostKeyFingerprint)
	}
	assertNoPartFiles(t, destDir)
}

func TestEngineLockDiskStopAndAutoPrune(t *testing.T) {
	ctx := context.Background()
	eng, store := newTestEngine(t)

	destDir := t.TempDir()
	testExe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	settings := models.DefaultAppSettings()
	settings.MysqldumpPath = testExe
	if err := store.SaveAppSettings(ctx, settings); err != nil {
		t.Fatalf("SaveAppSettings: %v", err)
	}

	p := models.NewDefaultProfile()
	p.Name = "Phase2 Site"
	p.TransferMode = models.TransferModeDirect
	p.DBName = "wp_phase2"
	p.DBUser = "wp_user"
	p.LocalDest = destDir
	p.RetentionMode = models.RetentionModeCount
	p.RetentionCount = 1
	created, err := store.CreateProfile(ctx, &p, models.ProfileSecrets{DBPassword: "s3cr3t!'$"})
	if err != nil {
		t.Fatalf("CreateProfile: %v", err)
	}

	t.Setenv("GO_WANT_HELPER_PROCESS", "1")
	t.Setenv("HELPER_DUMP_MODE", "ok")

	// (a) Already locked profile must return ErrProfileLocked immediately.
	lock, err := TryAcquireProfileLock(store.LockDir(), created.ID)
	if err != nil {
		t.Fatalf("TryAcquireProfileLock: %v", err)
	}
	if _, err := eng.RunBackup(ctx, created.ID, models.RunTriggerCLI, nil); !errors.Is(err, ErrProfileLocked) {
		_ = lock.Release()
		t.Fatalf("expected ErrProfileLocked, got %v", err)
	}
	_ = lock.Release()

	// (b) HardStopOnLowDisk=true with impossibly high MinFreeDiskGB blocks pre-flight.
	settings.MinFreeDiskGB = 10_000_000
	settings.HardStopOnLowDisk = true
	if err := store.SaveAppSettings(ctx, settings); err != nil {
		t.Fatalf("SaveAppSettings hard stop: %v", err)
	}
	if _, err := eng.RunBackup(ctx, created.ID, models.RunTriggerCLI, nil); err == nil {
		t.Fatal("expected low-disk hard stop error")
	} else {
		var lowErr *retention.InsufficientDiskSpaceError
		if !errors.As(err, &lowErr) {
			t.Fatalf("expected *retention.InsufficientDiskSpaceError, got %v", err)
		}
	}

	// (c) Post-success auto-pruning with RetentionCount=1 removes older backup.
	settings.MinFreeDiskGB = 0
	settings.HardStopOnLowDisk = false
	if err := store.SaveAppSettings(ctx, settings); err != nil {
		t.Fatalf("SaveAppSettings reset: %v", err)
	}
	r1, err := eng.RunBackup(ctx, created.ID, models.RunTriggerCLI, nil)
	if err != nil {
		t.Fatalf("first RunBackup: %v", err)
	}
	time.Sleep(1100 * time.Millisecond) // ensure distinct timestamped filename & started_at
	r2, err := eng.RunBackup(ctx, created.ID, models.RunTriggerCLI, nil)
	if err != nil {
		t.Fatalf("second RunBackup: %v", err)
	}

	if _, err := os.Stat(r1.FilePath); !os.IsNotExist(err) {
		t.Fatalf("expected older backup %s to be pruned", r1.FilePath)
	}
	if _, err := os.Stat(r2.FilePath); err != nil {
		t.Fatalf("expected newer backup %s to remain, err=%v", r2.FilePath, err)
	}
	gotR1, _ := store.GetRun(ctx, r1.ID)
	if gotR1.PrunedAt == "" {
		t.Fatal("expected pruned_at to be recorded for r1")
	}
	if gotR1.PrunedReason != models.PrunedReasonCount {
		t.Fatalf("expected pruned_reason=%q for r1, got %q", models.PrunedReasonCount, gotR1.PrunedReason)
	}
}

func TestEngineFailureNotificationWebhook(t *testing.T) {
	ctx := context.Background()
	eng, store := newTestEngine(t)

	var received map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&received)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	eng.SetNotifier(notify.NewTestDispatcher(store, srv.Client()))

	hookURL := srv.URL
	_, err := store.SaveNotificationSettings(ctx, models.NotificationSettings{
		Enabled:      true,
		SlackEnabled: true,
	}, models.NotificationSecretUpdates{
		SlackWebhook: &hookURL,
	})
	if err != nil {
		t.Fatalf("SaveNotificationSettings: %v", err)
	}

	testExe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	settings := models.DefaultAppSettings()
	settings.MysqldumpPath = testExe
	_ = store.SaveAppSettings(ctx, settings)

	p := models.NewDefaultProfile()
	p.Name = "Alert Site"
	p.TransferMode = models.TransferModeDirect
	p.DBName = "wp_alert"
	p.DBUser = "wp_user"
	p.LocalDest = t.TempDir()
	created, err := store.CreateProfile(ctx, &p, models.ProfileSecrets{DBPassword: "pw"})
	if err != nil {
		t.Fatalf("CreateProfile: %v", err)
	}

	t.Setenv("GO_WANT_HELPER_PROCESS", "1")
	t.Setenv("HELPER_DUMP_MODE", "fail")

	if _, err := eng.RunBackup(ctx, created.ID, models.RunTriggerCLI, nil); err == nil {
		t.Fatal("expected backup failure")
	}
	summary, _ := received["text"].(string)
	if !strings.Contains(summary, "Alert Site") || !strings.Contains(summary, "Access denied") {
		t.Fatalf("expected failure notification with profile name and error, got: %#v", received)
	}
}

func TestEngineSizeAnomalyWarningAndNotification(t *testing.T) {
	ctx := context.Background()
	eng, store := newTestEngine(t)

	var alertPayload map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&alertPayload)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	eng.SetNotifier(notify.NewTestDispatcher(store, srv.Client()))
	hookURL := srv.URL
	_, err := store.SaveNotificationSettings(ctx, models.NotificationSettings{
		Enabled:          true,
		NotifyOnWarnings: true,
		SlackEnabled:     true,
	}, models.NotificationSecretUpdates{
		SlackWebhook: &hookURL,
	})
	if err != nil {
		t.Fatalf("SaveNotificationSettings: %v", err)
	}

	testExe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	settings := models.DefaultAppSettings()
	settings.MysqldumpPath = testExe
	_ = store.SaveAppSettings(ctx, settings)

	p := models.NewDefaultProfile()
	p.Name = "Size Check Site"
	p.TransferMode = models.TransferModeDirect
	p.DBName = "wp_size"
	p.DBUser = "wp_user"
	p.LocalDest = t.TempDir()
	p.SizeChangeWarnPercent = 20
	created, err := store.CreateProfile(ctx, &p, models.ProfileSecrets{DBPassword: "s3cr3t!'$"})
	if err != nil {
		t.Fatalf("CreateProfile: %v", err)
	}

	t.Setenv("GO_WANT_HELPER_PROCESS", "1")
	t.Setenv("HELPER_DUMP_MODE", "ok")

	// Run 1 establishes baseline -> no warning.
	r1, err := eng.RunBackup(ctx, created.ID, models.RunTriggerCLI, nil)
	if err != nil {
		t.Fatalf("run 1 failed: %v", err)
	}
	if r1.WarningMessage != "" || alertPayload != nil {
		t.Fatalf("unexpected warning on baseline run: warn=%q alert=%v", r1.WarningMessage, alertPayload)
	}

	// Run 2 jumps massively in size -> success + warning + webhook alert.
	t.Setenv("HELPER_DUMP_MODE", "large")
	sawWarnEvent := false
	r2, err := eng.RunBackup(ctx, created.ID, models.RunTriggerCLI, func(ev models.ProgressEvent) {
		if ev.Stage == "warning" && strings.Contains(ev.Message, "Backup size grew") {
			sawWarnEvent = true
		}
	})
	if err != nil {
		t.Fatalf("run 2 failed: %v", err)
	}
	if r2.Status != models.RunStatusSuccess || !r2.CRCVerified {
		t.Fatalf("expected verified success even with warning: %+v", r2)
	}
	if !strings.Contains(r2.WarningMessage, "Backup size grew") || !sawWarnEvent {
		t.Fatalf("expected size anomaly warning & event, got warn=%q sawEvent=%v", r2.WarningMessage, sawWarnEvent)
	}
	summary, _ := alertPayload["text"].(string)
	if !strings.Contains(summary, "Size Check Site") || !strings.Contains(summary, "warning") {
		t.Fatalf("expected warning webhook alert, got: %#v", alertPayload)
	}

	// Run 3 with SizeChangeWarnPercent=0 disables warning.
	alertPayload = nil
	created.SizeChangeWarnPercent = 0
	if _, err := store.UpdateProfile(ctx, created, models.SecretUpdates{}); err != nil {
		t.Fatalf("UpdateProfile disable: %v", err)
	}
	t.Setenv("HELPER_DUMP_MODE", "ok")
	r3, err := eng.RunBackup(ctx, created.ID, models.RunTriggerCLI, nil)
	if err != nil {
		t.Fatalf("run 3 failed: %v", err)
	}
	if r3.WarningMessage != "" || alertPayload != nil {
		t.Fatalf("expected no warning when threshold=0, got warn=%q alert=%v", r3.WarningMessage, alertPayload)
	}
}
