package launcher

import (
	"context"
	"io"
	"strings"
	"testing"
)

func TestLauncherStreamHardening(t *testing.T) {
	t.Parallel()

	t.Run("RollingTail caps backing buffer on oversized single line", func(t *testing.T) {
		t.Parallel()
		tail := NewRollingTail(64)
		huge := strings.Repeat("x", 1024*1024) + "END"
		tail.AppendLine(huge)
		got := tail.String()
		if len(got) != 64 || !strings.HasSuffix(got, "END\n") {
			t.Fatalf("tail = %q (len=%d), want len=64 ending in END\\n", got, len(got))
		}
		if cap(tail.buf) > 128 {
			t.Fatalf("tail backing cap = %d, expected bounded near limit=64", cap(tail.buf))
		}
	})

	t.Run("DrainStderr drains remaining bytes after oversized line without deadlocking writer", func(t *testing.T) {
		t.Parallel()
		pr, pw := io.Pipe()
		tail := NewRollingTail(256)
		done := make(chan struct{})
		go func() {
			defer close(done)
			DrainStderr(context.Background(), pr, tail, DrainOptions{CLIName: "test"})
		}()

		// Write a single line exceeding DefaultScannerMaxLine (16 MiB) plus trailing data.
		chunk := make([]byte, 1024*1024)
		for i := range chunk {
			chunk[i] = 'a'
		}
		for range 17 {
			if _, err := pw.Write(chunk); err != nil {
				t.Fatalf("writer blocked or failed while draining oversized stderr: %v", err)
			}
		}
		if _, err := pw.Write([]byte("\ntrailing-after-huge\n")); err != nil {
			t.Fatalf("write trailing: %v", err)
		}
		_ = pw.Close()
		<-done

		if !strings.Contains(tail.String(), "stderr truncated") {
			t.Fatalf("expected truncation marker in tail, got %q", tail.String())
		}
	})
}
