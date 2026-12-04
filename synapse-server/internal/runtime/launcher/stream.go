package launcher

import (
	"bufio"
	"context"
	"io"
	"log/slog"
	"strings"
	"sync"
)

const (
	// DefaultScannerInitBuf is the initial line scanner buffer size (64 KiB).
	DefaultScannerInitBuf = 64 * 1024
	// DefaultScannerMaxLine is the maximum single line length (16 MiB) to avoid
	// truncating large tool_result or base64 JSON frames.
	DefaultScannerMaxLine = 16 * 1024 * 1024
	// DefaultStderrTailBytes is the default rolling stderr diagnostic buffer cap (2 KiB).
	DefaultStderrTailBytes = 2048
)

// NewLineScanner creates a bufio.Scanner configured to read single lines up to
// maxLineBytes (defaulting to DefaultScannerMaxLine when maxLineBytes <= 0).
func NewLineScanner(r io.Reader, maxLineBytes int) *bufio.Scanner {
	if maxLineBytes <= 0 {
		maxLineBytes = DefaultScannerMaxLine
	}
	sc := bufio.NewScanner(r)
	initBuf := min(DefaultScannerInitBuf, maxLineBytes)
	sc.Buffer(make([]byte, initBuf), maxLineBytes)
	return sc
}

// RollingTail is a concurrency-safe bounded tail buffer retaining at most limit
// trailing bytes of diagnostic stderr output.
type RollingTail struct {
	mu    sync.Mutex
	buf   []byte
	limit int
}

// NewRollingTail creates a RollingTail capped at limit bytes (defaulting to
// DefaultStderrTailBytes when limit <= 0).
func NewRollingTail(limit int) *RollingTail {
	if limit <= 0 {
		limit = DefaultStderrTailBytes
	}
	return &RollingTail{limit: limit}
}

// AppendLine appends line followed by a newline, compacting the front whenever
// total bytes exceed limit so backing storage never grows unboundedly.
func (t *RollingTail) AppendLine(line string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	lineLen := len(line) + 1
	if lineLen >= t.limit {
		// Copy only the trailing t.limit bytes directly so a multi-MiB line
		// never inflates t.buf's backing capacity above t.limit.
		if cap(t.buf) < t.limit {
			t.buf = make([]byte, t.limit)
		} else {
			t.buf = t.buf[:t.limit]
		}
		if t.limit == 1 {
			t.buf[0] = '\n'
			return
		}
		tailChars := t.limit - 1
		copy(t.buf[:tailChars], line[len(line)-tailChars:])
		t.buf[tailChars] = '\n'
		return
	}
	t.buf = append(t.buf, line...)
	t.buf = append(t.buf, '\n')
	if len(t.buf) > t.limit {
		excess := len(t.buf) - t.limit
		copy(t.buf, t.buf[excess:])
		t.buf = t.buf[:t.limit]
	}
}

// String returns a snapshot of the retained tail bytes.
func (t *RollingTail) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return string(t.buf)
}

// DrainOptions configures background stderr draining, noise suppression, and
// redacted debug logging.
type DrainOptions struct {
	SessionID     string
	CLIName       string
	IgnoreSubstrs []string
	Logger        *slog.Logger
}

// DrainStderr reads all lines from r until EOF so child processes never block on
// full stderr pipes, logs each line at debug level via opts.Logger (expected to
// be wrapped with obs redaction), and appends non-ignored lines to tail.
func DrainStderr(ctx context.Context, r io.Reader, tail *RollingTail, opts DrainOptions) {
	if r == nil {
		return
	}
	sc := NewLineScanner(r, DefaultScannerMaxLine)
	for sc.Scan() {
		line := sc.Text()
		if opts.Logger != nil {
			opts.Logger.DebugContext(ctx, "cli stderr",
				slog.String("session_id", opts.SessionID),
				slog.String("cli", opts.CLIName),
				slog.String("line", line),
			)
		}
		if tail == nil || shouldIgnoreLine(line, opts.IgnoreSubstrs) {
			continue
		}
		tail.AppendLine(line)
	}
	if err := sc.Err(); err != nil {
		if tail != nil {
			tail.AppendLine("[stderr truncated: " + err.Error() + "]")
		}
		// Keep draining remaining stderr bytes to EOF so the child process can
		// never deadlock on a full pipe after emitting an oversized line.
		_, _ = io.Copy(io.Discard, r)
	}
}

func shouldIgnoreLine(line string, ignore []string) bool {
	for _, sub := range ignore {
		if sub != "" && strings.Contains(line, sub) {
			return true
		}
	}
	return false
}
