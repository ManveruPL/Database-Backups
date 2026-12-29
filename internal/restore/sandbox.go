package restore

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/ManveruPL/Database-Backups/internal/backup"
	"github.com/ManveruPL/Database-Backups/internal/models"
	"github.com/klauspost/compress/gzip"
)

func randomHex(numBytes int) (string, error) {
	b := make([]byte, numBytes)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func runTempDBSandbox(
	ctx context.Context,
	target resolvedTarget,
	restoreID string,
	sourcePath string,
	inspectRes *models.BackupInspectResult,
	opts models.RestoreOptions,
	mysqlBinOverride string,
	configuredDumpPath string,
	hkOpts backup.HostKeyOptions,
	emit func(stage string, processed, total int64, bps float64, msg string),
) (bytesProcessed int64, tableCount int, warnings []string, tempDBName string, err error) {
	hexID, err := randomHex(4)
	if err != nil {
		return 0, 0, nil, "", fmt.Errorf("generate temp DB id: %w", err)
	}
	tempDBName = "netivo_test_" + hexID

	// Check server type and refuse to overwrite an existing temp DB.
	verOut, err := execTargetSQL(ctx, target, "", "SELECT VERSION();", mysqlBinOverride, configuredDumpPath, hkOpts)
	if err != nil {
		return 0, 0, nil, tempDBName, fmt.Errorf("connect to sandbox server: %w", err)
	}
	isMariaDB := strings.Contains(strings.ToLower(verOut), "mariadb")

	exists, _, err := checkDBStatusWithSQL(func(dbName, stmt string) (string, error) {
		return execTargetSQL(ctx, target, dbName, stmt, mysqlBinOverride, configuredDumpPath, hkOpts)
	}, tempDBName)
	if err != nil {
		return 0, 0, nil, tempDBName, fmt.Errorf("check temp database existence: %w", err)
	}
	if exists {
		return 0, 0, nil, tempDBName, fmt.Errorf("temporary database %q already exists; refusing to touch it", tempDBName)
	}

	tempIdent, err := quoteSQLIdent(tempDBName)
	if err != nil {
		return 0, 0, nil, tempDBName, err
	}
	emit("preparing", 0, 0, 0, fmt.Sprintf("Creating temporary database %s", tempDBName))
	createStmt := fmt.Sprintf("CREATE DATABASE %s CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;\n", tempIdent)
	if _, err := execTargetSQL(ctx, target, "", createStmt, mysqlBinOverride, configuredDumpPath, hkOpts); err != nil {
		return 0, 0, nil, tempDBName, fmt.Errorf("create temp database %s: %w", tempDBName, err)
	}

	if !opts.KeepTestDB {
		defer func() {
			dropCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			emit("cleanup", bytesProcessed, bytesProcessed, 0, fmt.Sprintf("Dropping temporary database %s", tempDBName))
			_, _ = execTargetSQL(dropCtx, target, "", fmt.Sprintf("DROP DATABASE IF EXISTS %s;\n", tempIdent), mysqlBinOverride, configuredDumpPath, hkOpts)
		}()
	}

	sandboxTarget := target
	sandboxTarget.Profile.DBName = tempDBName

	filterOpts := FilterOptions{
		StripDefiner:        true,
		StripMariaDBSandbox: !isMariaDB,
		StripGTID:           true,
	}

	switch sandboxTarget.Profile.TransferMode {
	case models.TransferModeDirect:
		bytesProcessed, err = runDirectRestore(ctx, sandboxTarget, sourcePath, inspectRes.IsGzip, filterOpts, mysqlBinOverride, configuredDumpPath, emit)
	case models.TransferModeSSHStream:
		bytesProcessed, err = runSSHStreamRestore(ctx, sandboxTarget, sourcePath, inspectRes.IsGzip, filterOpts, hkOpts, emit)
	case models.TransferModeSSHSFTP:
		bytesProcessed, err = runSSHSFTPRestore(ctx, sandboxTarget, restoreID, sourcePath, inspectRes.IsGzip, filterOpts, hkOpts, emit)
	default:
		err = fmt.Errorf("unsupported transfer mode %q", sandboxTarget.Profile.TransferMode)
	}
	if err != nil {
		return bytesProcessed, 0, warnings, tempDBName, err
	}

	emit("verifying", bytesProcessed, bytesProcessed, 0, fmt.Sprintf("Verifying imported tables in %s", tempDBName))
	restoredTables, countErr := countTargetTables(ctx, sandboxTarget, mysqlBinOverride, configuredDumpPath, hkOpts)
	if countErr != nil {
		warnings = append(warnings, fmt.Sprintf("Could not count imported tables: %v", countErr))
	} else {
		tableCount = restoredTables
		if inspectRes.TableCount > 0 && restoredTables == 0 {
			return bytesProcessed, 0, warnings, tempDBName, fmt.Errorf("sandbox restore imported 0 tables (expected %d)", inspectRes.TableCount)
		}
		if inspectRes.TableCount != restoredTables {
			warnings = append(warnings, fmt.Sprintf("Imported table count (%d) differs from offline inspection (%d)", restoredTables, inspectRes.TableCount))
		}
	}
	if opts.KeepTestDB {
		warnings = append(warnings, fmt.Sprintf("Temporary database %s was kept for manual inspection", tempDBName))
	}
	return bytesProcessed, tableCount, warnings, tempDBName, nil
}

func runDockerSandbox(
	ctx context.Context,
	sourcePath string,
	inspectRes *models.BackupInspectResult,
	opts models.RestoreOptions,
	emit func(stage string, processed, total int64, bps float64, msg string),
) (bytesProcessed int64, tableCount int, warnings []string, containerName string, err error) {
	dockerBin, err := exec.LookPath("docker")
	if err != nil {
		return 0, 0, nil, "", fmt.Errorf("docker CLI not found in PATH: %w", err)
	}
	infoCtx, infoCancel := context.WithTimeout(ctx, 10*time.Second)
	defer infoCancel()
	if out, err := exec.CommandContext(infoCtx, dockerBin, "info", "--format", "{{.ServerVersion}}").CombinedOutput(); err != nil {
		return 0, 0, nil, "", fmt.Errorf("docker daemon is not reachable: %w (%s)", err, strings.TrimSpace(string(out)))
	}

	image := strings.TrimSpace(opts.DockerImage)
	if image == "" {
		image = "mysql:8.0"
	}
	isMariaDB := strings.Contains(strings.ToLower(image), "mariadb")

	hexID, err := randomHex(4)
	if err != nil {
		return 0, 0, nil, "", fmt.Errorf("generate container id: %w", err)
	}
	rootPW, err := randomHex(12)
	if err != nil {
		return 0, 0, nil, "", fmt.Errorf("generate container root password: %w", err)
	}
	containerName = "netivo-test-restore-" + hexID
	const dbName = "netivo_test"

	emit("preparing", 0, 0, 0, fmt.Sprintf("Starting ephemeral Docker container %s (%s)", containerName, image))
	envPW := "MYSQL_ROOT_PASSWORD=" + rootPW
	envDB := "MYSQL_DATABASE=" + dbName
	if isMariaDB {
		envPW = "MARIADB_ROOT_PASSWORD=" + rootPW
		envDB = "MARIADB_DATABASE=" + dbName
	}

	runArgs := []string{
		"run", "-d",
		"--name", containerName,
		"-p", "127.0.0.1:0:3306",
		"-e", envPW,
		"-e", envDB,
		image,
		"--character-set-server=utf8mb4",
		"--collation-server=utf8mb4_unicode_ci",
	}
	if out, err := exec.CommandContext(ctx, dockerBin, runArgs...).CombinedOutput(); err != nil {
		return 0, 0, nil, containerName, fmt.Errorf("start docker container %s: %w (%s)", image, err, strings.TrimSpace(string(out)))
	}

	if !opts.KeepTestDB {
		defer func() {
			rmCtx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			emit("cleanup", bytesProcessed, bytesProcessed, 0, fmt.Sprintf("Removing ephemeral container %s", containerName))
			_ = exec.CommandContext(rmCtx, dockerBin, "rm", "-f", containerName).Run()
		}()
	}

	// Wait for DB engine readiness inside container (up to 90s).
	emit("waiting", 0, 0, 0, fmt.Sprintf("Waiting for %s to accept connections", image))
	ready := false
	deadline := time.Now().Add(90 * time.Second)
	for time.Now().Before(deadline) {
		if ctx.Err() != nil {
			return 0, 0, nil, containerName, ctx.Err()
		}
		probeCtx, probeCancel := context.WithTimeout(ctx, 5*time.Second)
		cmd := exec.CommandContext(probeCtx, dockerBin, "exec", "-e", "MYSQL_PWD="+rootPW, containerName,
			"sh", "-c", `if command -v mysql >/dev/null 2>&1; then CLI=mysql; else CLI=mariadb; fi; "$CLI" -uroot -N -B -e "SELECT 1;" `+dbName)
		out, pErr := cmd.CombinedOutput()
		probeCancel()
		if pErr == nil && strings.Contains(string(out), "1") {
			ready = true
			break
		}
		time.Sleep(1500 * time.Millisecond)
	}
	if !ready {
		return 0, 0, nil, containerName, fmt.Errorf("ephemeral container %s did not become ready within 90s", containerName)
	}

	srcInfo, err := os.Stat(sourcePath)
	if err != nil {
		return 0, 0, nil, containerName, fmt.Errorf("stat source file: %w", err)
	}
	srcFile, err := os.Open(sourcePath)
	if err != nil {
		return 0, 0, nil, containerName, fmt.Errorf("open source file: %w", err)
	}
	defer srcFile.Close()

	pr := newProgressReader(&ctxReader{ctx: ctx, r: srcFile}, "restoring", srcInfo.Size(), emit)
	var sqlStream io.Reader = pr
	var gz *gzip.Reader
	if inspectRes.IsGzip {
		gz, err = gzip.NewReader(pr)
		if err != nil {
			return 0, 0, nil, containerName, fmt.Errorf("open gzip stream: %w", err)
		}
		defer gz.Close()
		sqlStream = gz
	}
	sqlStream = NewFilterReader(sqlStream, FilterOptions{
		StripDefiner:        true,
		StripMariaDBSandbox: !isMariaDB,
		StripGTID:           true,
	})

	emit("restoring", 0, srcInfo.Size(), 0, fmt.Sprintf("Importing backup into Docker container %s", containerName))
	impCmd := exec.CommandContext(ctx, dockerBin, "exec", "-i", "-e", "MYSQL_PWD="+rootPW, containerName,
		"sh", "-c", `if command -v mysql >/dev/null 2>&1; then CLI=mysql; else CLI=mariadb; fi; exec "$CLI" -uroot --default-character-set=utf8mb4 `+dbName)
	errBuf := &boundedBuffer{max: maxStderrBytes}
	impCmd.Stderr = errBuf
	stdinPipe, err := impCmd.StdinPipe()
	if err != nil {
		return 0, 0, nil, containerName, fmt.Errorf("docker exec stdin pipe: %w", err)
	}
	if err := impCmd.Start(); err != nil {
		return 0, 0, nil, containerName, fmt.Errorf("docker exec start: %w", err)
	}
	_, copyErr := io.Copy(stdinPipe, sqlStream)
	_ = stdinPipe.Close()
	waitErr := impCmd.Wait()
	var gzCloseErr error
	if gz != nil {
		gzCloseErr = gz.Close()
	}
	bytesProcessed = pr.Total()
	if ctx.Err() != nil {
		return bytesProcessed, 0, warnings, containerName, ctx.Err()
	}
	if waitErr != nil {
		return bytesProcessed, 0, warnings, containerName, fmt.Errorf("docker sandbox import failed: %w (%s)", waitErr, strings.TrimSpace(errBuf.String()))
	}
	if copyErr != nil {
		return bytesProcessed, 0, warnings, containerName, fmt.Errorf("stream backup into docker sandbox failed: %w", copyErr)
	}
	if gzCloseErr != nil {
		return bytesProcessed, 0, warnings, containerName, fmt.Errorf("gzip CRC verification failed: %w", gzCloseErr)
	}
	pr.Flush()

	emit("verifying", bytesProcessed, bytesProcessed, 0, "Verifying imported tables in Docker sandbox")
	cntCmd := exec.CommandContext(ctx, dockerBin, "exec", "-e", "MYSQL_PWD="+rootPW, containerName,
		"sh", "-c", `if command -v mysql >/dev/null 2>&1; then CLI=mysql; else CLI=mariadb; fi; "$CLI" -uroot -N -B -e "SELECT COUNT(*) FROM information_schema.TABLES WHERE TABLE_SCHEMA='`+dbName+`' AND TABLE_TYPE='BASE TABLE';"`)
	var cntOut bytes.Buffer
	cntCmd.Stdout = &cntOut
	if err := cntCmd.Run(); err != nil {
		warnings = append(warnings, fmt.Sprintf("Could not count imported tables in Docker sandbox: %v", err))
	} else {
		n, pErr := strconv.Atoi(strings.TrimSpace(cntOut.String()))
		if pErr == nil {
			tableCount = n
			if inspectRes.TableCount > 0 && n == 0 {
				return bytesProcessed, 0, warnings, containerName, fmt.Errorf("docker sandbox imported 0 tables (expected %d)", inspectRes.TableCount)
			}
			if inspectRes.TableCount != n {
				warnings = append(warnings, fmt.Sprintf("Imported table count (%d) differs from offline inspection (%d)", n, inspectRes.TableCount))
			}
		}
	}
	if opts.KeepTestDB {
		warnings = append(warnings, fmt.Sprintf("Ephemeral Docker container %s was kept running for manual inspection", containerName))
	}
	return bytesProcessed, tableCount, warnings, containerName, nil
}
