package memcache

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestShardedCacheHardening(t *testing.T) {
	t.Parallel()

	t.Run("loader panic converted to error without crashing process", func(t *testing.T) {
		t.Parallel()
		c := NewShardedCache[string, string](CacheOptions{Shards: 4, MaxEntries: 16})
		_, err := c.GetOrLoad(context.Background(), "panic-key", time.Minute, func(_ context.Context) (string, error) {
			panic("boom-in-loader")
		})
		if err == nil || !strings.Contains(err.Error(), "boom-in-loader") {
			t.Fatalf("expected recovered panic error, got %v", err)
		}
	})

	t.Run("nil interface value does not panic on type assertion", func(t *testing.T) {
		t.Parallel()
		c := NewShardedCache[string, any](CacheOptions{Shards: 4, MaxEntries: 16})
		v, err := c.GetOrLoad(context.Background(), "nil-val", time.Minute, func(_ context.Context) (any, error) {
			return nil, nil
		})
		if err != nil || v != nil {
			t.Fatalf("GetOrLoad(nil any) = (%v, %v), want (nil, nil)", v, err)
		}
	})

	t.Run("struct keys do not collide in singleflightKey", func(t *testing.T) {
		t.Parallel()
		type tenantKey struct{ Company, Name string }
		k1 := singleflightKey(tenantKey{Company: "a b", Name: "c"})
		k2 := singleflightKey(tenantKey{Company: "a", Name: "b c"})
		if k1 == k2 {
			t.Fatalf("struct singleflight keys collided: %q == %q", k1, k2)
		}
	})

	t.Run("default MaxEntries bounds cache when omitted", func(t *testing.T) {
		t.Parallel()
		c := NewShardedCache[string, int](CacheOptions{})
		if c.maxPerShard <= 0 {
			t.Fatalf("expected bounded default maxPerShard > 0, got %d", c.maxPerShard)
		}
	})
}
