package restore

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/klauspost/compress/gzip"
)

func writeGzipTestFile(t *testing.T, dir, name, content string) string {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	if _, err := gz.Write([]byte(content)); err != nil {
		t.Fatalf("gz.Write: %v", err)
	}
	if err := gz.Close(); err != nil {
		t.Fatalf("gz.Close: %v", err)
	}
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, buf.Bytes(), 0o600); err != nil {
		t.Fatalf("os.WriteFile: %v", err)
	}
	return p
}

const sampleFullDump = `/*!999999\- enable the sandbox mode */
-- MariaDB dump 10.19  Distrib 10.11.6-MariaDB, for debian-linux-gnu (x86_64)
--
-- Host: localhost    Database: wp_prod
-- Server version	10.11.6-MariaDB
SET @@GLOBAL.GTID_PURGED=/*!80000 '+'*/ '12345:1-9';
SET @@SESSION.SQL_LOG_BIN= 0;

CREATE TABLE ` + "`wp_posts`" + ` (
  ` + "`id`" + ` bigint NOT NULL AUTO_INCREMENT,
  ` + "`title`" + ` text NOT NULL,
  PRIMARY KEY (` + "`id`" + `)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS ` + "`wp_options`" + ` (
  ` + "`option_id`" + ` bigint NOT NULL PRIMARY KEY
);

INSERT INTO ` + "`wp_posts`" + ` VALUES (1,'zażółć gęślą jaźń 🚀');
INSERT INTO ` + "`wp_options`" + ` VALUES (1);

/*!50001 CREATE TABLE ` + "`v_posts`" + ` (
  ` + "`id`" + ` tinyint NOT NULL
) ENGINE=MyISAM */;

/*!50001 CREATE ALGORITHM=UNDEFINED */
/*!50013 DEFINER=` + "`wp_user`" + `@` + "`%`" + ` SQL SECURITY DEFINER */
/*!50001 VIEW ` + "`v_posts`" + ` AS select ` + "`wp_posts`" + `.` + "`id`" + ` AS ` + "`id`" + ` from ` + "`wp_posts`" + ` */;

/*!50003 CREATE*/ /*!50017 DEFINER=` + "`wp_user`" + `@` + "`localhost`" + `*/ /*!50003 TRIGGER ` + "`trg_posts`" + ` AFTER INSERT ON ` + "`wp_posts`" + ` FOR EACH ROW BEGIN END */;;

CREATE DEFINER=` + "`wp_user`" + `@` + "`%`" + ` PROCEDURE ` + "`sp_cleanup`" + `() BEGIN SELECT 1; END;

-- Dump completed on 2026-12-29 10:00:00
`

func TestInspectFileValidGzipAndSQL(t *testing.T) {
	dir := t.TempDir()
	gzPath := writeGzipTestFile(t, dir, "dump.sql.gz", sampleFullDump)
	sqlPath := filepath.Join(dir, "dump.sql")
	if err := os.WriteFile(sqlPath, []byte(sampleFullDump), 0o600); err != nil {
		t.Fatalf("write plain sql: %v", err)
	}

	for _, tc := range []struct {
		name   string
		path   string
		isGzip bool
	}{
		{"gzip", gzPath, true},
		{"plain_sql", sqlPath, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res, err := InspectFile(tc.path)
			if err != nil {
				t.Fatalf("InspectFile: %v", err)
			}
			if !res.Valid {
				t.Fatalf("expected Valid=true, got err=%q warnings=%v", res.Error, res.Warnings)
			}
			if res.IsGzip != tc.isGzip {
				t.Fatalf("IsGzip=%v, want %v", res.IsGzip, tc.isGzip)
			}
			if !res.TrailerFound {
				t.Fatal("expected TrailerFound=true")
			}
			if res.SourceDBName != "wp_prod" {
				t.Fatalf("SourceDBName=%q, want wp_prod", res.SourceDBName)
			}
			if !strings.Contains(res.SourceHeader, "MariaDB dump") {
				t.Fatalf("unexpected SourceHeader: %q", res.SourceHeader)
			}
			if res.TableCount != 2 {
				t.Fatalf("TableCount=%d (tables=%v), want 2", res.TableCount, res.Tables)
			}
			if res.InsertCount != 2 {
				t.Fatalf("InsertCount=%d, want 2", res.InsertCount)
			}
			if res.ViewCount != 1 {
				t.Fatalf("ViewCount=%d, want 1", res.ViewCount)
			}
			if res.TriggerCount != 1 {
				t.Fatalf("TriggerCount=%d, want 1", res.TriggerCount)
			}
			if res.RoutineCount != 1 {
				t.Fatalf("RoutineCount=%d, want 1", res.RoutineCount)
			}
			if !res.HasDefiner || !res.HasMariaDBSandbox || !res.HasGTIDPurged {
				t.Fatalf("expected all 3 compatibility flags true, got definer=%v sandbox=%v gtid=%v",
					res.HasDefiner, res.HasMariaDBSandbox, res.HasGTIDPurged)
			}
			if len(res.Warnings) < 3 {
				t.Fatalf("expected >= 3 warnings, got %v", res.Warnings)
			}
		})
	}
}

