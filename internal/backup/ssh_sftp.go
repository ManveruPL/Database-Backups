package backup

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"strings"
	"time"

	"github.com/ManveruPL/Database-Backups/internal/models"
	"github.com/pkg/sftp"
)

func runSSHSFTP(
	ctx context.Context,
	p models.Profile,
	secrets models.ProfileSecrets,
	runID string,
	partPath string,
	hkOpts HostKeyOptions,
	emit func(stage string, bytesWritten, totalBytes int64, bps float64, msg string),
) (int64, error) {
	if secrets.DBPassword != "" {
		if err := ValidatePasswordForStdin(secrets.DBPassword); err != nil {
			return 0, err
		}
	}

	emit("connecting", 0, 0, 0, fmt.Sprintf("Connecting to SSH server %s:%d", p.SSHHost, p.SSHPort))
	conn, err := DialSSH(ctx, p, secrets, hkOpts)
	if err != nil {
		return 0, err
	}
	defer conn.Close()

	probeOut, probeErr, err := RunSSHCommand(ctx, conn.Client, BuildRemoteProbeCommand(), "")
	if err != nil {
		return 0, fmt.Errorf("remote tool probe failed: %w (%s)", err, strings.TrimSpace(probeErr))
	}
	caps, hasGzip, err := ParseRemoteProbe(probeOut)
	if err != nil {
		return 0, err
	}
	if !hasGzip {
		return 0, errors.New("gzip not found in remote PATH")
	}

	// Resolve and ensure writable remote temp directory.
	var tmpCmd string
	if strings.TrimSpace(p.SSHRemoteTmp) != "" {
		if err := ValidateSafeString("ssh_remote_tmp", p.SSHRemoteTmp); err != nil {
			return 0, err
		}
		q := ShellQuote(strings.TrimSpace(p.SSHRemoteTmp))
		tmpCmd = fmt.Sprintf("mkdir -p %s && cd %s && pwd", q, q)
	} else {
		tmpCmd = `d="$HOME/tmp"; mkdir -p "$d" && cd "$d" && pwd`
	}
	tmpOut, tmpErr, err := RunSSHCommand(ctx, conn.Client, tmpCmd, "")
	if err != nil {
		return 0, fmt.Errorf("prepare remote temp directory: %w (%s)", err, strings.TrimSpace(tmpErr))
	}
	remoteDir := strings.TrimSpace(tmpOut)
	if remoteDir == "" {
		return 0, errors.New("could not determine remote temp directory")
	}

	remoteFile := path.Join(remoteDir, fmt.Sprintf("netivo_%s.sql.gz", SanitizeFilename(runID)))
	defer func() {
		cleanCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_, _, _ = RunSSHCommand(cleanCtx, conn.Client, "rm -f "+ShellQuote(remoteFile), "")
	}()

	dumpCmd, err := BuildSSHSFTPDumpCommand(p, caps, remoteFile, secrets.DBPassword != "")
	if err != nil {
		return 0, err
	}

	emit("dumping", 0, 0, 0, fmt.Sprintf("Creating remote compressed dump (%s, gzip -%d)", caps.Binary, p.GzipLevel))
	_, dumpErrStr, err := RunSSHCommand(ctx, conn.Client, dumpCmd, secrets.DBPassword)
	if err != nil {
		msg := strings.TrimSpace(dumpErrStr)
		if msg != "" {
			return 0, fmt.Errorf("remote dump failed: %w (%s)", err, msg)
		}
		return 0, fmt.Errorf("remote dump failed: %w", err)
	}

	sftpClient, err := sftp.NewClient(conn.Client)
	if err != nil {
		return 0, fmt.Errorf("open SFTP session: %w", err)
	}
	defer sftpClient.Close()

	remoteStat, err := sftpClient.Stat(remoteFile)
	if err != nil {
		return 0, fmt.Errorf("stat remote backup file: %w", err)
	}
	if remoteStat.Size() == 0 {
		return 0, errors.New("remote compressed backup file is empty")
	}

	src, err := sftpClient.Open(remoteFile)
	if err != nil {
		return 0, fmt.Errorf("open remote backup file via SFTP: %w", err)
	}
	defer src.Close()

	partFile, err := os.OpenFile(partPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return 0, fmt.Errorf("create partial backup file: %w", err)
	}
	fileClosed := false
	closeFile := func() error {
		if fileClosed {
			return nil
		}
		fileClosed = true
		return partFile.Close()
	}
	defer func() { _ = closeFile() }()

	emit("downloading", 0, remoteStat.Size(), 0, fmt.Sprintf("Downloading %s via SFTP", remoteFile))
	pw := newProgressWriter(partFile, "downloading", remoteStat.Size(), emit)
	written, copyErr := io.Copy(pw, &ctxReader{ctx: ctx, r: src})
	closeErr := closeFile()

	if ctx.Err() != nil {
		return written, ctx.Err()
	}
	if copyErr != nil {
		return written, fmt.Errorf("SFTP download failed: %w", copyErr)
	}
	if closeErr != nil {
		return written, fmt.Errorf("close partial backup file: %w", closeErr)
	}
	pw.Flush()
	return written, nil
}

type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (c *ctxReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}
