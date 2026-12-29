package restore

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"

	"github.com/ManveruPL/Database-Backups/internal/backup"
	"github.com/klauspost/compress/gzip"
)

func runDirectRestore(
	ctx context.Context,
	target resolvedTarget,
	sourcePath string,
	isGzip bool,
	filterOpts FilterOptions,
	mysqlBinOverride string,
	configuredDumpPath string,
	emit func(stage string, processed, total int64, bps float64, msg string),
) (int64, error) {
	mysqlBin, err := findLocalMySQLBinary(mysqlBinOverride, configuredDumpPath)
	if err != nil {
		return 0, err
	}
	info, err := os.Stat(sourcePath)
	if err != nil {
		return 0, fmt.Errorf("stat source file: %w", err)
	}
	f, err := os.Open(sourcePath)
	if err != nil {
		return 0, fmt.Errorf("open source file: %w", err)
	}
	defer f.Close()

	pr := newProgressReader(&ctxReader{ctx: ctx, r: f}, "restoring", info.Size(), emit)

	var sqlStream io.Reader = pr
	var gz *gzip.Reader
	if isGzip {
		gz, err = gzip.NewReader(pr)
		if err != nil {
			return 0, fmt.Errorf("open gzip stream: %w", err)
		}
		defer gz.Close()
		sqlStream = gz
	}
	sqlStream = NewFilterReader(sqlStream, filterOpts)

	args := buildMySQLClientArgs(target.Profile, target.Profile.DBName)
	cmd := exec.CommandContext(ctx, mysqlBin, args...)
	cmd.Env = backup.EnvWithMySQLPassword(target.Secrets.DBPassword)
	errBuf := &boundedBuffer{max: maxStderrBytes}
	cmd.Stderr = errBuf
	stdinPipe, err := cmd.StdinPipe()
	if err != nil {
		return 0, fmt.Errorf("create mysql stdin pipe: %w", err)
	}

	emit("restoring", 0, info.Size(), 0, fmt.Sprintf("Restoring into %s via local %s", target.Profile.DBName, mysqlBin))
	if err := cmd.Start(); err != nil {
		return 0, fmt.Errorf("start %s: %w", mysqlBin, err)
	}

	_, copyErr := io.Copy(stdinPipe, sqlStream)
	stdinCloseErr := stdinPipe.Close()
	waitErr := cmd.Wait()
	var gzCloseErr error
	if gz != nil {
		gzCloseErr = gz.Close()
	}

	if ctx.Err() != nil {
		return pr.Total(), ctx.Err()
	}
	if waitErr != nil {
		msg := strings.TrimSpace(errBuf.String())
		if msg != "" {
			return pr.Total(), fmt.Errorf("local mysql restore failed: %w (%s)", waitErr, msg)
		}
		return pr.Total(), fmt.Errorf("local mysql restore failed: %w", waitErr)
	}
	if copyErr != nil {
		return pr.Total(), fmt.Errorf("stream SQL to mysql failed: %w", copyErr)
	}
	if gzCloseErr != nil {
		return pr.Total(), fmt.Errorf("gzip verification failed during restore: %w", gzCloseErr)
	}
	if stdinCloseErr != nil {
		return pr.Total(), fmt.Errorf("close mysql stdin: %w", stdinCloseErr)
	}
	pr.Flush()
	return pr.Total(), nil
}
