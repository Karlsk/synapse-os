# Frozen Contract: `internal/storage/postgres` (SA-08)

Aligned verbatim with `docs/SuperAgent-Go/DDD/L1/spec_08_pg_storage_assets_cost.md` §4 (including approved Option A Java parity erratum for `WorkFileStore.ListFor`).

## Exported Constructors (`package postgres`)

```go
func NewProjectStore(pool *pgxpool.Pool) store.ProjectStore
func NewProjectItemStore(pool *pgxpool.Pool) store.ProjectItemStore
func NewWorkFileStore(pool *pgxpool.Pool) store.WorkFileStore
func NewFileFolderStore(pool *pgxpool.Pool) store.FileFolderStore
func NewSkillStore(pool *pgxpool.Pool) store.SkillStore
func NewSkillDeletionStore(pool *pgxpool.Pool) store.SkillDeletionStore
func NewTaskModelChoiceStore(pool *pgxpool.Pool) store.TaskModelChoiceStore
func NewUsageStore(pool *pgxpool.Pool) store.UsageStore
func NewTurnTimingStore(pool *pgxpool.Pool) store.TurnTimingStore
```

## Compile-Time Interface Assertions

```go
var (
	_ store.ProjectStore         = (*projectStore)(nil)
	_ store.ProjectItemStore     = (*projectItemStore)(nil)
	_ store.WorkFileStore        = (*workFileStore)(nil)
	_ store.FileFolderStore      = (*fileFolderStore)(nil)
	_ store.SkillStore           = (*skillStore)(nil)
	_ store.SkillDeletionStore   = (*skillDeletionStore)(nil)
	_ store.TaskModelChoiceStore = (*taskModelChoiceStore)(nil)
	_ store.UsageStore           = (*usageStore)(nil)
	_ store.TurnTimingStore      = (*turnTimingStore)(nil)
)
```

## Error & Boundary Semantics

- All 9 stores call `s.company(ctx)` (`tenant.Require(ctx)`) on every exported method before any DB access or empty-slice short-circuit; missing tenant returns `tenant.ErrMissingTenant`.
- Missing single-row lookups (`ProjectStore.Find`, `ProjectItemStore.ProjectOf`, `WorkFileStore.Find`, `FileFolderStore.Find`, `SkillStore.Find`, `SkillStore.Binding`, `SkillDeletionStore.Find`) return `(nil, nil)` or zero-value `(_, false, nil)`.
- `TaskModelChoiceStore.Save` duplicate `(company_id, task_id, seq)` maps PG `23505` via `db.MapError` to `apperror.CodeConflict`.
- `WorkFileStore.ListFor(ctx, owner, agentIDs)` enforces `deleted = FALSE AND (($2 <> '' AND owner = $2) OR agent_id = ANY($3::text[])) ORDER BY updated_at DESC` (short-circuiting to `[]model.WorkFile{}, nil` after `s.company(ctx)` when `owner == "" && len(agentIDs) == 0`).
- `WorkFileStore.Untagged(ctx, limit)` clamps `limit < 1` to `1`.
- `WorkFileStore.Link` uses atomic `ON CONFLICT (company_id, file_id, message_id) DO NOTHING`.
- `SkillStore.Binding` distinguishes missing row `(nil, false, nil)` from explicit empty string row `([]string{}, true, nil)`.
- `TurnTimingStore.Save` normalizes `nil` `Tools` to `[]` JSONB; marshal/unmarshal errors return wrapped errors (never silently dropped).
