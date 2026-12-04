package postgres

import (
	"context"
	"strings"
	"time"

	"github.com/Karlsk/synapse-os/internal/core/tenant"
	"github.com/Karlsk/synapse-os/internal/infra/db"
	"github.com/jackc/pgx/v5/pgxpool"
)

// baseStore centralizes pool/tx lookup and fail-closed tenant extraction,
// delegating connection pooling and transaction propagation to L0 internal/infra/db.
type baseStore struct {
	pool *pgxpool.Pool
}

// q returns the active pgx.Tx from ctx when inside db.TxManager.WithinTx,
// otherwise falls back to the underlying pgxpool.Pool.
func (b *baseStore) q(ctx context.Context) db.Querier {
	return db.QuerierFromCtx(ctx, b.pool)
}

// company extracts the validated tenant ID from ctx and fails closed if absent.
// Every exported method on tenant-scoped stores MUST invoke s.company(ctx).
func (b *baseStore) company(ctx context.Context) (string, error) {
	return tenant.Require(ctx)
}

// utc normalizes t to UTC millisecond precision (matching PG17 TIMESTAMPTZ
// and legacy DATETIME(3)), defaulting zero timestamps to current UTC time.
// Use utc only for write timestamps (created_at/updated_at); for query filter
// bounds or prune cutoffs, use utcExact so a zero time never becomes time.Now().
func utc(t time.Time) time.Time {
	if t.IsZero() {
		return time.Now().UTC().Truncate(time.Millisecond)
	}
	return t.UTC().Truncate(time.Millisecond)
}

// utcExact normalizes t to UTC millisecond precision while preserving zero values,
// preventing query/prune lower-bound filters from silently turning into time.Now().
func utcExact(t time.Time) time.Time {
	if t.IsZero() {
		return time.Time{}
	}
	return t.UTC().Truncate(time.Millisecond)
}

func utcPtr(t *time.Time) *time.Time {
	if t == nil || t.IsZero() {
		return nil
	}
	v := t.UTC().Truncate(time.Millisecond)
	return &v
}

// nullableJSONB converts empty byte slices to nil (SQL NULL) while preserving
// non-empty JSON payloads for PG17 JSONB columns.
func nullableJSONB(b []byte) []byte {
	if len(b) == 0 {
		return nil
	}
	return b
}

func joinCSV(items []string) string {
	if len(items) == 0 {
		return ""
	}
	return strings.Join(items, ",")
}

func splitCSV(raw string) []string {
	if raw == "" {
		return []string{}
	}
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if s := strings.TrimSpace(p); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func joinLines(items []string) string {
	if len(items) == 0 {
		return ""
	}
	return strings.Join(items, "\n")
}

func splitLines(raw string) []string {
	if raw == "" {
		return []string{}
	}
	parts := strings.Split(raw, "\n")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

// clampLimit normalizes a caller-supplied row limit into [1, maxLimit], falling
// back to defaultLimit when limit <= 0 so no query can request unbounded rows.
func clampLimit(limit, defaultLimit, maxLimit int) int {
	if limit <= 0 {
		limit = defaultLimit
	}
	if maxLimit > 0 && limit > maxLimit {
		return maxLimit
	}
	return limit
}
