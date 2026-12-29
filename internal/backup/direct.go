package backup

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/klauspost/compress/gzip"
	"github.com/ManveruPL/Database-Backups/internal/models"
)

// FindLocalDumpBinary resolves mysqldump / mariadb-dump using configuredPath or system PATH.
func FindLocalDumpBinary(configuredPath string) (string, error) {
	if strings.TrimSpace(configuredPath) != "" {
		info, err := os.Stat(configuredPath)
		if err != nil {
			return "", fmt.Errorf("configured mysqldump path %q not accessible: %w", configuredPath, err)
		}
		if info.IsDir() {
			return "", fmt.Errorf("configured mysqldump path %q is a directory", configuredPath)
		}
		return configuredPath, nil
	}
	for _, candidate := range []string{"mysqldump", "mariadb-dump"} {
		if path, err := exec.LookPath(candidate); err == nil {
			return path, nil
		}
	}
	return "", errors.New("neither mysqldump nor mariadb-dump found in PATH (configure path in Settings)")
}

// FindLocalMySQLBinary resolves the local mysql or mariadb CLI client.
func FindLocalMySQLBinary() (string, error) {
	for _, candidate := range []string{"mysql", "mariadb"} {
		if path, err := exec.LookPath(candidate); err == nil {
			return path, nil
		}
	}
	return "", errors.New("neither mysql nor mariadb client found in PATH")
}

func probeLocalDumpBinary(ctx context.Context, binPath string) DumpCapabilities {
	probeCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(probeCtx, binPath, "--version").CombinedOutput()
	if err != nil {
		return ParseDumpVersion(binPath, "")
	}
	return ParseDumpVersion(binPath, string(out))
}

// EnvWithMySQLPassword returns os.Environ() with any existing MYSQL_PWD removed
// and the supplied password set when non-empty.
func EnvWithMySQLPassword(pw string) []string {
	base := os.Environ()
	out := make([]string, 0, len(base)+1)
	for _, kv := range base {
		if strings.HasPrefix(strings.ToUpper(kv), "MYSQL_PWD=") {
			continue
		}
		out = append(out, kv)
	}
	if pw != "" {
		out = append(out, "MYSQL_PWD="+pw)
	}
	return out
}

func runDirect(
	ctx context.Context,
	p models.Profile,
	secrets models.ProfileSecrets,
	settings models.AppSettings,
	partPath string,
	emit func(stage string, bytesWritten, totalBytes int64, bps float64, msg string),
) (int64, error) {
	binPath, err := FindLocalDumpBinary(settings.MysqldumpPath)
	if err != nil {
		return 0, err
	}
	caps := probeLocalDumpBinary(ctx, binPath)
	args, err := BuildDumpArgs(p, caps)
	if err != nil {
		return 0, err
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

	pw := newProgressWriter(partFile, "dumping", 0, emit)
	gzLevel := p.GzipLevel
	if gzLevel < 1 || gzLevel > 9 {
		gzLevel = 3
	}
	gzWriter, err := gzip.NewWriterLevel(pw, gzLevel)
	if err != nil {
		return 0, fmt.Errorf("create gzip writer: %w", err)
	}

	cmd := exec.CommandContext(ctx, binPath, args...)
	cmd.Env = EnvWithMySQLPassword(secrets.DBPassword)
	errBuf := &boundedBuffer{max: maxStderrBytes}
	cmd.Stderr = errBuf
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return 0, fmt.Errorf("create stdout pipe: %w", err)
	}

	emit("dumping", 0, 0, 0, fmt.Sprintf("Running local dump for %s (gzip -%d)", p.DBName, gzLevel))
	if err := cmd.Start(); err != nil {
		return 0, fmt.Errorf("start %s: %w", binPath, err)
	}

	_, copyErr := io.Copy(gzWriter, stdout)
	waitErr := cmd.Wait()
	gzCloseErr := gzWriter.Close()
	fileCloseErr := closeFile()

	if ctx.Err() != nil {
		return pw.Total(), ctx.Err()
	}
	if waitErr != nil {
		msg := strings.TrimSpace(errBuf.String())
		if msg != "" {
			return pw.Total(), fmt.Errorf("local dump failed: %w (%s)", waitErr, msg)
		}
		return pw.Total(), fmt.Errorf("local dump failed: %w", waitErr)
	}
	if copyErr != nil {
		return pw.Total(), fmt.Errorf("compress dump stream: %w", copyErr)
	}
	if gzCloseErr != nil {
		return pw.Total(), fmt.Errorf("finalize gzip stream: %w", gzCloseErr)
	}
	if fileCloseErr != nil {
		return pw.Total(), fmt.Errorf("close partial backup file: %w", fileCloseErr)
	}
	pw.Flush()
	return pw.Total(), nil
}
