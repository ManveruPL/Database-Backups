package restore

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/ManveruPL/Database-Backups/internal/backup"
	"github.com/ManveruPL/Database-Backups/internal/models"
	"github.com/ManveruPL/Database-Backups/internal/storage"
)

const (
	progressEmitInterval = 250 * time.Millisecond
	maxStderrBytes       = 64 * 1024
)

type boundedBuffer struct {
	buf bytes.Buffer
	max int
}

func (b *boundedBuffer) Write(p []byte) (int, error) {
	rem := b.max - b.buf.Len()
	if rem > 0 {
		if len(p) > rem {
			b.buf.Write(p[:rem])
		} else {
			b.buf.Write(p)
		}
	}
	return len(p), nil
}

func (b *boundedBuffer) String() string {
	return b.buf.String()
}

type progressReader struct {
	r       io.Reader
	stage   string
	total   int64
	emit    func(stage string, processed, total int64, bps float64, msg string)
	readSum int64
	start   time.Time
	last    time.Time
}

func newProgressReader(r io.Reader, stage string, total int64, emit func(string, int64, int64, float64, string)) *progressReader {
	now := time.Now()
	return &progressReader{
		r:     r,
		stage: stage,
		total: total,
		emit:  emit,
		start: now,
		last:  now,
	}
}

func (pr *progressReader) Read(p []byte) (int, error) {
	n, err := pr.r.Read(p)
	if n > 0 {
		pr.readSum += int64(n)
		if pr.emit != nil && time.Since(pr.last) >= progressEmitInterval {
			pr.last = time.Now()
			pr.emit(pr.stage, pr.readSum, pr.total, pr.bps(), "")
		}
	}
	return n, err
}

func (pr *progressReader) Total() int64 {
	return pr.readSum
}

func (pr *progressReader) Flush() {
	if pr.emit != nil {
		pr.emit(pr.stage, pr.readSum, pr.total, pr.bps(), "")
	}
}