func TestInspectFileInvalidCases(t *testing.T) {
	dir := t.TempDir()

	// 1. Missing trailer
	noTrailer := writeGzipTestFile(t, dir, "no_trailer.sql.gz", "CREATE TABLE t (id INT);\nINSERT INTO t VALUES (1);\n")
	res, err := InspectFile(noTrailer)
	if err != nil {
		t.Fatalf("InspectFile noTrailer returned error: %v", err)
	}
	if res.Valid || res.TrailerFound {
		t.Fatalf("expected invalid without trailer, got %+v", res)
	}

	// 2. Truncated gzip
	full := writeGzipTestFile(t, dir, "full.sql.gz", sampleFullDump)
	raw, _ := os.ReadFile(full)
	truncPath := filepath.Join(dir, "trunc.sql.gz")
	if err := os.WriteFile(truncPath, raw[:len(raw)/2], 0o600); err != nil {
		t.Fatalf("write trunc: %v", err)
	}
	resTrunc, err := InspectFile(truncPath)
	if err != nil {
		t.Fatalf("InspectFile trunc returned error: %v", err)
	}
	if resTrunc.Valid || resTrunc.Error == "" {
		t.Fatalf("expected invalid truncated gzip, got %+v", resTrunc)
	}

	// 3. Corrupted CRC32 trailer
	badCRC := append([]byte(nil), raw...)
	badCRC[len(badCRC)-5] ^= 0xff
	badCRCPath := filepath.Join(dir, "badcrc.sql.gz")
	if err := os.WriteFile(badCRCPath, badCRC, 0o600); err != nil {
		t.Fatalf("write badcrc: %v", err)
	}
	resCRC, err := InspectFile(badCRCPath)
	if err != nil {
		t.Fatalf("InspectFile badCRC returned error: %v", err)
	}
	if resCRC.Valid || !strings.Contains(strings.ToLower(resCRC.Error), "crc") && !strings.Contains(strings.ToLower(resCRC.Error), "checksum") && !strings.Contains(strings.ToLower(resCRC.Error), "integrity") {
		t.Fatalf("expected CRC/integrity error, got %+v", resCRC)
	}

	// 4. Fake .gz without magic bytes
	fakeGz := filepath.Join(dir, "fake.sql.gz")
	if err := os.WriteFile(fakeGz, []byte("SELECT 1;\n"), 0o600); err != nil {
		t.Fatalf("write fakeGz: %v", err)
	}
	resFake, err := InspectFile(fakeGz)
	if err != nil {
		t.Fatalf("InspectFile fakeGz returned error: %v", err)
	}
	if resFake.Valid || !strings.Contains(resFake.Error, "magic") {
		t.Fatalf("expected gzip magic error, got %+v", resFake)
	}

	// 5. Empty file
	emptyPath := filepath.Join(dir, "empty.sql.gz")
	if err := os.WriteFile(emptyPath, nil, 0o600); err != nil {
		t.Fatalf("write empty: %v", err)
	}
	if _, err := InspectFile(emptyPath); err == nil {
		t.Fatal("expected error for empty file")
	}
}
