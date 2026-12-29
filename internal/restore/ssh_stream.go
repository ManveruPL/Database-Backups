package restore

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/ManveruPL/Database-Backups/internal/backup"
	"github.com/klauspost/compress/gzip"
	"golang.org/x/crypto/ssh"
)

func buildPOSIXRestorePipeline(gunzipCmd, mysqlCmd, trapFiles string) string {
	var b strings.Builder
	if trapFiles != "" {
		fmt.Fprintf(&b, "trap 'rm -f %s' EXIT; ", trapFiles)
	}
	// Redirect mysql stdout to /dev/null so only FD 3 exit statuses appear in $st.
	// mysql stderr still flows directly to the SSH session stderr.
	fmt.Fprintf(&b,
		"st=$( ( ( %s; printf 'g:%%s\\n' \"$?\" >&3 ) | ( %s >/dev/null; printf 'm:%%s\\n' \"$?\" >&3 ) ) 3>&1 ); ",
		gunzipCmd, mysqlCmd,
	)
	b.WriteString("g_rc=1; m_rc=1; ")
	b.WriteString("for line in $st; do case \"$line\" in g:*) g_rc=\"${line#g:}\";; m:*) m_rc=\"${line#m:}\";; esac; done; ")
	b.WriteString("if [ \"$g_rc\" -ne 0 ]; then exit \"$g_rc\"; fi; ")
	b.WriteString("if [ \"$m_rc\" -ne 0 ]; then exit \"$m_rc\"; fi")
	return b.String()
}

func runSSHStreamRestore(
	ctx context.Context,
	target resolvedTarget,
	sourcePath string,
	isGzip bool,
	filterOpts FilterOptions,
	hkOpts backup.HostKeyOptions,
	emit func(stage string, processed, total int64, bps float64, msg string),
) (int64, error) {
	info, err := os.Stat(sourcePath)
	if err != nil {
		return 0, fmt.Errorf("stat source file: %w", err)
	}

	emit("connecting", 0, info.Size(), 0, fmt.Sprintf("Connecting to SSH server %s:%d", target.Profile.SSHHost, target.Profile.SSHPort))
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

	var mysqlArgs []string
	trapFiles := ""
	if target.Secrets.DBPassword != "" {
		cnfPath, cnfCleanup, err := CreateRemoteDefaultsFile(ctx, conn.Client, target.Profile.SSHRemoteTmp, target.Secrets.DBPassword)
		if err != nil {
			return 0, err
		}
		defer cnfCleanup()
		mysqlArgs = append(mysqlArgs, "--defaults-extra-file="+cnfPath)
		trapFiles = backup.ShellQuote(cnfPath)
	}
	mysqlArgs = append(mysqlArgs, buildMySQLClientArgs(target.Profile, target.Profile.DBName)...)
	mysqlCmd := quoteCmdArgs(caps.CLIBin, mysqlArgs)
	cmd := buildPOSIXRestorePipeline(caps.GunzipCmd, mysqlCmd, trapFiles)

	srcFile, err := os.Open(sourcePath)
	if err != nil {
		return 0, fmt.Errorf("open source file: %w", err)
	}
	defer srcFile.Close()

	session, err := conn.Client.NewSession()
	if err != nil {
		return 0, fmt.Errorf("SSH new session: %w", err)
	}
	defer session.Close()

	stdinPipe, err := session.StdinPipe()
	if err != nil {
		return 0, fmt.Errorf("SSH stdin pipe: %w", err)
	}
	errBuf := &boundedBuffer{max: maxStderrBytes}
	session.Stderr = errBuf

	emit("restoring", 0, info.Size(), 0, fmt.Sprintf("Streaming restore into %s via SSH (%s)", target.Profile.DBName, caps.CLIBin))
	if err := session.Start(cmd); err != nil {
		return 0, fmt.Errorf("SSH start restore command: %w", err)
	}

	// Abort remote session promptly on context cancellation.
	done := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			_ = session.Signal(ssh.SIGKILL)
			_ = session.Close()
		case <-done:
		}
	}()

	pr := newProgressReader(&ctxReader{ctx: ctx, r: srcFile}, "restoring", info.Size(), emit)

	var streamErr error
	if isGzip && !filterOpts.anyEnabled() {
		_, streamErr = io.Copy(stdinPipe, pr)
	} else {
		var sqlStream io.Reader = pr
		var gzIn *gzip.Reader
		if isGzip {
			gzIn, err = gzip.NewReader(pr)
			if err != nil {
				close(done)
				_ = stdinPipe.Close()
				_ = session.Close()
				return pr.Total(), fmt.Errorf("open gzip stream: %w", err)
			}
			sqlStream = gzIn
		}
		sqlStream = NewFilterReader(sqlStream, filterOpts)
		gzOut, gErr := gzip.NewWriterLevel(stdinPipe, gzip.BestSpeed)
		if gErr != nil {
			if gzIn != nil {
				_ = gzIn.Close()
			}
			close(done)
			_ = stdinPipe.Close()
			_ = session.Close()
			return pr.Total(), fmt.Errorf("create gzip stream writer: %w", gErr)
		}
		_, copyErr := io.Copy(gzOut, sqlStream)
		gzOutErr := gzOut.Close()
		var gzInErr error
		if gzIn != nil {
			gzInErr = gzIn.Close()
		}
		switch {
		case copyErr != nil:
			streamErr = copyErr
		case gzInErr != nil:
			streamErr = gzInErr
		case gzOutErr != nil:
			streamErr = gzOutErr
		}
	}

	stdinCloseErr := stdinPipe.Close()
	waitErr := session.Wait()
	close(done)

	if ctx.Err() != nil {
		return pr.Total(), ctx.Err()
	}
	if waitErr != nil {
		msg := strings.TrimSpace(errBuf.String())
		if msg != "" {
			return pr.Total(), fmt.Errorf("remote mysql restore failed: %w (%s)", waitErr, msg)
		}
		return pr.Total(), fmt.Errorf("remote mysql restore failed: %w", waitErr)
	}
	if streamErr != nil {
		return pr.Total(), fmt.Errorf("stream backup over SSH failed: %w", streamErr)
	}
	if stdinCloseErr != nil {
		return pr.Total(), fmt.Errorf("close SSH stdin failed: %w", stdinCloseErr)
	}
	pr.Flush()
	return pr.Total(), nil
}
