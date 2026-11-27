package db

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type stubTx struct {
	pgx.Tx
}

func TestQuerierFromCtxAndWithoutTx(t *testing.T) {
	t.Parallel()

	pool := &pgxpool.Pool{}
	d := &DB{pool: pool}

	// nil and plain contexts fall back to pool.
	if got := QuerierFromCtx(nil, pool); got != pool {
		t.Fatalf("QuerierFromCtx(nil, pool) = %T, want pool", got)
	}
	if got := QuerierFromCtx(context.Background(), pool); got != pool {
		t.Fatalf("QuerierFromCtx(bg, pool) = %T, want pool", got)
	}
	if InTx(context.Background()) {
		t.Fatalf("InTx(bg) = true, want false")
	}

	// Context carrying an active tx returns the tx via both QuerierFromCtx and DB.Querier.
	tx := stubTx{}
	txCtx := context.WithValue(context.Background(), txCtxKey{}, pgx.Tx(tx))
	if !InTx(txCtx) {
		t.Fatalf("InTx(txCtx) = false, want true")
	}
	if got := QuerierFromCtx(txCtx, pool); got != tx {
		t.Fatalf("QuerierFromCtx(txCtx, pool) = %T, want stubTx", got)
	}
	if got := d.Querier(txCtx); got != tx {
		t.Fatalf("DB.Querier(txCtx) = %T, want stubTx", got)
	}

	// WithoutTx strips the tx handle so QuerierFromCtx falls back to pool.
	stripped := WithoutTx(txCtx)
	if InTx(stripped) {
		t.Fatalf("InTx(WithoutTx(txCtx)) = true, want false")
	}
	if got := QuerierFromCtx(stripped, pool); got != pool {
		t.Fatalf("QuerierFromCtx(WithoutTx(txCtx), pool) = %T, want pool", got)
	}
}
