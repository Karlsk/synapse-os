package lifecycle

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

func TestShutdownManagerRespectsCallerCancel(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(context.Background())
	mgr := NewShutdownManager(5*time.Second, nil)

	var hook2Called atomic.Bool
	mgr.Register(PhaseHTTP, "first", time.Second, func(hctx context.Context) error {
		cancel()
		<-hctx.Done()
		return hctx.Err()
	})
	mgr.Register(PhaseStorage, "second", time.Second, func(_ context.Context) error {
		hook2Called.Store(true)
		return nil
	})

	err := mgr.Shutdown(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Shutdown() err = %v, want context.Canceled", err)
	}
	if hook2Called.Load() {
		t.Fatalf("expected second hook to be skipped after caller context canceled")
	}
}
