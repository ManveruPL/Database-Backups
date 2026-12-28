package backup

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode"

	"github.com/ManveruPL/Database-Backups/internal/models"
)

// DumpCapabilities captures detected mysqldump/mariadb-dump client capabilities.
type DumpCapabilities struct {
	Binary                   string
	VersionRaw               string
	IsMariaDB                bool
	SupportsColumnStatistics bool
	SupportsSetGTIDPurged    bool
}

// ShellQuote escapes s for safe interpolation as a single POSIX shell word.
func ShellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// ValidateSafeString rejects NUL bytes in shell/process arguments.
func ValidateSafeString(field, s string) error {
	if strings.ContainsRune(s, 0) {
		return fmt.Errorf("%s contains a NUL byte", field)
	}
	return nil
}

// ValidatePasswordForStdin ensures a password can be transmitted safely as a single line on stdin.
func ValidatePasswordForStdin(pw string) error {
	if strings.ContainsAny(pw, "\x00\r\n") {
		return errors.New("password contains unsupported control character (NUL, CR, or LF)")
	}
	return nil
}

// SanitizeFilename produces a safe cross-platform path segment from a profile or database name.
func SanitizeFilename(s string) string {
	s = strings.TrimSpace(s)
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if unicode.IsControl(r) {
			b.WriteByte('_')
			continue
		}
		switch r {
		case '/', '\\', ':', '*', '?', '"', '<', '>', '|':
			b.WriteByte('_')
		default:
			b.WriteRune(r)
		}
	}
	out := b.String()
	for strings.Contains(out, "..") {
		out = strings.ReplaceAll(out, "..", "_")
	}
	out = strings.Trim(out, " .")
	if out == "" {
		return "backup"
	}
	return out
}

// ParseDumpVersion determines MariaDB vs MySQL 5.x vs MySQL 8+/9+ flag support from `--version` output.
func ParseDumpVersion(binary, output string) DumpCapabilities {
	raw := strings.TrimSpace(output)
	lower := strings.ToLower(raw)
	caps := DumpCapabilities{
		Binary:     binary,
		VersionRaw: raw,
	}
	if binary == "mariadb-dump" || strings.Contains(lower, "mariadb") {
		caps.IsMariaDB = true
		return caps
	}
	switch {
	case strings.Contains(lower, "distrib 8.") || strings.Contains(lower, "ver 8.") ||
		strings.Contains(lower, "distrib 9.") || strings.Contains(lower, "ver 9."):
		caps.SupportsColumnStatistics = true
		caps.SupportsSetGTIDPurged = true
	case strings.Contains(lower, "distrib 5.6.") || strings.Contains(lower, "ver 5.6.") ||
		strings.Contains(lower, "distrib 5.7.") || strings.Contains(lower, "ver 5.7."):
		caps.SupportsSetGTIDPurged = true
	}
	return caps
}

// BuildDumpArgs constructs the argument slice for mysqldump / mariadb-dump.
// Never includes the database password in argv.
func BuildDumpArgs(p models.Profile, caps DumpCapabilities) ([]string, error) {
	if err := ValidateSafeString("db_host", p.DBHost); err != nil {
		return nil, err
	}
	if err := ValidateSafeString("db_user", p.DBUser); err != nil {
		return nil, err
	}
	if err := ValidateSafeString("db_name", p.DBName); err != nil {
		return nil, err
	}
	if strings.TrimSpace(p.DBName) == "" {
		return nil, errors.New("db_name is required")
	}
	if strings.HasPrefix(p.DBName, "-") {
		return nil, errors.New("db_name cannot start with '-'")
	}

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
		"--single-transaction",
		"--quick",
		"--lock-tables=false",
		"--no-tablespaces",
		"--hex-blob",
	}
	if caps.SupportsColumnStatistics {
		args = append(args, "--column-statistics=0")
	}
	if caps.SupportsSetGTIDPurged {
		args = append(args, "--set-gtid-purged=OFF")
	}
	if p.DumpRoutines {
		args = append(args, "--routines")
	}
	if p.DumpTriggers {
		args = append(args, "--triggers")
	} else {
		args = append(args, "--skip-triggers")
	}
	if p.DumpEvents {
		args = append(args, "--events")
	}

	args = append(args,
		"-h", host,
		"-P", strconv.Itoa(port),
		"-u", p.DBUser,
		p.DBName,
	)
	return args, nil
}

// BuildRemoteProbeCommand probes remote mysqldump / mariadb-dump and gzip availability.
func BuildRemoteProbeCommand() string {
	return `if command -v mariadb-dump >/dev/null 2>&1; then
  printf 'DUMP_BIN=mariadb-dump\n'
  v=$(mariadb-dump --version 2>/dev/null | head -n 1)
  if [ -z "$v" ]; then v=$(mariadb-dump --version 2>&1 | head -n 1); fi
  printf 'DUMP_VER=%s\n' "$v"
elif command -v mysqldump >/dev/null 2>&1; then
  printf 'DUMP_BIN=mysqldump\n'
  v=$(mysqldump --version 2>/dev/null | head -n 1)
  if [ -z "$v" ]; then v=$(mysqldump --version 2>&1 | head -n 1); fi
  printf 'DUMP_VER=%s\n' "$v"
else
  printf 'DUMP_BIN=MISSING\n'
fi
if command -v gzip >/dev/null 2>&1; then
  printf 'GZIP_BIN=OK\n'
else
  printf 'GZIP_BIN=MISSING\n'
fi`
}

