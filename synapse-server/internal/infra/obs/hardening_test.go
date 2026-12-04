package obs

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func TestRedactingHandlerHardening(t *testing.T) {
	t.Parallel()

	var buf bytes.Buffer
	h := NewRedactingHandler(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	logger := slog.New(h)

	u, _ := url.Parse("https://alice:s3cr3t@proxy.corp.local:8443/path")
	hdr := http.Header{
		"Authorization": {"Bearer supersecrettoken123456"},
		"X-Trace":       {"ok"},
	}

	logger.Info("outbound",
		slog.Group("credentials", slog.String("raw", "top-secret-group-val")),
		slog.Any("proxy_url", u),
		slog.Any("headers", hdr),
		slog.Any("payload", []byte("key=sk-ant-api03-1234567890abcdef12345678")),
		slog.String("dsn_at", "postgres://user:p@ssw0rd@db.internal:5432/synapse"),
		slog.String("dsn_kv", "host=127.0.0.1 user=synapse password=kvsecret dbname=synapse"),
	)
	logger.WithGroup("token").Info("grouped", slog.String("value", "must-hide-me"))

	// Typed-nil pointer Stringer / error must not panic.
	var nilURL *url.URL
	var nilURLErr *url.Error
	logger.Info("nil_any", "u", nilURL, "err", nilURLErr)

	// URL with :port followed by unrelated email must NOT over-redact.
	logger.Info("json_msg", "body", `{"url":"https://api.example.com:8443","email":"bob@acme.com"}`)

	if got := RedactDSN("postgres://synapse@127.0.0.1:5432/synapse?password=qsecret&sslmode=disable"); strings.Contains(got, "qsecret") {
		t.Errorf("RedactDSN leaked query password: %s", got)
	}

	out := buf.String()
	for _, leaked := range []string{
		"top-secret-group-val",
		"s3cr3t",
		"supersecrettoken123456",
		"sk-ant-api03-1234567890abcdef12345678",
		"p@ssw0rd",
		"kvsecret",
		"must-hide-me",
	} {
		if strings.Contains(out, leaked) {
			t.Errorf("secret %q leaked into log output:\n%s", leaked, out)
		}
	}
	if !strings.Contains(out, "https://api.example.com:8443") || !strings.Contains(out, "bob@acme.com") {
		t.Errorf("urlCredRe over-redacted non-credential URL+email:\n%s", out)
	}
	if !strings.Contains(out, "proxy.corp.local:8443/path") {
		t.Errorf("expected non-secret host/path to remain visible:\n%s", out)
	}
	if !strings.Contains(out, "db.internal:5432/synapse") {
		t.Errorf("expected DSN host/db to remain visible:\n%s", out)
	}
}
