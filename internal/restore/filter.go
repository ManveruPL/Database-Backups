package restore

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"regexp"
	"strings"
)

const filterBufSize = 64 * 1024

// FilterOptions toggles streaming cross-server SQL compatibility filters.
type FilterOptions struct {
	StripDefiner        bool
	StripMariaDBSandbox bool
	StripGTID           bool
}

func (o FilterOptions) anyEnabled() bool {
	return o.StripDefiner || o.StripMariaDBSandbox || o.StripGTID
}

var (
	// Matches standalone conditional comments containing only a DEFINER clause,
	// e.g. /*!50017 DEFINER=`u`@`h`*/ (as emitted by mysqldump for triggers).
	reStandaloneDefinerComment = regexp.MustCompile("(?i)/\\*!\\d+\\s+DEFINER\\s*=\\s*(?:`(?:``|[^`])*`|'(?:\\\\'|''|[^'])*'|[^\\s@*/]+)@(?:`(?:``|[^`])*`|'(?:\\\\'|''|[^'])*'|[^\\s*/]+)\\s*\\*/\\s*")

	// Matches inline DEFINER=... clauses inside CREATE or /*!50013 ... */ statements.
	reInlineDefiner = regexp.MustCompile("(?i)\\bDEFINER\\s*=\\s*(?:`(?:``|[^`])*`|'(?:\\\\'|''|[^'])*'|[^\\s@*/]+)@(?:`(?:``|[^`])*`|'(?:\\\\'|''|[^'])*'|[^\\s*/]+)\\s*")

	// Matches SQL SECURITY DEFINER (rewritten to SQL SECURITY INVOKER).
	reSQLSecurityDefiner = regexp.MustCompile(`(?i)\bSQL\s+SECURITY\s+DEFINER\b`)

	// Matches leading empty line check for MariaDB sandbox pragma (with or without newline).
	reMariaDBSandboxLine = regexp.MustCompile(`(?i)^\s*/\*!999999\\-\s*enable\s+the\s+sandbox\s+mode\s*\*/\s*;?\s*\r?\n?$`)

	// Matches GTID / SQL_LOG_BIN statements that fail on non-SUPER / shared hosting users.
	reGTIDLineStart = regexp.MustCompile(`(?i)^\s*SET\s+(?:@@(?:GLOBAL|SESSION)\.GTID_PURGED|@@SESSION\.SQL_LOG_BIN|@MYSQLDUMP_TEMP_LOG_BIN\s*=\s*@@SESSION\.SQL_LOG_BIN)\b`)
)

// NewFilterReader wraps r with a chunk-safe streaming SQL compatibility filter.
// Lines exceeding the 64 KB buffer (such as multi-MB WordPress INSERT statements)
// are passed through verbatim without buffering or truncation.
func NewFilterReader(r io.Reader, opts FilterOptions) io.Reader {
	if !opts.anyEnabled() {
		return r
	}
	return &filterReader{
		br:   bufio.NewReaderSize(r, filterBufSize),
		opts: opts,
	}
}

type filterReader struct {
	br                *bufio.Reader
	opts              FilterOptions
	pending           []byte
	skipUntilSemicol  bool
	passLineRemainder bool
	eof               bool
}

func (f *filterReader) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	for len(f.pending) == 0 {
		if f.eof {
			return 0, io.EOF
		}
		if err := f.fill(); err != nil {
			if errors.Is(err, io.EOF) && len(f.pending) > 0 {
				break
			}
			return 0, err
		}
	}

	n := copy(p, f.pending)
	f.pending = f.pending[n:]
	return n, nil
}

func (f *filterReader) fill() error {
	for {
		chunk, err := f.br.ReadSlice('\n')
		isFull := errors.Is(err, bufio.ErrBufferFull)
		isEOF := errors.Is(err, io.EOF)

		if len(chunk) == 0 {
			if isEOF {
				f.eof = true
				return io.EOF
			}
			if err != nil && !isFull {
				return err
			}
			continue
		}

		// Continuation of a previously oversized (>64 KB) line.
		if f.passLineRemainder {
			if !isFull {
				f.passLineRemainder = false
			}
			if isEOF {
				f.eof = true
			}
			f.pending = append(f.pending[:0], chunk...)
			return nil
		}

		// Continuation of a multi-line GTID_PURGED statement being stripped.
		if f.skipUntilSemicol {
			if bytes.ContainsRune(chunk, ';') {
				f.skipUntilSemicol = false
			}
			if isEOF {
				f.eof = true
				return io.EOF
			}
			if err != nil && !isFull {
				return err
			}
			continue
		}

		// Oversized line start (e.g., multi-MB INSERT): pass through verbatim without buffering.
		if isFull {
			if f.opts.StripGTID && reGTIDLineStart.Match(chunk) {
				f.skipUntilSemicol = !bytes.ContainsRune(chunk, ';')
				continue
			}
			f.passLineRemainder = true
			f.pending = append(f.pending[:0], chunk...)
			return nil
		}

		if isEOF {
			f.eof = true
		}

		out, drop := f.transformLine(chunk)
		if drop {
			if isEOF {
				return io.EOF
			}
			if err != nil {
				return err
			}
			continue
		}

		f.pending = append(f.pending[:0], out...)
		if err != nil && !isEOF {
			return err
		}
		return nil
	}
}

func (f *filterReader) transformLine(line []byte) ([]byte, bool) {
	if f.opts.StripMariaDBSandbox && reMariaDBSandboxLine.Match(line) {
		return nil, true
	}

	if f.opts.StripGTID && reGTIDLineStart.Match(line) {
		if !bytes.ContainsRune(line, ';') {
			f.skipUntilSemicol = true
		}
		return nil, true
	}

	if f.opts.StripDefiner {
		if hasDefinerOrSecurityKeyword(line) {
			return stripDefinerFromLine(line), false
		}
	}

	return line, false
}

func hasDefinerOrSecurityKeyword(line []byte) bool {
	s := strings.ToUpper(string(line))
	return strings.Contains(s, "DEFINER")
}

func stripDefinerFromLine(line []byte) []byte {
	out := reStandaloneDefinerComment.ReplaceAll(line, nil)
	out = reInlineDefiner.ReplaceAll(out, nil)
	out = reSQLSecurityDefiner.ReplaceAll(out, []byte("SQL SECURITY INVOKER"))
	return out
}
