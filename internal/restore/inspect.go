package restore

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"

	"github.com/ManveruPL/Database-Backups/internal/models"
	"github.com/klauspost/compress/gzip"
)

const (
	dumpTrailerMarker   = "-- Dump completed on "
	inspectTailSize     = 2048
	inspectLineBufSize  = 64 * 1024
	inspectPrefixMaxLen = 1024
)

var (
	reCreateTable     = regexp.MustCompile("(?i)^\\s*CREATE\\s+(?:TEMPORARY\\s+)?TABLE\\s+(?:IF\\s+NOT\\s+EXISTS\\s+)?(?:`([^`]+)`|([a-zA-Z0-9_$]+))")
	reCreateView      = regexp.MustCompile("(?i)(?:^\\s*CREATE\\b.*\\bVIEW\\s+|^\\s*/\\*!50001\\s+(?:CREATE\\b.*\\b)?VIEW\\s+)(?:`([^`]+)`|([a-zA-Z0-9_$]+))")
	reCreateTrigger   = regexp.MustCompile("(?i)(?:^\\s*CREATE\\b.*\\bTRIGGER\\s+|/\\*!50003\\s+TRIGGER\\s+)")
	reCreateRoutine   = regexp.MustCompile("(?i)(?:^\\s*CREATE\\b.*\\b(?:PROCEDURE|FUNCTION)\\s+|/\\*!50003\\s+(?:PROCEDURE|FUNCTION)\\s+)")
	reInsertInto      = regexp.MustCompile("(?i)^\\s*INSERT\\s+(?:IGNORE\\s+)?INTO\\s+")
	reHeaderDBComment = regexp.MustCompile(`(?i)^--\s+Host:\s+.*\s+Database:\s+(\S+)`)
	reUseDB           = regexp.MustCompile("(?i)^\\s*USE\\s+(?:`([^`]+)`|([a-zA-Z0-9_$-]+))\\s*;")
	reMariaDBSandbox  = regexp.MustCompile(`(?i)^\s*/\*!999999\\-\s*enable\s+the\s+sandbox\s+mode\s*\*/\s*;?\s*$`)
	reGTIDStatement   = regexp.MustCompile(`(?i)^\s*SET\s+(?:@@(?:GLOBAL|SESSION)\.GTID_PURGED|@@SESSION\.SQL_LOG_BIN|@MYSQLDUMP_TEMP_LOG_BIN\s*=\s*@@SESSION\.SQL_LOG_BIN)\b`)
	reDefinerToken    = regexp.MustCompile(`(?i)\bDEFINER\s*=`)
)

type rollingTail struct {
	buf []byte
	max int
}

func (t *rollingTail) append(p []byte) {
	if len(p) >= t.max {
		t.buf = append(t.buf[:0], p[len(p)-t.max:]...)
		return
	}
	overflow := len(t.buf) + len(p) - t.max
	if overflow > 0 {
		t.buf = append(t.buf[:0], t.buf[overflow:]...)
	}
	t.buf = append(t.buf, p...)
}

