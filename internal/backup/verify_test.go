package backup

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/klauspost/compress/gzip"
)

func writeGzipFile(t *testing.T, path string, payload []byte) {
	t.Helper()
	var buf bytes.Buffer
	gw := gzip.NewWriter(&buf)
	if _, err := gw.Write(payload); err != nil {
		t.Fatalf("gzip write: %v", err)
	}
	if err := gw.Close(); err != nil {
		t.Fatalf("gzip close: %v", err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
}

func TestVerifyGzipSQLFile(t *testing.T) {
	dir := t.TempDir()

	// Valid small dump.
	smallPath := filepath.Join(dir, "small.sql.gz")
	smallSQL := "-- MySQL dump\nINSERT INTO wp_posts VALUES (1,'zażółć gęślą jaźń 🚀');\n-- Dump completed on 2026-12-28 21:00:00\n"
	writeGzipFile(t, smallPath, []byte(smallSQL))
	res, err := VerifyGzipSQLFile(smallPath)
	if err != nil {
		t.Fatalf("expected valid small dump, got err: %v", err)
	}
	if !res.TrailerFound || res.UncompressedBytes != int64(len(smallSQL)) {
		t.Fatalf("unexpected verify result: %+v", res)
	}

	// Valid large dump (>128 KB) ensuring rolling tail buffer keeps trailer.
	largePath := filepath.Join(dir, "large.sql.gz")
	largeSQL := strings.Repeat("INSERT INTO t VALUES ('abcdef0123456789');\n", 4000) + "-- Dump completed on 2026-12-28 21:00:00\n"
	writeGzipFile(t, largePath, []byte(largeSQL))
	res, err = VerifyGzipSQLFile(largePath)
	if err != nil {
		t.Fatalf("expected valid large dump, got err: %v", err)
	}
	if res.UncompressedBytes != int64(len(largeSQL)) {
		t.Fatalf("large size mismatch: got %d, want %d", res.UncompressedBytes, len(largeSQL))
	}

	// Empty file.
	emptyPath := filepath.Join(dir, "empty.sql.gz")
	if err := os.WriteFile(emptyPath, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := VerifyGzipSQLFile(emptyPath); err == nil {
		t.Fatal("expected error for empty file")
	}

	// Non-gzip file.
	plainPath := filepath.Join(dir, "plain.sql.gz")
	if err := os.WriteFile(plainPath, []byte("not gzip data -- Dump completed on 2026"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := VerifyGzipSQLFile(plainPath); err == nil {
		t.Fatal("expected error for non-gzip file")
	}

	// Valid gzip with empty payload.
	emptyGzPath := filepath.Join(dir, "empty_gz.sql.gz")
	writeGzipFile(t, emptyGzPath, nil)
	if _, err := VerifyGzipSQLFile(emptyGzPath); err == nil {
		t.Fatal("expected error for empty decompressed payload")
	}

	// Valid gzip missing MySQL completion trailer.
	noTrailerPath := filepath.Join(dir, "no_trailer.sql.gz")
	writeGzipFile(t, noTrailerPath, []byte("-- MySQL dump\nCREATE TABLE a (id int);\n"))
	if _, err := VerifyGzipSQLFile(noTrailerPath); err == nil {
		t.Fatal("expected error for missing Dump completed trailer")
	}

	// Truncated gzip file.
	raw, _ := os.ReadFile(largePath)
	truncPath := filepath.Join(dir, "trunc.sql.gz")
	if err := os.WriteFile(truncPath, raw[:len(raw)-5], 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := VerifyGzipSQLFile(truncPath); err == nil {
		t.Fatal("expected error for truncated gzip")
	}

	// Single-bit flip in compressed payload.
	bitFlipPayload := append([]byte(nil), raw...)
	bitFlipPayload[len(bitFlipPayload)/2] ^= 0x01
	flipPayloadPath := filepath.Join(dir, "flip_payload.sql.gz")
	if err := os.WriteFile(flipPayloadPath, bitFlipPayload, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := VerifyGzipSQLFile(flipPayloadPath); err == nil {
		t.Fatal("expected error for payload bit flip")
	}

	// Single-bit flip in CRC32 trailer (last 8 bytes are CRC32 + ISIZE).
	bitFlipCRC := append([]byte(nil), raw...)
	bitFlipCRC[len(bitFlipCRC)-6] ^= 0x01
	flipCRCPath := filepath.Join(dir, "flip_crc.sql.gz")
	if err := os.WriteFile(flipCRCPath, bitFlipCRC, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := VerifyGzipSQLFile(flipCRCPath); err == nil {
		t.Fatal("expected error for CRC32 trailer bit flip")
	}
}
