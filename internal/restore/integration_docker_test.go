//go:build integration

package restore

import (
	"context"
	"crypto/rand"
	"os/exec"
	"strings"
	"testing"

	"github.com/ManveruPL/Database-Backups/internal/backup"
	"github.com/ManveruPL/Database-Backups/internal/crypto"
	"github.com/ManveruPL/Database-Backups/internal/models"
	"github.com/ManveruPL/Database-Backups/internal/storage"
)

const (
	dockerSrcDBPass     = `s3cr3t!'"$&;`
	dockerRestoreDBPass = `r3st0r3!'"$&;`
	dockerSSHPass       = "ssh-test-pass"
)

func setupRestoreTestUser(t *testing.T, dbName, userName, password string) {
	t.Helper()
	sql := "SET GLOBAL log_bin_trust_function_creators = 1; " +
		"CREATE DATABASE IF NOT EXISTS `" + dbName + "` CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci; " +
		"CREATE USER IF NOT EXISTS '" + userName + "'@'%' IDENTIFIED BY '" + strings.ReplaceAll(strings.ReplaceAll(password, `\`, `\\`), `'`, `\'`) + "'; " +
		"GRANT ALL PRIVILEGES ON `" + dbName + "`.* TO '" + userName + "'@'%'; " +
		"FLUSH PRIVILEGES;"
	out, err := exec.Command("docker", "exec", "netivo-test-mysql-restore", "mysql", "-uroot", "-prootpass", "-e", sql).CombinedOutput()
	if err != nil {
		t.Fatalf("setupRestoreTestUser failed: %v (%s)", err, string(out))
	}
}

func queryHexPostsFromContainer(t *testing.T, container, dbName string) string {
	t.Helper()
	out, err := exec.Command("docker", "exec", container, "mysql", "-uroot", "-prootpass", "--default-character-set=utf8mb4", dbName,
		"-N", "-B", "-e", "SELECT id, HEX(post_title), HEX(post_content), HEX(meta_serialized) FROM wp_posts ORDER BY id;").Output()
	if err != nil {
		t.Fatalf("query %s.%s: %v", container, dbName, err)
	}
	return strings.TrimSpace(string(out))
}

func queryBlobsHex(t *testing.T, container, dbName string) string {
	t.Helper()
	out, err := exec.Command("docker", "exec", container, "mysql", "-uroot", "-prootpass", dbName,
		"-N", "-B", "-e", "SELECT id, label, HEX(payload) FROM wp_blobs ORDER BY id;").Output()
	if err != nil {
		t.Fatalf("query blobs %s.%s: %v", container, dbName, err)
	}
	return strings.TrimSpace(string(out))
}

func newIntegrationEngines(t *testing.T) (*Engine, *backup.Engine, *storage.Store) {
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
	bEng := backup.NewEngine(store)
	rEng := NewEngine(store, bEng)
	return rEng, bEng, store
}

func TestDockerVerifySandboxAndCrossUserRestore(t *testing.T) {
	ctx := context.Background()
	rEng, bEng, store := newIntegrationEngines(t)

	// 1. Backup wp_test from mysql-source via SSH stream.
	srcProfile := models.NewDefaultProfile()
	srcProfile.Name = "Docker Source"
	srcProfile.TransferMode = models.TransferModeSSHStream
	srcProfile.DBHost = "mysql-source"
	srcProfile.DBPort = 3306
	srcProfile.DBName = "wp_test"
	srcProfile.DBUser = "wp_user"
	srcProfile.SSHHost = "127.0.0.1"
	srcProfile.SSHPort = 2222
	srcProfile.SSHUser = "backup"
	srcProfile.SSHAuthType = models.SSHAuthPassword
	srcProfile.LocalDest = t.TempDir()

	createdSrc, err := store.CreateProfile(ctx, &srcProfile, models.ProfileSecrets{
		DBPassword:  dockerSrcDBPass,
		SSHPassword: dockerSSHPass,
	})
	if err != nil {
		t.Fatalf("CreateProfile src: %v", err)
	}

	bRun, err := bEng.RunBackup(ctx, createdSrc.ID, models.RunTriggerCLI, nil)
	if err != nil {
		t.Fatalf("RunBackup failed: %v", err)
	}

	// 2. Level 1 offline deep inspection detects DEFINER, tables, trigger, and view.
	insp, err := rEng.VerifyFile(ctx, bRun.ID, bRun.FilePath, models.RunTriggerCLI)
	if err != nil {
		t.Fatalf("VerifyFile: %v", err)
	}
	if !insp.Valid {
		t.Fatalf("expected Valid=true, got err=%q", insp.Error)
	}
	if !insp.HasDefiner {
		t.Fatalf("expected HasDefiner=true for dump with trigger + DEFINER view, got %+v", insp)
	}
	if insp.TableCount != 3 || insp.TriggerCount < 1 || insp.ViewCount < 1 {
		showViews, _ := exec.Command("docker", "exec", "netivo-test-mysql-source", "mysql", "-uroot", "-prootpass", "wp_test", "-N", "-B", "-e", "SHOW FULL TABLES;").Output()
		t.Fatalf("unexpected inspect counts: tables=%d (%v) triggers=%d views=%d (db tables: %s)",
			insp.TableCount, insp.Tables, insp.TriggerCount, insp.ViewCount, strings.TrimSpace(string(showViews)))
	}

	// 3. Level 2 live sandbox test-restore into mysql-restore temp DB (using root to create temp DB)
	// and verify the temporary DB is dropped automatically afterwards.
	sandboxRes, err := rEng.RunTestRestore(ctx, models.RestoreRequest{
		SourceRunID: bRun.ID,
		Target: models.RestoreTarget{
			Mode:         models.RestoreTargetCustom,
			TransferMode: models.TransferModeSSHStream,
			DBHost:       "mysql-restore",
			DBPort:       3306,
			DBName:       "wp_restore",
			DBUser:       "root",
			SSHHost:      "127.0.0.1",
			SSHPort:      2222,
			SSHUser:      "backup",
			SSHAuthType:  models.SSHAuthPassword,
		},
		TargetSecrets: models.RestoreTargetSecrets{
			DBPassword:  "rootpass",
			SSHPassword: dockerSSHPass,
		},
	}, models.RunTriggerCLI, nil)
	if err != nil {
		t.Fatalf("RunTestRestore temp DB failed: %v", err)
	}
	if sandboxRes.TablesCount != 3 {
		t.Fatalf("expected 3 tables verified in sandbox, got %d", sandboxRes.TablesCount)
	}
	dbsOut, _ := exec.Command("docker", "exec", "netivo-test-mysql-restore", "mysql", "-uroot", "-prootpass", "-N", "-B", "-e", "SHOW DATABASES LIKE 'netivo_test_%';").Output()
	if strings.TrimSpace(string(dbsOut)) != "" {
		t.Fatalf("expected temp DB dropped after sandbox check, found: %q", string(dbsOut))
	}

	// 4. Cross-user restore with non-privileged user and special-char password across ssh_stream and ssh_sftp.
	expectedPosts := queryHexPostsFromContainer(t, "netivo-test-mysql-source", "wp_test")
	expectedBlobs := queryBlobsHex(t, "netivo-test-mysql-source", "wp_test")

	for _, tc := range []struct {
		mode string
		db   string
		user string
	}{
		{models.TransferModeSSHStream, "wp_restored_stream", "restore_stream"},
		{models.TransferModeSSHSFTP, "wp_restored_sftp", "restore_sftp"},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			setupRestoreTestUser(t, tc.db, tc.user, dockerRestoreDBPass)
			res, err := rEng.RunRestore(ctx, models.RestoreRequest{
				SourceRunID: bRun.ID,
				Target: models.RestoreTarget{
					Mode:         models.RestoreTargetCustom,
					TransferMode: tc.mode,
					DBHost:       "mysql-restore",
					DBPort:       3306,
					DBName:       tc.db,
					DBUser:       tc.user,
					SSHHost:      "127.0.0.1",
					SSHPort:      2222,
					SSHUser:      "backup",
					SSHAuthType:  models.SSHAuthPassword,
				},
				TargetSecrets: models.RestoreTargetSecrets{
					DBPassword:  dockerRestoreDBPass,
					SSHPassword: dockerSSHPass,
				},
				Options: models.RestoreOptions{
					StripDefiner:       true,
					DropExistingTables: true,
					ConfirmDBName:      tc.db,
				},
			}, models.RunTriggerCLI, nil)
			if err != nil {
				t.Fatalf("RunRestore (%s) failed: %v", tc.mode, err)
			}
			if res.TablesCount != 3 {
				t.Fatalf("expected 3 restored tables, got %d", res.TablesCount)
			}
			gotPosts := queryHexPostsFromContainer(t, "netivo-test-mysql-restore", tc.db)
			if gotPosts != expectedPosts {
				t.Fatalf("UTF-8/emoji mismatch (%s):\ngot=%s\nwant=%s", tc.mode, gotPosts, expectedPosts)
			}
			gotBlobs := queryBlobsHex(t, "netivo-test-mysql-restore", tc.db)
			if gotBlobs != expectedBlobs {
				t.Fatalf("binary blob mismatch (%s):\ngot=%s\nwant=%s", tc.mode, gotBlobs, expectedBlobs)
			}
		})
	}

	// 5. Mid-restore cancel leaves no remote temp .sql.gz or .cnf files behind.
	cancelCtx, cancel := context.WithCancel(ctx)
	cancel()
	_, _ = rEng.RunRestore(cancelCtx, models.RestoreRequest{
		SourceRunID: bRun.ID,
		Target: models.RestoreTarget{
			Mode:         models.RestoreTargetCustom,
			TransferMode: models.TransferModeSSHSFTP,
			DBHost:       "mysql-restore",
			DBPort:       3306,
			DBName:       "wp_restored_sftp",
			DBUser:       "restore_sftp",
			SSHHost:      "127.0.0.1",
			SSHPort:      2222,
			SSHUser:      "backup",
			SSHAuthType:  models.SSHAuthPassword,
		},
		TargetSecrets: models.RestoreTargetSecrets{
			DBPassword:  dockerRestoreDBPass,
			SSHPassword: dockerSSHPass,
		},
		Options: models.RestoreOptions{
			StripDefiner:  true,
			ConfirmDBName: "wp_restored_sftp",
		},
	}, models.RunTriggerCLI, nil)

	tmpOut, _ := exec.Command("docker", "exec", "netivo-test-ssh", "sh", "-c", "ls -A /home/backup/tmp 2>/dev/null").Output()
	if strings.TrimSpace(string(tmpOut)) != "" {
		t.Fatalf("leftover remote temp files found after cancel: %q", string(tmpOut))
	}
}
