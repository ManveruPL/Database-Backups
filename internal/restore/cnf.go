package restore

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path"
	"strings"
	"time"

	"github.com/ManveruPL/Database-Backups/internal/backup"
	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

// FormatMySQLDefaultsFile formats a minimal MySQL client option file containing only the
// escaped password. Rejects NUL, CR, and LF control characters to prevent option injection.
func FormatMySQLDefaultsFile(password string) (string, error) {
	if strings.ContainsAny(password, "\x00\r\n") {
		return "", errors.New("database password contains unsupported control character (NUL, CR, or LF)")
	}
	escaped := strings.ReplaceAll(password, `\`, `\\`)
	escaped = strings.ReplaceAll(escaped, `"`, `\"`)
	return fmt.Sprintf("[client]\npassword=\"%s\"\n", escaped), nil
}

// CreateRemoteDefaultsFile creates a 0600 temporary MySQL defaults-extra-file on the remote
// SSH host and returns its remote path along with a best-effort cleanup callback.
// It prefers SFTP (O_CREATE|O_WRONLY|O_EXCL + chmod 0600) and falls back to a dedicated
// SSH session using `umask 077` + `mktemp` when SFTP is unavailable.
func CreateRemoteDefaultsFile(
	ctx context.Context,
	client *ssh.Client,
	remoteDir string,
	password string,
) (string, func(), error) {
	content, err := FormatMySQLDefaultsFile(password)
	if err != nil {
		return "", func() {}, err
	}

	var rnd [8]byte
	if _, err := rand.Read(rnd[:]); err != nil {
		return "", func() {}, fmt.Errorf("generate temp defaults filename: %w", err)
	}
	baseName := fmt.Sprintf(".netivo_cnf_%s.cnf", hex.EncodeToString(rnd[:]))

	if sftpClient, sftpErr := sftp.NewClient(client); sftpErr == nil {
		defer sftpClient.Close()
		targetDir := strings.TrimSpace(remoteDir)
		if targetDir == "" {
			if cwd, wErr := sftpClient.Getwd(); wErr == nil && cwd != "" {
				targetDir = cwd
			} else {
				targetDir = "/tmp"
			}
		}
		remotePath := path.Join(targetDir, baseName)
		f, oErr := sftpClient.OpenFile(remotePath, os.O_CREATE|os.O_WRONLY|os.O_EXCL)
		if oErr == nil {
			_ = f.Chmod(0o600)
			_, wErr := f.Write([]byte(content))
			cErr := f.Close()
			if wErr != nil || cErr != nil {
				_ = sftpClient.Remove(remotePath)
				if wErr != nil {
					return "", func() {}, fmt.Errorf("write remote defaults file: %w", wErr)
				}
				return "", func() {}, fmt.Errorf("close remote defaults file: %w", cErr)
			}
			return remotePath, makeRemoteCleanup(client, remotePath), nil
		}
	}

	// Fallback: create 0600 temp file over a dedicated SSH session (never puts password in argv).
	dirExpr := `d="/tmp"`
	if strings.TrimSpace(remoteDir) != "" {
		if err := backup.ValidateSafeString("remote_dir", remoteDir); err != nil {
			return "", func() {}, err
		}
		dirExpr = fmt.Sprintf(`d=%s; mkdir -p "$d"`, backup.ShellQuote(strings.TrimSpace(remoteDir)))
	}
	setupCmd := fmt.Sprintf(
		`umask 077; %s; f=$(mktemp "$d/.netivo_cnf_XXXXXX" 2>/dev/null || printf '%%s/%s' "$d"); cat > "$f" && chmod 600 "$f" && printf '%%s' "$f"`,
		dirExpr, baseName,
	)

	session, err := client.NewSession()
	if err != nil {
		return "", func() {}, fmt.Errorf("SSH session for defaults file: %w", err)
	}
	defer session.Close()

	var stdout, stderr strings.Builder
	session.Stdout = &stdout
	session.Stderr = &stderr
	stdinPipe, err := session.StdinPipe()
	if err != nil {
		return "", func() {}, fmt.Errorf("SSH stdin for defaults file: %w", err)
	}
	if err := session.Start(setupCmd); err != nil {
		return "", func() {}, fmt.Errorf("SSH start defaults file setup: %w", err)
	}
	_, wErr := stdinPipe.Write([]byte(content))
	cErr := stdinPipe.Close()
	if wErr != nil || cErr != nil {
		_ = session.Close()
		if wErr != nil {
			return "", func() {}, fmt.Errorf("send defaults file content: %w", wErr)
		}
		return "", func() {}, fmt.Errorf("close defaults file stdin: %w", cErr)
	}

	done := make(chan error, 1)
	go func() { done <- session.Wait() }()
	select {
	case <-ctx.Done():
		_ = session.Signal(ssh.SIGKILL)
		_ = session.Close()
		<-done
		return "", func() {}, ctx.Err()
	case err = <-done:
		if err != nil {
			return "", func() {}, fmt.Errorf("create remote defaults file: %w (%s)", err, strings.TrimSpace(stderr.String()))
		}
	}

	remotePath := strings.TrimSpace(stdout.String())
	if remotePath == "" {
		return "", func() {}, errors.New("remote defaults file setup returned an empty path")
	}
	return remotePath, makeRemoteCleanup(client, remotePath), nil
}

func makeRemoteCleanup(client *ssh.Client, remotePath string) func() {
	return func() {
		cleanCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_, _, _ = backup.RunSSHCommand(cleanCtx, client, "rm -f "+backup.ShellQuote(remotePath), "")
	}
}
