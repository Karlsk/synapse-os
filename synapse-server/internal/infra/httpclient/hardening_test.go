package httpclient

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"testing"
	"time"
)

func TestHTTPClientHardening(t *testing.T) {
	t.Parallel()

	t.Run("parseRetryAfter does not overflow int64 on huge delta-seconds", func(t *testing.T) {
		t.Parallel()
		d, ok := parseRetryAfter("99999999999999", time.Now(), 30*time.Second)
		if !ok || d != 30*time.Second {
			t.Fatalf("parseRetryAfter(huge, 30s) = (%v, %v), want (30s, true)", d, ok)
		}
		d2, ok2 := parseRetryAfter("99999999999999", time.Now(), 0)
		if !ok2 || d2 <= 0 {
			t.Fatalf("parseRetryAfter(huge, 0) = (%v, %v), want positive duration", d2, ok2)
		}
	})

	t.Run("TLS and x509 errors are never retried", func(t *testing.T) {
		t.Parallel()
		nonRetryable := []error{
			tls.AlertError(42),
			tls.RecordHeaderError{Msg: "oversized record"},
			&tls.CertificateVerificationError{Err: errors.New("bad cert")},
			x509.ConstraintViolationError{},
			x509.InsecureAlgorithmError(0),
			x509.UnhandledCriticalExtension{},
			x509.SystemRootsError{Err: errors.New("no roots")},
		}
		for _, err := range nonRetryable {
			if isRetryableError(err) {
				t.Errorf("expected %T to be non-retryable", err)
			}
		}
	})

	t.Run("idleTimeoutReadCloser has no race under rapid reads near timeout", func(t *testing.T) {
		t.Parallel()
		pr, pw := io.Pipe()
		rc := newIdleTimeoutReadCloser(pr, 25*time.Millisecond, "sse", "example.com")
		go func() {
			defer pw.Close()
			for range 10 {
				time.Sleep(5 * time.Millisecond)
				_, _ = pw.Write([]byte("chunk"))
			}
		}()
		buf := make([]byte, 16)
		total := 0
		for {
			n, err := rc.Read(buf)
			total += n
			if err == io.EOF {
				break
			}
			if err != nil {
				t.Fatalf("unexpected Read error: %v", err)
			}
		}
		_ = rc.Close()
		if total != 50 {
			t.Fatalf("total bytes read = %d, want 50", total)
		}
	})
}
