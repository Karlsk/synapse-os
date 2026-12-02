package launcher_test

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"

	"github.com/Karlsk/synapse-os/internal/infra/obs"
	"github.com/Karlsk/synapse-os/internal/runtime/launcher"
)

func TestNewLineScannerHandles4MiBLineAndRejectsAboveCap(t *testing.T) {
	t.Parallel()

	// 4 MiB single JSON line must scan cleanly with default 16 MiB cap.
	payload := strings.Repeat("a", 4*1024*1024)
	line := `{"type":"tool_result","content":"` + payload + `"}`
	sc := launcher.NewLineScanner(strings.NewReader(line+"\n"), 0)
	if !sc.Scan() {
		t.Fatalf("expected 4 MiB line to scan cleanly, err=%v", sc.Err())
	}
	if got := sc.Text(); got != line {
		t.Fatalf("scanned length = %d, want %d", len(got), len(line))
	}
	if sc.Scan() {
		t.Fatalf("expected EOF after single line")
	}
	if err := sc.Err(); err != nil {
		t.Fatalf("unexpected scanner err: %v", err)
	}

	// Explicit smaller cap must return bufio.ErrTooLong when exceeded.
	smallSc := launcher.NewLineScanner(strings.NewReader(strings.Repeat("x", 2048)+"\n"), 1024)
	if smallSc.Scan() {
		t.Fatalf("expected scan failure for line exceeding 1024-byte cap")
	}
	if !errors.Is(smallSc.Err(), bufio.ErrTooLong) {
		t.Fatalf("scanner err = %v, want bufio.ErrTooLong", smallSc.Err())
	}
}

func TestRollingTailBoundsToLimitAndIsRaceFree(t *testing.T) {
	t.Parallel()

	tail := launcher.NewRollingTail(0) // defaults to 2048
	for i := range 200 {
		tail.AppendLine("line-" + strings.Repeat("Z", 30) + "-" + string(rune('A'+(i%26))))
	}
	got := tail.String()
	if len(got) > launcher.DefaultStderrTailBytes {
		t.Fatalf("RollingTail length = %d, want <= %d", len(got), launcher.DefaultStderrTailBytes)
	}
	if !strings.HasSuffix(got, "-R\n") { // (199 % 26) == 17 => 'R'
		t.Fatalf("expected latest line suffix in tail, got tail ending %q", got[max(0, len(got)-20):])
	}

	// Concurrent writers and readers under -race.
	cTail := launcher.NewRollingTail(128)
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 50 {
				cTail.AppendLine("concurrent-stderr-entry")
				_ = cTail.String()
			}
		}()
	}
	wg.Wait()
	if len(cTail.String()) > 128 {
		t.Fatalf("concurrent RollingTail exceeded cap 128: %d", len(cTail.String()))
	}
}

func TestDrainStderrFiltersNoiseAndRedactsLogs(t *testing.T) {
	t.Parallel()

	// Nil reader must be a safe no-op.
	launcher.DrainStderr(context.Background(), nil, launcher.NewRollingTail(64), launcher.DrainOptions{})

	var logBuf bytes.Buffer
	baseHandler := slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelDebug})
	logger := slog.New(obs.NewContextHandler(obs.NewRedactingHandler(baseHandler)))

	stderrData := strings.Join([]string{
		"(node:123) Warning: Setting the NODE_TLS_REJECT_UNAUTHORIZED environment variable to '0' makes TLS connections insecure",
		"(Use `node --trace-warnings ...` to show where the warning was created)",
		"Authorization: Bearer super_secret_token_1234567890",
		"fatal: connection refused",
	}, "\n") + "\n"

	tail := launcher.NewRollingTail(2048)
	launcher.DrainStderr(context.Background(), strings.NewReader(stderrData), tail, launcher.DrainOptions{
		SessionID:     "sess-1",
		CLIName:       "claude",
		IgnoreSubstrs: []string{"NODE_TLS_REJECT_UNAUTHORIZED", "--trace-warnings"},
		Logger:        logger,
	})

	gotTail := tail.String()
	if strings.Contains(gotTail, "NODE_TLS_REJECT_UNAUTHORIZED") || strings.Contains(gotTail, "--trace-warnings") {
		t.Fatalf("expected Node warnings filtered from tail, got %q", gotTail)
	}
	if !strings.Contains(gotTail, "fatal: connection refused") {
		t.Fatalf("expected real stderr error in tail, got %q", gotTail)
	}

	logged := logBuf.String()
	if strings.Contains(logged, "super_secret_token_1234567890") {
		t.Fatalf("expected secret Bearer token redacted from stderr debug logs, got %q", logged)
	}
	if !strings.Contains(logged, obs.RedactedValue) {
		t.Fatalf("expected redaction placeholder %q in logs, got %q", obs.RedactedValue, logged)
	}
}