func (pr *progressReader) bps() float64 {
	elapsed := time.Since(pr.start).Seconds()
	if elapsed <= 0 {
		return 0
	}
	return float64(pr.readSum) / elapsed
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

type resolvedSource struct {
	RunID     string
	ProfileID string
	FilePath  string
}

type resolvedTarget struct {
	Mode      string
	ProfileID string // non-empty ONLY when targeting a saved profile
	Profile   models.Profile
	Secrets   models.ProfileSecrets
	Label     string
}

type remoteRestoreCaps struct {
	CLIBin    string
	CLIVer    string
	GunzipCmd string // "gunzip -c" or "gzip -dc"
}

func resolveSource(ctx context.Context, store *storage.Store, runID, filePath string) (resolvedSource, error) {
	runID = strings.TrimSpace(runID)
	filePath = strings.TrimSpace(filePath)
	if runID != "" {
		run, err := store.GetRun(ctx, runID)
		if err != nil {
			return resolvedSource{}, fmt.Errorf("source backup run %q: %w", runID, err)
		}
		if filePath == "" {
			filePath = run.FilePath
		}
		if filePath == "" {
			return resolvedSource{}, fmt.Errorf("source backup run %q has no file path", runID)
		}
		return resolvedSource{
			RunID:     run.ID,
			ProfileID: run.ProfileID,
			FilePath:  filePath,
		}, nil
	}
	if filePath == "" {
		return resolvedSource{}, errors.New("either source run ID or source file path is required")
	}
	return resolvedSource{FilePath: filePath}, nil
}

func resolveTarget(
	ctx context.Context,
	store *storage.Store,
	src resolvedSource,
	target models.RestoreTarget,
	secrets models.RestoreTargetSecrets,
	opts models.RestoreOptions,
) (resolvedTarget, error) {
	mode := strings.TrimSpace(target.Mode)
	if mode == "" {
		if target.ProfileID != "" {
			mode = models.RestoreTargetProfile
		} else if src.ProfileID != "" {
			mode = models.RestoreTargetOriginal
		} else {
			mode = models.RestoreTargetCustom
		}
	}

	switch mode {
	case models.RestoreTargetOriginal, models.RestoreTargetProfile:
		profileID := strings.TrimSpace(target.ProfileID)
		if mode == models.RestoreTargetOriginal && profileID == "" {
			profileID = src.ProfileID
		}
		if profileID == "" {
			return resolvedTarget{}, errors.New("no target profile specified")
		}
		p, err := store.GetProfile(ctx, profileID)
		if err != nil {
			return resolvedTarget{}, fmt.Errorf("load target profile %q: %w", profileID, err)
		}
		sec, err := store.GetProfileSecrets(ctx, p.ID)
		if err != nil {
			return resolvedTarget{}, fmt.Errorf("load target profile secrets: %w", err)
		}
		if tm := strings.TrimSpace(opts.TransferMode); tm != "" {
			p.TransferMode = tm
		} else if tm := strings.TrimSpace(target.TransferMode); tm != "" {
			p.TransferMode = tm
		}
		if err := validateTargetFields(*p); err != nil {
			return resolvedTarget{}, err
		}
		return resolvedTarget{
			Mode:      mode,
			ProfileID: p.ID,
			Profile:   *p,
			Secrets:   sec,
			Label:     formatTargetLabel(*p),
		}, nil

	case models.RestoreTargetCustom:
		p := models.NewDefaultProfile()
		p.Name = "Custom Target"
		p.DBHost = strings.TrimSpace(target.DBHost)
		if p.DBHost == "" {
			p.DBHost = "127.0.0.1"
		}
		p.DBPort = target.DBPort
		if p.DBPort == 0 {
			p.DBPort = 3306
		}
		p.DBName = strings.TrimSpace(target.DBName)
		p.DBUser = strings.TrimSpace(target.DBUser)
		tm := strings.TrimSpace(opts.TransferMode)
		if tm == "" {
			tm = strings.TrimSpace(target.TransferMode)
		}
		if tm == "" {
			if strings.TrimSpace(target.SSHHost) != "" {
				tm = models.TransferModeSSHStream
			} else {
				tm = models.TransferModeDirect
			}
		}
		p.TransferMode = tm
		p.SSHHost = strings.TrimSpace(target.SSHHost)
		p.SSHPort = target.SSHPort
		if p.SSHPort == 0 {
			p.SSHPort = 22
		}
		p.SSHUser = strings.TrimSpace(target.SSHUser)
		p.SSHAuthType = strings.TrimSpace(target.SSHAuthType)
		if p.SSHAuthType == "" {
			if strings.TrimSpace(target.SSHKeyPath) != "" {
				p.SSHAuthType = models.SSHAuthKey
			} else {
				p.SSHAuthType = models.SSHAuthPassword
			}
		}
		p.SSHKeyPath = strings.TrimSpace(target.SSHKeyPath)
		p.SSHHostKeyFingerprint = strings.TrimSpace(target.SSHHostKeyFingerprint)
		p.SSHRemoteTmp = strings.TrimSpace(target.SSHRemoteTmp)
		if err := validateTargetFields(p); err != nil {
			return resolvedTarget{}, err
		}
		return resolvedTarget{
			Mode:    mode,
			Profile: p,
			Secrets: models.ProfileSecrets{
				DBPassword:       secrets.DBPassword,
				SSHPassword:      secrets.SSHPassword,
				SSHKeyPassphrase: secrets.SSHKeyPassphrase,
			},
			Label: formatTargetLabel(p),
		}, nil

	default:
		return resolvedTarget{}, fmt.Errorf("unsupported restore target mode %q", mode)
	}
}

func validateTargetFields(p models.Profile) error {
	switch p.TransferMode {
	case models.TransferModeDirect, models.TransferModeSSHStream, models.TransferModeSSHSFTP:
	default:
		return fmt.Errorf("unsupported transfer mode %q", p.TransferMode)
	}
	if err := backup.ValidateSafeString("db_host", p.DBHost); err != nil {
		return err
	}
	if err := backup.ValidateSafeString("db_user", p.DBUser); err != nil {
		return err
	}
	if err := backup.ValidateSafeString("db_name", p.DBName); err != nil {
		return err
	}
	if strings.TrimSpace(p.DBName) == "" {
		return errors.New("target database name is required")
	}
	if strings.HasPrefix(p.DBName, "-") {
		return errors.New("target database name cannot start with '-'")
	}
	if strings.TrimSpace(p.DBUser) == "" {
		return errors.New("target database user is required")
	}
	if p.TransferMode != models.TransferModeDirect {
		if strings.TrimSpace(p.SSHHost) == "" {
			return errors.New("SSH host is required for remote restore")
		}
		if strings.TrimSpace(p.SSHUser) == "" {
			return errors.New("SSH user is required for remote restore")
		}
	}
	return nil
}

func formatTargetLabel(p models.Profile) string {
	host := p.DBHost
	if host == "" {
		host = "127.0.0.1"
	}
	port := p.DBPort
	if port == 0 {
		port = 3306
	}
	return fmt.Sprintf("%s@%s:%d/%s (via %s)", p.DBUser, host, port, p.DBName, p.TransferMode)
}

func quoteSQLIdent(name string) (string, error) {
	if err := backup.ValidateSafeString("identifier", name); err != nil {
		return "", err
	}
	if strings.TrimSpace(name) == "" {
		return "", errors.New("SQL identifier cannot be empty")
	}
	return "`" + strings.ReplaceAll(name, "`", "``") + "`", nil
}

func quoteSQLString(val string) string {
	s := strings.ReplaceAll(val, `\`, `\\`)
	s = strings.ReplaceAll(s, `'`, `\'`)
	return "'" + s + "'"
}

func findLocalMySQLBinary(mysqlBinOverride, configuredDumpPath string) (string, error) {
	if strings.TrimSpace(mysqlBinOverride) != "" {
		return mysqlBinOverride, nil
	}
	if bin, err := backup.FindLocalMySQLBinary(); err == nil {
		return bin, nil
	}
	if strings.TrimSpace(configuredDumpPath) != "" {
		dir := filepath.Dir(configuredDumpPath)
		for _, name := range []string{"mysql", "mysql.exe", "mariadb", "mariadb.exe"} {
			candidate := filepath.Join(dir, name)
			if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
				return candidate, nil
			}
		}
	}
	return "", errors.New("neither mysql nor mariadb client found in PATH")
}

func buildRemoteRestoreProbeCommand() string {
	return `if command -v mysql >/dev/null 2>&1; then
  printf 'CLI_BIN=mysql\n'
  v=$(mysql --version 2>/dev/null | head -n 1)
  if [ -z "$v" ]; then v=$(mysql --version 2>&1 | head -n 1); fi
  printf 'CLI_VER=%s\n' "$v"
elif command -v mariadb >/dev/null 2>&1; then
  printf 'CLI_BIN=mariadb\n'
  v=$(mariadb --version 2>/dev/null | head -n 1)
  if [ -z "$v" ]; then v=$(mariadb --version 2>&1 | head -n 1); fi
  printf 'CLI_VER=%s\n' "$v"
else
  printf 'CLI_BIN=MISSING\n'
fi
if command -v gunzip >/dev/null 2>&1; then
  printf 'GUNZIP_CMD=gunzip -c\n'
elif command -v gzip >/dev/null 2>&1; then
  printf 'GUNZIP_CMD=gzip -dc\n'
else
  printf 'GUNZIP_CMD=MISSING\n'
fi`
}

func parseRemoteRestoreProbe(output string) (remoteRestoreCaps, error) {
	var caps remoteRestoreCaps
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "CLI_BIN="):
			caps.CLIBin = strings.TrimPrefix(line, "CLI_BIN=")
		case strings.HasPrefix(line, "CLI_VER="):
			caps.CLIVer = strings.TrimPrefix(line, "CLI_VER=")
		case strings.HasPrefix(line, "GUNZIP_CMD="):
			caps.GunzipCmd = strings.TrimPrefix(line, "GUNZIP_CMD=")
		}
	}
	if caps.CLIBin == "" || caps.CLIBin == "MISSING" {
		return remoteRestoreCaps{}, errors.New("neither mysql nor mariadb client found in remote PATH")
	}
	if caps.GunzipCmd == "" || caps.GunzipCmd == "MISSING" {
		return remoteRestoreCaps{}, errors.New("neither gunzip nor gzip found in remote PATH")
	}
	return caps, nil
}

