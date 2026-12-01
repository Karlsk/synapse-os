# Research & Technical Decisions: SA-08 PG17 Storage (Assets & Cost/Usage/Timing)

## Decision 1: Reuse `SA-07` `baseStore` and L0 `internal/infra/db` Primitives
- **Decision**: All 9 new stores embed `baseStore` (`internal/storage/postgres/helpers.go`) and delegate querier resolution to `db.QuerierFromCtx(ctx, s.pool)`, tenant extraction to `s.company(ctx)` (`tenant.Require`), timestamp truncation to `utc`/`utcPtr`, list encoding to `joinCSV`/`splitCSV`/`joinLines`/`splitLines`, and PG error translation to `db.MapError`.
- **Rationale**: Ensures 100% uniform transaction participation (`TxManager.WithinTx`), consistent fail-closed behavior, automatic coverage by `guard_test.go` (`TestStoreMethodTenantGuard`), and zero duplication with `SA-07`.
- **Alternatives considered**: Passing `pgxpool.Pool` directly without `baseStore` — rejected because it bypasses transaction context propagation and breaks `guard_test.go` conventions.

## Decision 2: `WorkFileStore.ListFor` Empty-Owner Semantics (Approved Option A)
- **Decision**: Use `AND (($2 <> '' AND owner = $2) OR agent_id = ANY($3::text[]))` and short-circuit `if owner == "" && len(agentIDs) == 0 { return []model.WorkFile{}, nil }` after `s.company(ctx)`.
- **Rationale**: In Java (`WorkFileStore.java:L20-L21`, `FileService.java:L288,L439,L600,L617`), callers pass `owner = null` to list only `agentIDs`' files; SQL `owner = NULL` evaluates to `UNKNOWN` (false). In Go, `owner` is `string`, so callers pass `""`. Guarding `$2 <> ''` prevents accidental matches against any `owner = ''` rows while staying 100% equivalent when `owner != ""`.
- **Alternatives considered**: Literal `owner = $2 OR agent_id = ANY($3::text[])` — rejected by user (Option B) due to potential empty-owner leak.

## Decision 3: `ProjectItemStore.Unassign` and `ProjectOf`
- **Decision**: `Unassign` executes `DELETE FROM project_item WHERE company_id = $1 AND kind = $2 AND item_id = $3`; `ProjectOf` returns `("", false, nil)` for both `pgx.ErrNoRows` and empty `project_id` string.
- **Rationale**: PG17 supports transactional `DELETE` directly without needing ClickHouse empty-string tombstones (`AbstractJdbcProjectItemStore.java:L15,L39`). Treating empty `project_id` as absent in `ProjectOf` preserves defensive parity if `Assign(..., "")` is ever called.
- **Alternatives considered**: Writing `project_id = ''` tombstone rows — rejected because ClickHouse is forbidden in V1 and `spec_08 §4.4 #2` explicitly freezes `DELETE`.

## Decision 4: `NUMERIC(16,6)` Encoding for `*decimal.Decimal` in `UsageStore`
- **Decision**: Bind `*decimal.Decimal` via nullable formatted string `d.StringFixed(6)` on `INSERT` and scan `cost_usd::text, cli_cost_usd::text` into `*string` → `decimal.NewFromString` on `SELECT`.
- **Rationale**: Directly aligns with `spec_08 §5.3`, avoids `pgtype.Numeric` float conversion pitfalls, preserves exact 6-decimal-place precision (`0.000123`), and handles SQL `NULL` cleanly for unpriced models without adding any new driver adapter dependency.
- **Alternatives considered**: `pgx-shopspring-decimal` third-party codec — rejected to maintain zero extra dependencies outside `AGENTS.md §2.1`.

## Decision 5: `TurnTimingStore` PG17 `JSONB` Tool Latency Encoding
- **Decision**: Normalize `nil` `t.Tools` to `[]model.ToolTime{}` before `json.Marshal` so `tools` column is always a valid JSON array `'[]'`; on read, `json.Unmarshal` JSONB bytes into `[]model.ToolTime` and return a wrapped error if JSON is malformed.
- **Rationale**: Eliminates tab/newline corruption from Java's `\t`/`\n` encoding (`AbstractJdbcTurnTimingStore.java:L32-L34`) and guarantees lossless round-trip for CJK, tabs, newlines, and quotes (`spec_08 §5.4`).
- **Alternatives considered**: Storing `TEXT` tab-separated lines — rejected per `spec_08 §1 & §3.1`.
