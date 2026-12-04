package obs

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"reflect"
	"regexp"
	"strings"
)

var (
	bearerRe       = regexp.MustCompile(`(?i)\b(Bearer|Basic)\s+[A-Za-z0-9._~+/=-]{8,}`)
	urlCredRe      = regexp.MustCompile(`([a-zA-Z][a-zA-Z0-9+.-]*://[^:@/\s?"',;)\]}]+):([^\s/?"',;)\]}]+)@`)
	pgKeywordPwdRe = regexp.MustCompile(`(?i)\b(password\s*=\s*)(?:'(?:[^'\\]|\\.)*'|"(?:[^"\\]|\\.)*"|[^&\s]+)`)
	apiKeyTokenRe  = regexp.MustCompile(`\b(?:sk-(?:ant-|proj-|svcacct-)?[A-Za-z0-9_-]{16,})`)
	sensitiveKeys  = []string{
		"password", "passwd", "secret", "api_key", "apikey", "token",
		"authorization", "cookie", "set_cookie", "private_key",
		"key_cipher", "secret_cipher", "data_key_cipher", "credential",
	}
)

type redactingHandler struct {
	next      slog.Handler
	redactAll bool
}

// NewRedactingHandler wraps next to automatically redact sensitive keys, nested
// groups, inline Bearer/Basic tokens, API key literals, and URL/DSN passwords.
func NewRedactingHandler(next slog.Handler) slog.Handler {
	return &redactingHandler{next: next}
}

func (h *redactingHandler) Enabled(ctx context.Context, level slog.Level) bool {
	return h.next.Enabled(ctx, level)
}

func (h *redactingHandler) Handle(ctx context.Context, r slog.Record) error {
	clean := slog.NewRecord(r.Time, r.Level, redactString(r.Message), r.PC)
	r.Attrs(func(a slog.Attr) bool {
		clean.AddAttrs(redactAttr(a, h.redactAll))
		return true
	})
	return h.next.Handle(ctx, clean)
}

func (h *redactingHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	redacted := make([]slog.Attr, len(attrs))
	for i, a := range attrs {
		redacted[i] = redactAttr(a, h.redactAll)
	}
	return &redactingHandler{next: h.next.WithAttrs(redacted), redactAll: h.redactAll}
}

func (h *redactingHandler) WithGroup(name string) slog.Handler {
	return &redactingHandler{
		next:      h.next.WithGroup(name),
		redactAll: h.redactAll || isSensitiveKey(name),
	}
}

// isSensitiveKey matches common secret key names case-insensitively across hyphen/underscore variants.
func isSensitiveKey(key string) bool {
	k := strings.ToLower(strings.ReplaceAll(key, "-", "_"))
	for _, pat := range sensitiveKeys {
		if strings.Contains(k, pat) {
			return true
		}
	}
	return false
}

func redactString(s string) string {
	s = urlCredRe.ReplaceAllString(s, "${1}:***@")
	s = pgKeywordPwdRe.ReplaceAllString(s, "${1}***")
	s = bearerRe.ReplaceAllString(s, "${1} "+RedactedValue)
	s = apiKeyTokenRe.ReplaceAllString(s, RedactedValue)
	return s
}

func redactAttr(a slog.Attr, forceRedact bool) slog.Attr {
	// Resolve LogValuer implementations before inspecting kind/value so custom types cannot leak secrets.
	a.Value = a.Value.Resolve()
	if forceRedact || isSensitiveKey(a.Key) {
		return slog.String(a.Key, RedactedValue)
	}
	if a.Value.Kind() == slog.KindGroup {
		attrs := a.Value.Group()
		out := make([]slog.Attr, len(attrs))
		for i, sub := range attrs {
			out[i] = redactAttr(sub, false)
		}
		return slog.Attr{Key: a.Key, Value: slog.GroupValue(out...)}
	}
	if a.Value.Kind() == slog.KindString {
		return slog.String(a.Key, redactString(a.Value.String()))
	}
	if a.Value.Kind() == slog.KindAny {
		switch v := a.Value.Any().(type) {
		case error:
			if v != nil && !isTypedNil(v) {
				return slog.String(a.Key, redactString(v.Error()))
			}
		case http.Header:
			if v != nil {
				cleaned := make(http.Header, len(v))
				for k, vals := range v {
					if isSensitiveKey(k) {
						cleaned[k] = []string{RedactedValue}
						continue
					}
					cp := make([]string, len(vals))
					for i, val := range vals {
						cp[i] = redactString(val)
					}
					cleaned[k] = cp
				}
				return slog.Any(a.Key, cleaned)
			}
		case fmt.Stringer:
			if v != nil && !isTypedNil(v) {
				return slog.String(a.Key, redactString(v.String()))
			}
		case []byte:
			if v != nil {
				return slog.String(a.Key, redactString(string(v)))
			}
		}
	}
	return a
}

func isTypedNil(v any) bool {
	if v == nil {
		return true
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Pointer, reflect.Interface, reflect.Map, reflect.Slice, reflect.Chan, reflect.Func:
		return rv.IsNil()
	default:
		return false
	}
}

// RedactDSN masks the password segment in postgres:// / postgresql:// URLs,
// query parameters (?password=...), and libpq key=value connection strings.
func RedactDSN(raw string) string {
	u, err := url.Parse(raw)
	if err == nil && u.User != nil {
		if _, hasPwd := u.User.Password(); hasPwd {
			// Reconstruct manually to avoid url.URL.String() percent-encoding "***" or special characters unexpectedly.
			u.User = url.UserPassword(u.User.Username(), "***")
			return pgKeywordPwdRe.ReplaceAllString(strings.Replace(u.String(), "%2A%2A%2A", "***", 1), "${1}***")
		}
		return pgKeywordPwdRe.ReplaceAllString(u.String(), "${1}***")
	}
	out := urlCredRe.ReplaceAllString(raw, "${1}:***@")
	return pgKeywordPwdRe.ReplaceAllString(out, "${1}***")
}