func buildMySQLClientArgs(p models.Profile, dbName string, extraArgs ...string) []string {
	host := p.DBHost
	if host == "" {
		host = "127.0.0.1"
	}
	port := p.DBPort
	if port == 0 {
		port = 3306
	}
	args := []string{
		"--default-character-set=utf8mb4",
		"-h", host,
		"-P", strconv.Itoa(port),
		"-u", p.DBUser,
	}
	args = append(args, extraArgs...)
	if dbName != "" {
		args = append(args, dbName)
	}
	return args
}

func quoteCmdArgs(bin string, args []string) string {
	parts := make([]string, 0, len(args)+1)
	parts = append(parts, backup.ShellQuote(bin))
	for _, a := range args {
		parts = append(parts, backup.ShellQuote(a))
	}
	return strings.Join(parts, " ")
}

func execTargetSQL(
	ctx context.Context,
	target resolvedTarget,
	dbName string,
	sqlStmt string,
	mysqlBinOverride string,
	configuredDumpPath string,
	hkOpts backup.HostKeyOptions,
) (string, error) {
	if target.Profile.TransferMode == models.TransferModeDirect {
		mysqlBin, err := findLocalMySQLBinary(mysqlBinOverride, configuredDumpPath)
		if err != nil {
			return "", err
		}
		args := buildMySQLClientArgs(target.Profile, dbName, "-N", "-B")
		cmd := exec.CommandContext(ctx, mysqlBin, args...)
		cmd.Env = backup.EnvWithMySQLPassword(target.Secrets.DBPassword)
		cmd.Stdin = strings.NewReader(sqlStmt)
		var outBuf bytes.Buffer
		errBuf := &boundedBuffer{max: maxStderrBytes}
		cmd.Stdout = &outBuf
		cmd.Stderr = errBuf
		if err := cmd.Run(); err != nil {
			msg := strings.TrimSpace(errBuf.String())
			if msg != "" {
				return outBuf.String(), fmt.Errorf("%w (%s)", err, msg)
			}
			return outBuf.String(), err
		}
		return outBuf.String(), nil
	}

	conn, err := backup.DialSSH(ctx, target.Profile, target.Secrets, hkOpts)
	if err != nil {
		return "", err
	}
	defer conn.Close()

	probeOut, probeErr, err := backup.RunSSHCommand(ctx, conn.Client, buildRemoteRestoreProbeCommand(), "")
	if err != nil {
		return "", fmt.Errorf("remote tool probe failed: %w (%s)", err, strings.TrimSpace(probeErr))
	}
	caps, err := parseRemoteRestoreProbe(probeOut)
	if err != nil {
		return "", err
	}
	return execRemoteSQLWithConn(ctx, conn, caps, target.Profile, target.Secrets, dbName, sqlStmt)
}

