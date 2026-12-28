package backup

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/ManveruPL/Database-Backups/internal/models"
	"golang.org/x/crypto/ssh"
)

func runSSHStream(
	ctx context.Context,
	p models.Profile,
	secrets models.ProfileSecrets,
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

	cmd, err := BuildSSHStreamCommand(p, caps, secrets.DBPassword != "")
	if err != nil {
		return 0, err
	}

	session, err := conn.Client.NewSession()
	if err != nil {
		return 0, fmt.Errorf("SSH new session: %w", err)
	}
	defer session.Close()

	stdout, err := session.StdoutPipe()
	if err != nil {
		return 0, fmt.Errorf("SSH stdout pipe: %w", err)
	}
	errBuf := &boundedBuffer{max: maxStderrBytes}
	session.Stderr = errBuf

	var stdinPipe io.WriteCloser
	if secrets.DBPassword != "" {
		stdinPipe, err = session.StdinPipe()
		if err != nil {
			return 0, fmt.Errorf("SSH stdin pipe: %w", err)
		}
	}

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

	emit("dumping", 0, 0, 0, fmt.Sprintf("Streaming %s dump via SSH (%s, gzip -%d)", p.DBName, caps.Binary, p.GzipLevel))

	if err := session.Start(cmd); err != nil {
		return 0, fmt.Errorf("SSH start dump command: %w", err)
	}

	if stdinPipe != nil {
		_, wErr := io.WriteString(stdinPipe, secrets.DBPassword+"\n")
		cErr := stdinPipe.Close()
		if wErr != nil {
			_ = session.Close()
			return 0, fmt.Errorf("send DB password over SSH stdin: %w", wErr)
		}
		if cErr != nil {
			_ = session.Close()
			return 0, fmt.Errorf("close SSH stdin: %w", cErr)
		}
	}

	// Abort the session promptly if context is cancelled while copying.
	copyDone := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			_ = session.Signal(ssh.SIGKILL)
			_ = session.Close()
		case <-copyDone:
		}
	}()

	pw := newProgressWriter(partFile, "dumping", 0, emit)
	written, copyErr := io.Copy(pw, stdout)
	close(copyDone)

	waitErr := session.Wait()
	closeErr := closeFile()

	if ctx.Err() != nil {
		return written, ctx.Err()
	}
	if copyErr != nil {
		return written, fmt.Errorf("stream copy failed: %w", copyErr)
	}
	if waitErr != nil {
		msg := strings.TrimSpace(errBuf.String())
		if msg != "" {
			return written, fmt.Errorf("remote dump failed: %w (%s)", waitErr, msg)
		}
		return written, fmt.Errorf("remote dump failed: %w", waitErr)
	}
	if closeErr != nil {
		return written, fmt.Errorf("close partial backup file: %w", closeErr)
	}
	pw.Flush()
	return written, nil
}
