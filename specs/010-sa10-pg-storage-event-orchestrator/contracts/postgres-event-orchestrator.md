# Frozen Contract: `internal/storage/postgres` (SA-10 Closure)

Aligned verbatim with `docs/SuperAgent-Go/DDD/L1/spec_10_pg_storage_event_orchestrator.md` §4 & §5.

## Exported Constructors & Aggregate Wiring (`package postgres`)

```go
// Final 6 tenant-scoped Store constructors:
func NewSuperAgentStateStore(pool *pgxpool.Pool) store.SuperAgentStateStore
func NewSuperAgentWorkStore(pool *pgxpool.Pool) store.SuperAgentWorkStore
func NewInboxEventStore(pool *pgxpool.Pool) store.InboxEventStore
func NewInboxTodoStore(pool *pgxpool.Pool) store.InboxTodoStore
func NewEventSourceStore(pool *pgxpool.Pool) store.EventSourceStore
func NewNoticeStore(pool *pgxpool.Pool) store.NoticeStore

// Unified 38-Store + TxManager aggregate (for L6 wire.go):
type Stores struct {
	Tx store.TxManager
	// ... all 38 store.* interface fields matching spec_10 §4.1 verbatim ...
}

func NewStores(pool *pgxpool.Pool, tx store.TxManager) *Stores
```

## Error & Boundary Semantics

- All 6 new stores enforce fail-closed `s.company(ctx)` (`tenant.ErrMissingTenant`) on every exported method.
- `NewStores` panics on `nil` `pool` or `nil` `tx` (fail-fast initialization assertion).
- Missing single-row lookups (`Find`, `FindEvent`, `FindByKey`) return `(nil, nil)`.
- `SuperAgentStateStore.Save` maps empty `PlanJSON` to SQL `NULL` and PG `22P02` invalid JSON to `apperror.CodeInvalidArgument`.
- `InboxEventStore.InsertIfAbsent` uses `ON CONFLICT (company_id, id) DO NOTHING` returning `(RowsAffected()==1, nil)` (never errors on duplicate).
- `InboxEventStore.DeleteBefore` uses `utcExact(cutoff)` and returns exact deleted row count.
- `NoticeStore.Save` uses `ON CONFLICT (company_id, owner, notice_key) DO UPDATE` preserving original `id` and `created_at`; `NoticeStore.List` filters `kind <> 'TRACK'`.