func execRemoteSQLWithConn(
	ctx context.Context,
	conn *backup.SSHConnection,
	caps remoteRestoreCaps,
	p models.Profile,
	secrets models.ProfileSecrets,
	dbName string,
	sqlStmt string,
) (string, error) {
	var args []string
	trapPrefix := ""
	if secrets.DBPassword != "" {
		cnfPath, cnfCleanup, err := CreateRemoteDefaultsFile(ctx, conn.Client, p.SSHRemoteTmp, secrets.DBPassword)
		if err != nil {
			return "", err
		}
		defer cnfCleanup()
		args = append(args, "--defaults-extra-file="+cnfPath)
		trapPrefix = fmt.Sprintf("trap 'rm -f %s' EXIT; ", backup.ShellQuote(cnfPath))
	}
	args = append(args, buildMySQLClientArgs(p, dbName, "-N", "-B")...)
	cmd := trapPrefix + quoteCmdArgs(caps.CLIBin, args)

	session, err := conn.Client.NewSession()
	if err != nil {
		return "", fmt.Errorf("SSH new session: %w", err)
	}
	defer session.Close()

	var outBuf bytes.Buffer
	errBuf := &boundedBuffer{max: maxStderrBytes}
	session.Stdout = &outBuf
	session.Stderr = errBuf
	stdinPipe, err := session.StdinPipe()
	if err != nil {
		return "", fmt.Errorf("SSH stdin pipe: %w", err)
	}
	if err := session.Start(cmd); err != nil {
		return "", fmt.Errorf("SSH start mysql query: %w", err)
	}
	_, _ = io.WriteString(stdinPipe, sqlStmt)
	_ = stdinPipe.Close()

	done := make(chan error, 1)
	go func() { done <- session.Wait() }()
	select {
	case <-ctx.Done():
		_ = session.Close()
		<-done
		return outBuf.String(), ctx.Err()
	case err = <-done:
		if err != nil {
			msg := strings.TrimSpace(errBuf.String())
			if msg != "" {
				return outBuf.String(), fmt.Errorf("%w (%s)", err, msg)
			}
			return outBuf.String(), err
		}
		return outBuf.String(), nil
	}
}

