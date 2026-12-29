package restore

import (
	"context"
	"fmt"
	"io"
	"os"
	"path"
	"strings"
	"time"

	"github.com/ManveruPL/Database-Backups/internal/backup"
	"github.com/klauspost/compress/gzip"
	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

func prepareLocalGzipForUpload(sourcePath string, isGzip bool, filterOpts FilterOptions) (uploadPath string, cleanup func(), err error) {
	if isGzip && !filterOpts.anyEnabled() {
		return sourcePath, func() {}, nil
	}

	src, err := os.Open(sourcePath)
	if err != nil {
		return "", func() {}, fmt.Errorf("open source file: %w", err)
	}
	defer src.Close()

	var sqlStream io.Reader = src
	var gzIn *gzip.Reader
	if isGzip {
		gzIn, err = gzip.NewReader(src)
		if err != nil {
			return "", func() {}, fmt.Errorf("open gzip stream: %w", err)
		}
		defer gzIn.Close()
		sqlStream = gzIn
	}
	sqlStream = NewFilterReader(sqlStream, filterOpts)

	tmp, err := os.CreateTemp("", "netivo_restore_*.sql.gz")
	if err != nil {
		return "", func() {}, fmt.Errorf("create temp filtered archive: %w", err)
	}
	tmpPath := tmp.Name()
	cleanup = func() { _ = os.Remove(tmpPath) }

	gzOut, err := gzip.NewWriterLevel(tmp, gzip.BestSpeed)
	if err != nil {
		_ = tmp.Close()
		cleanup()
		return "", func() {}, fmt.Errorf("create temp gzip writer: %w", err)
	}
	if _, err := io.Copy(gzOut, sqlStream); err != nil {
		_ = gzOut.Close()
		_ = tmp.Close()
		cleanup()
		return "", func() {}, fmt.Errorf("filter backup stream: %w", err)
	}
	if err := gzOut.Close(); err != nil {
		_ = tmp.Close()
		cleanup()
		return "", func() {}, fmt.Errorf("finalize temp gzip archive: %w", err)
	}
	if gzIn != nil {
		if err := gzIn.Close(); err != nil {
			_ = tmp.Close()
			cleanup()
			return "", func() {}, fmt.Errorf("verify source gzip CRC: %w", err)
		}
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return "", func() {}, fmt.Errorf("close temp filtered archive: %w", err)
	}
	return tmpPath, cleanup, nil
}

func runSSHSFTPRestore(
	ctx context.Context,
	target resolvedTarget,
	restoreID string,
	sourcePath string,
	isGzip bool,
	filterOpts FilterOptions,
	hkOpts backup.HostKeyOptions,
	emit func(stage string, processed, total int64, bps float64, msg string),
) (int64, error) {
	uploadPath, cleanLocal, err := prepareLocalGzipForUpload(sourcePath, isGzip, filterOpts)
	if err != nil {
		return 0, err
	}
	defer cleanLocal()

	localStat, err := os.Stat(uploadPath)
	if err != nil {
		return 0, fmt.Errorf("stat upload file: %w", err)
	}

	emit("connecting", 0, localStat.Size(), 0, fmt.Sprintf("Connecting to SSH server %s:%d", target.Profile.SSHHost, target.Profile.SSHPort))
	conn, err := backup.DialSSH(ctx, target.Profile, target.Secrets, hkOpts)
	if err != nil {
		return 0, err
	}
	defer conn.Close()

	probeOut, probeErr, err := backup.RunSSHCommand(ctx, conn.Client, buildRemoteRestoreProbeCommand(), "")
	if err != nil {
		return 0, fmt.Errorf("remote tool probe failed: %w (%s)", err, strings.TrimSpace(probeErr))
	}
	caps, err := parseRemoteRestoreProbe(probeOut)
	if err != nil {
		return 0, err
	}

	var tmpCmd string
	if strings.TrimSpace(target.Profile.SSHRemoteTmp) != "" {
		if err := backup.ValidateSafeString("ssh_remote_tmp", target.Profile.SSHRemoteTmp); err != nil {
			return 0, err
		}
		q := backup.ShellQuote(strings.TrimSpace(target.Profile.SSHRemoteTmp))
		tmpCmd = fmt.Sprintf("mkdir -p %s && cd %s && pwd", q, q)
	} else {
		tmpCmd = `d="$HOME/tmp"; mkdir -p "$d" && cd "$d" && pwd`
	}
	tmpOut, tmpErr, err := backup.RunSSHCommand(ctx, conn.Client, tmpCmd, "")
	if err != nil {
		return 0, fmt.Errorf("prepare remote temp directory: %w (%s)", err, strings.TrimSpace(tmpErr))
	}
	remoteDir := strings.TrimSpace(tmpOut)
	if remoteDir == "" {
		return 0, fmt.Errorf("could not determine remote temp directory")
	}

	remoteFile := path.Join(remoteDir, fmt.Sprintf("netivo_restore_%s.sql.gz", backup.SanitizeFilename(restoreID)))
	defer func() {
		cleanCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_, _, _ = backup.RunSSHCommand(cleanCtx, conn.Client, "rm -f "+backup.ShellQuote(remoteFile), "")
	}()

	var mysqlArgs []string
	trapParts := []string{backup.ShellQuote(remoteFile)}
	if target.Secrets.DBPassword != "" {
		cnfPath, cnfCleanup, err := CreateRemoteDefaultsFile(ctx, conn.Client, remoteDir, target.Secrets.DBPassword)
		if err != nil {
			return 0, err
		}
		defer cnfCleanup()
		mysqlArgs = append(mysqlArgs, "--defaults-extra-file="+cnfPath)
		trapParts = append(trapParts, backup.ShellQuote(cnfPath))
	}

	sftpClient, err := sftp.NewClient(conn.Client)
	if err != nil {
		return 0, fmt.Errorf("open SFTP session: %w", err)
	}
	defer sftpClient.Close()

	srcFile, err := os.Open(uploadPath)
	if err != nil {
		return 0, fmt.Errorf("open local archive: %w", err)
	}
	defer srcFile.Close()

	dstFile, err := sftpClient.OpenFile(remoteFile, os.O_CREATE|os.O_WRONLY|os.O_TRUNC)
	if err != nil {
		return 0, fmt.Errorf("create remote temp archive: %w", err)
	}
	_ = dstFile.Chmod(0o600)

	emit("uploading", 0, localStat.Size(), 0, fmt.Sprintf("Uploading %s via SFTP", remoteFile))
	pr := newProgressReader(&ctxReader{ctx: ctx, r: srcFile}, "uploading", localStat.Size(), emit)
	uploaded, copyErr := io.Copy(dstFile, pr)
	closeErr := dstFile.Close()
	if ctx.Err() != nil {
		return uploaded, ctx.Err()
	}
	if copyErr != nil {
		return uploaded, fmt.Errorf("SFTP upload failed: %w", copyErr)
	}
	if closeErr != nil {
		return uploaded, fmt.Errorf("close remote temp archive: %w", closeErr)
	}
	pr.Flush()

	remoteStat, err := sftpClient.Stat(remoteFile)
	if err != nil {
		return uploaded, fmt.Errorf("verify uploaded file size: %w", err)
	}
	if remoteStat.Size() != localStat.Size() {
		return uploaded, fmt.Errorf("uploaded file size mismatch: remote=%d local=%d", remoteStat.Size(), localStat.Size())
	}

	mysqlArgs = append(mysqlArgs, buildMySQLClientArgs(target.Profile, target.Profile.DBName)...)
	mysqlCmd := quoteCmdArgs(caps.CLIBin, mysqlArgs)
	gunzipWithFile := fmt.Sprintf("%s %s </dev/null", caps.GunzipCmd, backup.ShellQuote(remoteFile))
	cmd := buildPOSIXRestorePipeline(gunzipWithFile, mysqlCmd, strings.Join(trapParts, " "))

	session, err := conn.Client.NewSession()
	if err != nil {
		return uploaded, fmt.Errorf("SSH new session: %w", err)
	}
	defer session.Close()
	errBuf := &boundedBuffer{max: maxStderrBytes}
	session.Stderr = errBuf

	emit("restoring", uploaded, uploaded, 0, fmt.Sprintf("Importing %s into %s (%s)", remoteFile, target.Profile.DBName, caps.CLIBin))
	if err := session.Start(cmd); err != nil {
		return uploaded, fmt.Errorf("SSH start remote restore: %w", err)
	}

	done := make(chan error, 1)
	go func() { done <- session.Wait() }()
	select {
	case <-ctx.Done():
		_ = session.Signal(ssh.SIGKILL)
		_ = session.Close()
		<-done
		return uploaded, ctx.Err()
	case err = <-done:
		if err != nil {
			msg := strings.TrimSpace(errBuf.String())
			if msg != "" {
				return uploaded, fmt.Errorf("remote mysql restore failed: %w (%s)", err, msg)
			}
			return uploaded, fmt.Errorf("remote mysql restore failed: %w", err)
		}
	}

	return uploaded, nil
}
