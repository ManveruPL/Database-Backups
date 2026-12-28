package backup

import (
	"strings"
	"testing"

	"github.com/ManveruPL/Database-Backups/internal/models"
)

func TestShellQuote(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"simple", "'simple'"},
		{"with spaces", "'with spaces'"},
		{"it's", `'it'\''s'`},
		{`a"b$c` + "`id`" + `;rm -rf / &| \`, `'a"b$c` + "`id`" + `;rm -rf / &| \'`},
		{"line1\nline2", "'line1\nline2'"},
		{"", "''"},
	}
	for _, tc := range cases {
		got := ShellQuote(tc.in)
		if got != tc.want {
			t.Errorf("ShellQuote(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestSanitizeFilename(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"My WordPress Site", "My WordPress Site"},
		{`site/a:b*c?d"e<f>g|h\i`, "site_a_b_c_d_e_f_g_h_i"},
		{"../../etc/passwd", "____etc_passwd"},
		{"  ..  ", "_"},
		{"   ", "backup"},
		{"bad\x00name", "bad_name"},
	}
	for _, tc := range cases {
		got := SanitizeFilename(tc.in)
		if got != tc.want {
			t.Errorf("SanitizeFilename(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestParseDumpVersion(t *testing.T) {
	tests := []struct {
		name      string
		bin       string
		out       string
		mariaDB   bool
		colStats  bool
		gtidPurge bool
	}{
		{"MySQL 8.0", "mysqldump", "mysqldump  Ver 8.0.36 for Linux on x86_64 (MySQL Community Server - GPL)", false, true, true},
		{"MySQL 8.4", "mysqldump", "mysqldump  Ver 8.4.0 for Win64 on x86_64", false, true, true},
		{"MySQL 5.7", "mysqldump", "mysqldump  Ver 10.13  Distrib 5.7.44, for Linux (x86_64)", false, false, true},
		{"MariaDB 10.6", "mysqldump", "mysqldump  Ver 10.19 Distrib 10.6.16-MariaDB, for debian-linux-gnu", true, false, false},
		{"MariaDB 11.4", "mariadb-dump", "mariadb-dump from 11.4.2-MariaDB, client 10.19", true, false, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := ParseDumpVersion(tc.bin, tc.out)
			if got.IsMariaDB != tc.mariaDB || got.SupportsColumnStatistics != tc.colStats || got.SupportsSetGTIDPurged != tc.gtidPurge {
				t.Fatalf("unexpected caps: %+v", got)
			}
		})
	}
}

func TestBuildDumpArgsAndNoPasswordLeak(t *testing.T) {
	p := models.NewDefaultProfile()
	p.DBHost = "db.internal"
	p.DBPort = 3307
	p.DBUser = "wp_user"
	p.DBName = "wp_prod"
	p.DumpRoutines = true
	p.DumpTriggers = false
	p.DumpEvents = true

	caps := ParseDumpVersion("mysqldump", "mysqldump Ver 8.0.36")
	args, err := BuildDumpArgs(p, caps)
	if err != nil {
		t.Fatalf("BuildDumpArgs: %v", err)
	}
	joined := strings.Join(args, " ")
	for _, required := range []string{
		"--default-character-set=utf8mb4",
		"--single-transaction",
		"--quick",
		"--lock-tables=false",
		"--no-tablespaces",
		"--hex-blob",
		"--column-statistics=0",
		"--set-gtid-purged=OFF",
		"--routines",
		"--skip-triggers",
		"--events",
		"-h db.internal",
		"-P 3307",
		"-u wp_user",
		"wp_prod",
	} {
		if !strings.Contains(joined, required) {
			t.Errorf("missing %q in args: %s", required, joined)
		}
	}

	// Flag injection in db_name must be rejected.
	bad := p
	bad.DBName = "--all-databases"
	if _, err := BuildDumpArgs(bad, caps); err == nil {
		t.Fatal("expected error for db_name starting with '-'")
	}

	// Password must NEVER appear in generated SSH commands.
	secret := "ultra-secret-'$password"
	streamCmd, err := BuildSSHStreamCommand(p, caps, true)
	if err != nil {
		t.Fatalf("BuildSSHStreamCommand: %v", err)
	}
	if strings.Contains(streamCmd, secret) {
		t.Fatal("stream command leaked password")
	}
	if !strings.Contains(streamCmd, "IFS= read -r MYSQL_PWD") || !strings.Contains(streamCmd, "d_rc") {
		t.Fatalf("unexpected stream command: %s", streamCmd)
	}

	sftpCmd, err := BuildSSHSFTPDumpCommand(p, caps, "/tmp/a 'b.sql.gz", true)
	if err != nil {
		t.Fatalf("BuildSSHSFTPDumpCommand: %v", err)
	}
	if strings.Contains(sftpCmd, secret) || !strings.Contains(sftpCmd, `'/tmp/a '\''b.sql.gz'`) {
		t.Fatalf("unexpected sftp command: %s", sftpCmd)
	}

	testCmd, err := BuildMySQLTestCommand(p, true)
	if err != nil {
		t.Fatalf("BuildMySQLTestCommand: %v", err)
	}
	if strings.Contains(testCmd, secret) || !strings.Contains(testCmd, "SELECT 1;") {
		t.Fatalf("unexpected mysql test command: %s", testCmd)
	}
}