// ParseRemoteProbe parses output from BuildRemoteProbeCommand.
func ParseRemoteProbe(output string) (caps DumpCapabilities, hasGzip bool, err error) {
	var dumpBin, dumpVer string
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "DUMP_BIN="):
			dumpBin = strings.TrimPrefix(line, "DUMP_BIN=")
		case strings.HasPrefix(line, "DUMP_VER="):
			dumpVer = strings.TrimPrefix(line, "DUMP_VER=")
		case line == "GZIP_BIN=OK":
			hasGzip = true
		}
	}
	if dumpBin == "" || dumpBin == "MISSING" {
		return DumpCapabilities{}, hasGzip, errors.New("neither mysqldump nor mariadb-dump found in remote PATH")
	}
	return ParseDumpVersion(dumpBin, dumpVer), hasGzip, nil
}

func quoteArgs(bin string, args []string) string {
	parts := make([]string, 0, len(args)+1)
	parts = append(parts, bin)
	for _, a := range args {
		parts = append(parts, ShellQuote(a))
	}
	return strings.Join(parts, " ")
}

func buildPOSIXPipelineCommand(dumpCmd string, gzipLevel int, outputRedirect string, hasPassword bool) string {
	if gzipLevel < 1 || gzipLevel > 9 {
		gzipLevel = 3
	}
	var b strings.Builder
	if hasPassword {
		b.WriteString("IFS= read -r MYSQL_PWD || true; export MYSQL_PWD; ")
	}
	// Portable POSIX /bin/sh pipeline exit-status capture without requiring bash pipefail.
	// FD 4 preserves stdout for streaming gzip bytes; FD 3 carries per-stage exit codes.
	if outputRedirect == "" {
		b.WriteString("exec 4>&1; ")
		outputRedirect = ">&4"
	}
	fmt.Fprintf(&b,
		"st=$( ( ( %s </dev/null; printf 'd:%%s\\n' \"$?\" >&3 ) | ( gzip -%d -c %s; printf 'g:%%s\\n' \"$?\" >&3 ) ) 3>&1 ); ",
		dumpCmd, gzipLevel, outputRedirect,
	)
	b.WriteString("d_rc=1; g_rc=1; ")
	b.WriteString("for line in $st; do case \"$line\" in d:*) d_rc=\"${line#d:}\";; g:*) g_rc=\"${line#g:}\";; esac; done; ")
	b.WriteString("if [ \"$d_rc\" -ne 0 ]; then exit \"$d_rc\"; fi; ")
	b.WriteString("if [ \"$g_rc\" -ne 0 ]; then exit \"$g_rc\"; fi")
	return b.String()
}

// BuildSSHStreamCommand builds a pure POSIX /bin/sh command that streams raw gzip bytes to stdout
// while reading MYSQL_PWD from stdin (never placed in argv/cmdline) and verifying both pipeline exit codes.
func BuildSSHStreamCommand(p models.Profile, caps DumpCapabilities, hasPassword bool) (string, error) {
	bin := caps.Binary
	if bin == "" {
		bin = "mysqldump"
	}
	args, err := BuildDumpArgs(p, caps)
	if err != nil {
		return "", err
	}
	dumpCmd := quoteArgs(bin, args)
	return buildPOSIXPipelineCommand(dumpCmd, p.GzipLevel, "", hasPassword), nil
}

// BuildSSHSFTPDumpCommand builds a pure POSIX /bin/sh command that writes a compressed dump to remoteFile.
func BuildSSHSFTPDumpCommand(p models.Profile, caps DumpCapabilities, remoteFile string, hasPassword bool) (string, error) {
	if err := ValidateSafeString("remote_file", remoteFile); err != nil {
		return "", err
	}
	if strings.TrimSpace(remoteFile) == "" {
		return "", errors.New("remote_file is required")
	}
	bin := caps.Binary
	if bin == "" {
		bin = "mysqldump"
	}
	args, err := BuildDumpArgs(p, caps)
	if err != nil {
		return "", err
	}
	dumpCmd := quoteArgs(bin, args)
	return buildPOSIXPipelineCommand(dumpCmd, p.GzipLevel, "> "+ShellQuote(remoteFile), hasPassword), nil
}

// BuildMySQLTestCommand builds a POSIX /bin/sh command executing `SELECT 1;` via mysql or mariadb client.
func BuildMySQLTestCommand(p models.Profile, hasPassword bool) (string, error) {
	if err := ValidateSafeString("db_host", p.DBHost); err != nil {
		return "", err
	}
	if err := ValidateSafeString("db_user", p.DBUser); err != nil {
		return "", err
	}
	if err := ValidateSafeString("db_name", p.DBName); err != nil {
		return "", err
	}
	if strings.TrimSpace(p.DBName) == "" || strings.HasPrefix(p.DBName, "-") {
		return "", errors.New("invalid db_name")
	}
	host := p.DBHost
	if host == "" {
		host = "127.0.0.1"
	}
	port := p.DBPort
	if port == 0 {
		port = 3306
	}
	var b strings.Builder
	if hasPassword {
		b.WriteString("IFS= read -r MYSQL_PWD || true; export MYSQL_PWD; ")
	}
	b.WriteString("if command -v mysql >/dev/null 2>&1; then CLI=mysql; ")
	b.WriteString("elif command -v mariadb >/dev/null 2>&1; then CLI=mariadb; ")
	b.WriteString("else echo 'mysql/mariadb client not found' >&2; exit 127; fi; ")
	fmt.Fprintf(&b,
		"\"$CLI\" -h %s -P %d -u %s -N -B -e 'SELECT 1;' %s </dev/null",
		ShellQuote(host), port, ShellQuote(p.DBUser), ShellQuote(p.DBName),
	)
	return b.String(), nil
}
