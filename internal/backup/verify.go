package backup

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/klauspost/compress/gzip"
)

const (
	dumpTrailerMarker = "-- Dump completed on "
	verifyTailSize    = 1024
)

// VerifyResult reports details from gzip CRC32/ISIZE and SQL trailer verification.
type VerifyResult struct {
	CompressedBytes   int64
	UncompressedBytes int64
	TrailerFound      bool
}

type tailWriter struct {
	total int64
	tail  []byte
	max   int
}

func (w *tailWriter) Write(p []byte) (int, error) {
	w.total += int64(len(p))
	if len(p) >= w.max {
		w.tail = append(w.tail[:0], p[len(p)-w.max:]...)
		return len(p), nil
	}
	overflow := len(w.tail) + len(p) - w.max
	if overflow > 0 {
		w.tail = append(w.tail[:0], w.tail[overflow:]...)
	}
	w.tail = append(w.tail, p...)
	return len(p), nil
}

// VerifyGzipSQLFile validates that filePath is a complete, non-empty gzip archive
// whose CRC32/ISIZE trailers pass and whose decompressed tail contains MySQL/MariaDB's
// "-- Dump completed on " completion marker.
func VerifyGzipSQLFile(filePath string) (*VerifyResult, error) {
	info, err := os.Stat(filePath)
	if err != nil {
		return nil, fmt.Errorf("verify: stat file: %w", err)
	}
	if info.Size() == 0 {
		return nil, errors.New("verify: backup file is empty")
	}

	f, err := os.Open(filePath)
	if err != nil {
		return nil, fmt.Errorf("verify: open file: %w", err)
	}
	defer f.Close()

	gz, err := gzip.NewReader(f)
	if err != nil {
		return nil, fmt.Errorf("verify: invalid gzip header: %w", err)
	}
	defer gz.Close()

	tw := &tailWriter{max: verifyTailSize}
	if _, err := io.Copy(tw, gz); err != nil {
		return nil, fmt.Errorf("verify: gzip stream integrity check failed: %w", err)
	}
	if err := gz.Close(); err != nil {
		return nil, fmt.Errorf("verify: gzip CRC32/ISIZE verification failed: %w", err)
	}

	if tw.total == 0 {
		return nil, errors.New("verify: decompressed SQL payload is empty")
	}
	trailerFound := bytes.Contains(tw.tail, []byte(dumpTrailerMarker))
	if !trailerFound {
		return nil, errors.New("verify: missing MySQL/MariaDB '-- Dump completed on ' trailer (dump may be truncated)")
	}

	return &VerifyResult{
		CompressedBytes:   info.Size(),
		UncompressedBytes: tw.total,
		TrailerFound:      true,
	}, nil
}
