# Research & Technical Decisions: SA-10 PG17 Storage Closure

## Decision 1: `InboxEventStore.DeleteBefore` Uses `utcExact(cutoff)`
- **Decision**: Pass `utcExact(cutoff)` rather than `utc(cutoff)` to `DELETE FROM inbox_event WHERE company_id = $1 AND received_at < $2`.
- **Rationale**: `utc(time.Time{})` defaults zero times to `time.Now()`, which would catastrophically delete all live inbox events if a caller passes a zero cutoff. `utcExact` preserves zero times cleanly (aligned with `d19a9d9`).

## Decision 2: `SuperAgentStateStore.Save` Empty `PlanJSON` -> SQL `NULL`
- **Decision**: Trim whitespace from `s.PlanJSON` and pass `nullableJSONB` (`nil` when empty, `string(trimmed)` cast to `::jsonb` when non-empty).
- **Rationale**: Matches `spec_10 §4.3 & §4.4 #1`: empty `PlanJSON` persists as SQL `NULL`, valid JSON persists as `JSONB`, and invalid JSON triggers PG `22P02` mapped by `db.MapError` to `apperror.CodeInvalidArgument`.

## Decision 3: `NoticeStore.Save` Upsert on Logical Unique Key `(company_id, owner, notice_key)`
- **Decision**: Use `ON CONFLICT (company_id, owner, notice_key) DO UPDATE SET kind=..., state=..., title=..., body=..., actor=..., link_type=..., link_id=..., updated_at=...` preserving original `id` and `created_at`.
- **Rationale**: Eliminates concurrent `23505` races on `uq_notice_owner_key` when events re-fire with a newly generated notice UUID (`spec_10 §4.3 & §5.1`).

## Decision 4: Terminal Conservation Lock in `guard_test.go`
- **Decision**: Upgrade `TestMigrationTenantScopeGuard` from `>= 10` to exact `len(seenTables) == 47` (`globalCount == 2`, `tenantTables == 45`) and `TestStoreMethodTenantGuard` to exact `38` distinct store receiver structs (`2` global + `36` tenant), plus add `TestStoresStructReflectionGuard` asserting `Stores` has 39 exported fields (`Tx` + 38 store interfaces).
- **Rationale**: Mechanically prevents any future drift between migrations, Store implementations, and `NewStores` wiring (`spec_10 §5.3 & §8 #1`).