// InspectFile runs Level 1 offline deep verification on a local .sql.gz or plain .sql file.
// It streams the entire file without writing uncompressed SQL to disk and without using
// bufio.Scanner, so arbitrarily large single-line INSERT statements are handled safely.
func InspectFile(filePath string) (*models.BackupInspectResult, error) {
	res := &models.BackupInspectResult{
		FilePath: filePath,
		Tables:   []string{},
		Warnings: []string{},
	}

	info, err := os.Stat(filePath)
	if err != nil {
		res.Error = fmt.Sprintf("stat backup file: %v", err)
		return res, fmt.Errorf("inspect: %s", res.Error)
	}
	if info.IsDir() {
		res.Error = "path is a directory, expected a backup file"
		return res, fmt.Errorf("inspect: %s", res.Error)
	}
	if info.Size() == 0 {
		res.Error = "backup file is empty"
		return res, fmt.Errorf("inspect: %s", res.Error)
	}

	f, err := os.Open(filePath)
	if err != nil {
		res.Error = fmt.Sprintf("open backup file: %v", err)
		return res, fmt.Errorf("inspect: %s", res.Error)
	}
	defer f.Close()

	var magic [2]byte
	nMagic, magicErr := io.ReadFull(f, magic[:])
	if magicErr != nil && !errors.Is(magicErr, io.ErrUnexpectedEOF) && !errors.Is(magicErr, io.EOF) {
		res.Error = fmt.Sprintf("read backup header: %v", magicErr)
		return res, fmt.Errorf("inspect: %s", res.Error)
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		res.Error = fmt.Sprintf("seek backup file: %v", err)
		return res, fmt.Errorf("inspect: %s", res.Error)
	}

	isGzipMagic := nMagic == 2 && magic[0] == 0x1f && magic[1] == 0x8b
	extIsGz := strings.HasSuffix(strings.ToLower(filePath), ".gz")
	if extIsGz && !isGzipMagic {
		res.IsGzip = true
		res.CompressedBytes = info.Size()
		res.Error = "invalid gzip header (file does not start with gzip magic bytes 0x1f 0x8b)"
		return res, nil
	}

	var reader io.Reader = f
	var gz *gzip.Reader
	if isGzipMagic {
		res.IsGzip = true
		res.CompressedBytes = info.Size()
		gz, err = gzip.NewReader(f)
		if err != nil {
			res.Error = fmt.Sprintf("invalid gzip header: %v", err)
			return res, nil
		}
		defer gz.Close()
		reader = gz
	}

	br := bufio.NewReaderSize(reader, inspectLineBufSize)
	tail := &rollingTail{max: inspectTailSize}
	tableSeen := make(map[string]struct{})
	viewNames := make(map[string]struct{})
	var headerParts []string

	inLineContinuation := false
	lineNo := 0
	var streamErr error

	for {
		chunk, rErr := br.ReadSlice('\n')
		if len(chunk) > 0 {
			res.UncompressedBytes += int64(len(chunk))
			tail.append(chunk)

			if !inLineContinuation {
				lineNo++
				prefix := chunk
				if len(prefix) > inspectPrefixMaxLen {
					prefix = prefix[:inspectPrefixMaxLen]
				}
				line := string(bytes.TrimRight(prefix, "\r\n"))
				classifyInspectLine(line, lineNo, res, tableSeen, viewNames, &headerParts)
			}
		}

		if errors.Is(rErr, bufio.ErrBufferFull) {
			inLineContinuation = true
			continue
		}
		inLineContinuation = false

		if errors.Is(rErr, io.EOF) {
			break
		}
		if rErr != nil {
			streamErr = rErr
			break
		}
	}

	if streamErr != nil {
		if res.IsGzip {
			res.Error = fmt.Sprintf("gzip stream integrity check failed: %v", streamErr)
		} else {
			res.Error = fmt.Sprintf("read SQL stream failed: %v", streamErr)
		}
		return res, nil
	}

	if gz != nil {
		if err := gz.Close(); err != nil {
			res.Error = fmt.Sprintf("gzip CRC32/ISIZE verification failed: %v", err)
			return res, nil
		}
	}

	if res.UncompressedBytes == 0 {
		res.Error = "decompressed SQL payload is empty"
		return res, nil
	}

	// Remove any view names that were initially seen as mysqldump placeholder CREATE TABLEs.
	filteredTables := make([]string, 0, len(res.Tables))
	for _, t := range res.Tables {
		if _, isView := viewNames[strings.ToLower(t)]; isView {
			continue
		}
		filteredTables = append(filteredTables, t)
	}
	res.Tables = filteredTables
	res.TableCount = len(res.Tables)
	res.SourceHeader = strings.Join(headerParts, " | ")

	res.TrailerFound = bytes.Contains(tail.buf, []byte(dumpTrailerMarker))
	if !res.TrailerFound {
		msg := "Missing MySQL/MariaDB '-- Dump completed on ' trailer (dump may be truncated)"
		res.Warnings = append(res.Warnings, msg)
		res.Error = msg
	}
	if res.HasDefiner {
		res.Warnings = append(res.Warnings, "Contains DEFINER clauses — consider enabling 'Strip DEFINER' when restoring to another server or user")
	}
	if res.HasMariaDBSandbox {
		res.Warnings = append(res.Warnings, "Contains MariaDB sandbox mode header (/*!999999\\- enable the sandbox mode */) — strip it when restoring to MySQL 8/9")
	}
	if res.HasGTIDPurged {
		res.Warnings = append(res.Warnings, "Contains GTID_PURGED / SQL_LOG_BIN statements — strip them when restoring to shared hosting or non-SUPER users")
	}

	res.Valid = res.Error == "" && res.TrailerFound
	return res, nil
}