func checkDBStatusWithSQL(runSQL func(dbName, stmt string) (string, error), targetDB string) (exists bool, tableCount int, err error) {
	qDB := quoteSQLString(targetDB)
	out, err := runSQL("", fmt.Sprintf("SELECT COUNT(*) FROM information_schema.SCHEMATA WHERE SCHEMA_NAME = %s;", qDB))
	if err != nil {
		return false, 0, err
	}
	n, _ := strconv.Atoi(strings.TrimSpace(out))
	if n == 0 {
		return false, 0, nil
	}
	tblOut, err := runSQL("", fmt.Sprintf("SELECT COUNT(*) FROM information_schema.TABLES WHERE TABLE_SCHEMA = %s AND TABLE_TYPE = 'BASE TABLE';", qDB))
	if err != nil {
		return true, 0, err
	}
	tblCount, _ := strconv.Atoi(strings.TrimSpace(tblOut))
	return true, tblCount, nil
}

func prepareTargetDatabase(
	ctx context.Context,
	target resolvedTarget,
	opts models.RestoreOptions,
	mysqlBinOverride string,
	configuredDumpPath string,
	hkOpts backup.HostKeyOptions,
) error {
	if !opts.CreateDBIfMissing && !opts.DropExistingTables {
		return nil
	}
	dbIdent, err := quoteSQLIdent(target.Profile.DBName)
	if err != nil {
		return err
	}
	runSQL := func(dbName, stmt string) (string, error) {
		return execTargetSQL(ctx, target, dbName, stmt, mysqlBinOverride, configuredDumpPath, hkOpts)
	}
	if opts.CreateDBIfMissing {
		stmt := fmt.Sprintf("CREATE DATABASE IF NOT EXISTS %s CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;\n", dbIdent)
		if _, err := runSQL("", stmt); err != nil {
			return fmt.Errorf("create target database %s: %w", target.Profile.DBName, err)
		}
	}
	if opts.DropExistingTables {
		qDB := quoteSQLString(target.Profile.DBName)
		listStmt := fmt.Sprintf("SELECT TABLE_TYPE, TABLE_NAME FROM information_schema.TABLES WHERE TABLE_SCHEMA = %s;\n", qDB)
		out, err := runSQL("", listStmt)
		if err != nil {
			return fmt.Errorf("list existing tables in %s: %w", target.Profile.DBName, err)
		}
		var drops []string
		drops = append(drops, "SET FOREIGN_KEY_CHECKS=0;")
		for _, line := range strings.Split(out, "\n") {
			line = strings.TrimSpace(line)
			if line == "" {
				continue
			}
			parts := strings.SplitN(line, "\t", 2)
			if len(parts) != 2 {
				continue
			}
			tblType, tblName := strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1])
			ident, iErr := quoteSQLIdent(tblName)
			if iErr != nil {
				continue
			}
			if strings.EqualFold(tblType, "VIEW") {
				drops = append(drops, "DROP VIEW IF EXISTS "+ident+";")
			} else {
				drops = append(drops, "DROP TABLE IF EXISTS "+ident+";")
			}
		}
		drops = append(drops, "SET FOREIGN_KEY_CHECKS=1;")
		if len(drops) > 2 {
			if _, err := runSQL(target.Profile.DBName, strings.Join(drops, "\n")+"\n"); err != nil {
				return fmt.Errorf("drop existing tables in %s: %w", target.Profile.DBName, err)
			}
		}
	}
	return nil
}

func countTargetTables(
	ctx context.Context,
	target resolvedTarget,
	mysqlBinOverride string,
	configuredDumpPath string,
	hkOpts backup.HostKeyOptions,
) (int, error) {
	qDB := quoteSQLString(target.Profile.DBName)
	stmt := fmt.Sprintf("SELECT COUNT(*) FROM information_schema.TABLES WHERE TABLE_SCHEMA = %s AND TABLE_TYPE = 'BASE TABLE';\n", qDB)
	out, err := execTargetSQL(ctx, target, "", stmt, mysqlBinOverride, configuredDumpPath, hkOpts)
	if err != nil {
		return 0, err
	}
	n, err := strconv.Atoi(strings.TrimSpace(out))
	if err != nil {
		return 0, fmt.Errorf("parse table count %q: %w", strings.TrimSpace(out), err)
	}
	return n, nil
}