func classifyInspectLine(
	line string,
	lineNo int,
	res *models.BackupInspectResult,
	tableSeen map[string]struct{},
	viewNames map[string]struct{},
	headerParts *[]string,
) {
	if line == "" {
		return
	}

	trimmed := strings.TrimSpace(line)
	if trimmed == "" {
		return
	}

	// Collect header metadata from the top of the dump.
	if lineNo <= 20 && strings.HasPrefix(trimmed, "-- ") {
		lower := strings.ToLower(trimmed)
		if (strings.HasPrefix(lower, "-- mysql dump") ||
			strings.HasPrefix(lower, "-- mariadb dump") ||
			strings.HasPrefix(lower, "-- server version")) && len(*headerParts) < 2 {
			*headerParts = append(*headerParts, strings.TrimSpace(strings.TrimPrefix(trimmed, "--")))
		}
		if res.SourceDBName == "" {
			if m := reHeaderDBComment.FindStringSubmatch(trimmed); len(m) > 1 {
				res.SourceDBName = m[1]
			}
		}
	}

	if res.SourceDBName == "" {
		if m := reUseDB.FindStringSubmatch(trimmed); len(m) > 2 {
			res.SourceDBName = firstNonEmpty(m[1], m[2])
		}
	}

	if !res.HasMariaDBSandbox && reMariaDBSandbox.MatchString(trimmed) {
		res.HasMariaDBSandbox = true
		return
	}

	if !res.HasGTIDPurged && reGTIDStatement.MatchString(trimmed) {
		res.HasGTIDPurged = true
	}

	if !res.HasDefiner && (strings.HasPrefix(trimmed, "/*!") || strings.HasPrefix(strings.ToUpper(trimmed), "CREATE ")) {
		if reDefinerToken.MatchString(trimmed) {
			res.HasDefiner = true
		}
	}

	if reInsertInto.MatchString(trimmed) {
		res.InsertCount++
		return
	}

	if m := reCreateView.FindStringSubmatch(trimmed); len(m) > 2 {
		res.ViewCount++
		viewName := firstNonEmpty(m[1], m[2])
		if viewName != "" {
			viewNames[strings.ToLower(viewName)] = struct{}{}
		}
		return
	}

	if reCreateTrigger.MatchString(trimmed) {
		res.TriggerCount++
		return
	}

	if reCreateRoutine.MatchString(trimmed) {
		res.RoutineCount++
		return
	}

	// Skip mysqldump's temporary /*!50001 CREATE TABLE ... */ placeholders for views.
	if strings.HasPrefix(trimmed, "/*!50001") {
		return
	}
	if m := reCreateTable.FindStringSubmatch(trimmed); len(m) > 2 {
		tbl := firstNonEmpty(m[1], m[2])
		if tbl != "" {
			key := strings.ToLower(tbl)
			if _, exists := tableSeen[key]; !exists {
				tableSeen[key] = struct{}{}
				res.Tables = append(res.Tables, tbl)
			}
		}
	}
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
