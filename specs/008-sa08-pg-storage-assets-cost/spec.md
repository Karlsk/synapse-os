# Feature Specification: SA-08 L1 PG17 Storage (Part 2) — Assets & Cost/Usage/Timing

**Feature Branch**: `008-sa08-pg-storage-assets-cost`

**Created**: 2026-12-02

**Status**: Approved (Option A Java parity confirmed for `WorkFileStore.ListFor`)

**Input**: `docs/SuperAgent-Go/DDD/L1/spec_08_pg_storage_assets_cost.md` (SA-08)

## User Scenarios & Testing *(mandatory)*

### User Story 1 - Tenant-Partitioned Assets & Cost Schema Evolution (Priority: P1)

As an enterprise platform operator running a single-database commercial deployment, I need a forward-only schema migration for 13 enterprise asset and cost/usage/timing tables with strict tenant partitioning, zero physical foreign keys, fixed-point billing precision, and structured tool timing storage so that every company's projects, files, folders, skills, routing audits, token bills, and turn timings evolve safely and stay completely isolated.

**Why this priority**: All 9 storage implementations depend on these 13 tables existing and passing static/runtime tenant isolation guards.

**Independent Test**: Run migration static guards (zero `DROP TABLE` in Up, zero foreign keys, `company_id VARCHAR(64) NOT NULL` leading every PK/index) and execute `Up -> Down -> Up` on an isolated temporary schema.

**Acceptance Scenarios**:

1. **Given** a fresh schema migrated through `00001`–`00002`, **When** `00003_assets_cost.sql` is applied, **Then** all 13 tenant tables and their tenant-prefixed indexes are created cleanly and can cleanly roll back and re-apply (`Up -> Down -> Up`).
2. **Given** static migration analysis runs across all embedded migrations, **When** `00003_assets_cost.sql` is scanned, **Then** zero `DROP TABLE` statements appear in the Up section, zero physical foreign keys exist, and 100% of the 13 tables declare `company_id VARCHAR(64) NOT NULL` as the first column of every primary key and index.

---

### User Story 2 - Enterprise Knowledge Assets Persistence (Priority: P1)

As downstream L2 asset services (`files`, `project`, `skills`), I need reliable, tenant-isolated persistence for projects, memberships, item assignments, work files with concurrent message provenance links, personal virtual folders/placements, reusable skills with three-state bindings, and skill deletion confirmation cards so employee knowledge assets never race, leak across companies, or lose auditability.

**Why this priority**: Core enterprise collaboration features (shared projects, file gallery, folder organization, and agent/task skill bindings) require these 6 asset stores.

**Independent Test**: Exercise all 6 asset stores in isolated schemas verifying CRUD, soft-delete filtering, concurrent provenance linking, empty-owner agent-only file filtering, three-state skill binding semantics, fail-closed missing-tenant rejection, and cross-tenant isolation.

**Acceptance Scenarios**:

1. **Given** active and deactivated project members and items moved between projects, **When** querying `Members`, `ProjectsOf`, `ProjectOf`, `Items`, and calling `Unassign`, **Then** only active memberships appear, item re-assignment overwrites atomically, and `Unassign` removes the assignment cleanly.
2. **Given** 16 concurrent callers recording the same `(fileID, messageID)` provenance link, **When** all complete, **Then** zero conflicts occur, exactly one link row persists preserving the first timestamp, and `Messages` returns linked replies ordered oldest-first (with empty input returning an empty map).
3. **Given** live and soft-deleted work files across owners and agents (including rows with empty `owner`), **When** calling `ListFor(ctx, owner, agentIDs)`, **Then** soft-deleted files are excluded, non-empty `owner` matches owner or listed agents newest-first, empty `owner` matches **only** `agentIDs` without leaking empty-owner rows, and `Untagged`/`CountByStorage` exclude soft-deleted rows.
4. **Given** personal virtual folders and file placements, **When** a folder is soft-deleted, **Then** `Find`, `List`, and `Owners` exclude it; moving a file to a folder or back to root (`""`) via `Place` overwrites idempotently per `(owner, fileID)`.
5. **Given** skills and agent/task bindings, **When** querying `Binding` before any bind, after binding an empty list `[]`, and after binding `["s2", "s1"]`, **Then** the store distinctly returns `(nil, false)`, `([]string{}, true)`, and `([]string{"s2", "s1"}, true)` preserving exact order, while `SkillDeletionStore.ForAgent` returns cards newest-first.

---

### User Story 3 - Immutable Cost Routing Audit, Fixed-Point Token Billing & Turn Timings (Priority: P2)

As downstream L3 cost routing and analytics services, I need append-only model routing audit records, exact fixed-point 6-decimal-place token usage billing queries over half-open time windows, and lossless structured turn timing records so enterprise cost attribution and latency diagnostics remain mathematically exact and resilient to special characters.

**Why this priority**: Powers commercial token accounting, model routing explainability, and latency observability without requiring a separate analytics database.

**Independent Test**: Exercise all 3 cost/analytics stores verifying sequence ordering and duplicate-key conflict detection, exact 6-decimal billing round-trips (including `nil` unpriced entries) over `[from, to)` windows, lossless round-trip of tool names containing CJK/tabs/newlines/quotes, empty-session short-circuiting, fail-closed tenant checks, and cross-tenant isolation.

**Acceptance Scenarios**:

1. **Given** routing choices inserted out of sequence (`seq=2`, `seq=1`, `seq=3`), **When** calling `TaskModelChoiceStore.List`, **Then** entries return strictly ordered by `seq ASC`, and inserting a duplicate `(taskID, seq)` in the same company returns a conflict error.
2. **Given** token usage rows with exact fractional costs (`0.000123`) and `nil` (unpriced) costs at boundary timestamps `from` and `to`, **When** querying `Between(ctx, userID, from, to)`, **Then** `at == from` is included, `at == to` is excluded, `userID == ""` returns all company users while non-empty `userID` filters to that employee, and decimal values round-trip with exact 6-decimal precision.
3. **Given** turn timing records with `Tools == nil` and with tool names containing Chinese characters, tabs, newlines, and double quotes, **When** saving and retrieving via `ForSessions`, **Then** `nil` tools persist as an empty list, special characters round-trip losslessly, and `ForSessions(ctx, nil)` returns an empty list after still validating tenant context.

---

### Edge Cases

- Missing tenant context (`context.Background()`) on any exported method of all 9 stores MUST fail closed with `tenant.ErrMissingTenant` — including short-circuit empty-slice paths (`WorkFileStore.Messages(nil)`, `WorkFileStore.ListFor(ctx, "", nil)`, `TurnTimingStore.ForSessions(nil)`).
- Same IDs written under two different companies (`acme` vs `beta`) MUST never collide or expose rows across tenants.
- `WorkFileStore.Untagged(limit)` with `limit < 1` MUST clamp `limit` to `1`.
- `WorkFileStore.ListFor(ctx, "", []string{"a1"})` MUST NOT match rows whose `owner == ""` unless their `agent_id` is in `agentIDs`; `ListFor(ctx, "", nil)` MUST return an empty slice after validating tenant context.
- Single-row lookups (`Find`, `ProjectOf`, `Binding`) on missing rows MUST return `(nil, nil)` or zero-value `(_, false, nil)` rather than an error.
- `TurnTimingStore.Save` / `ForSessions` encountering malformed JSON payloads MUST return a wrapped error rather than silently dropping tool timings.
- All timestamps MUST normalize to UTC millisecond precision (`TIMESTAMPTZ`).

## Requirements *(mandatory)*

### Functional Requirements

- **FR-001**: System MUST provide a forward-only schema migration (`00003_assets_cost.sql`) defining 13 tenant-isolated tables (`project`, `project_member`, `project_item`, `work_file`, `work_file_ref`, `file_folder`, `file_placement`, `skill`, `skill_binding`, `skill_deletion`, `task_model_choice`, `token_usage`, `turn_timing`) with `company_id VARCHAR(64) NOT NULL` leading every primary key and index, zero physical foreign keys, and zero `DROP TABLE` in the Up section.
- **FR-002**: System MUST implement `ProjectStore` supporting idempotent project/member upserts, `updated_at DESC` project listing, `active=TRUE` member listing (`created_at ASC`), and active project IDs per user.
- **FR-003**: System MUST implement `ProjectItemStore` supporting idempotent item-to-project assignment (`Assign`), clean row removal (`Unassign`), single-item lookup (`ProjectOf`), and `updated_at DESC` item listing (`Items`).
- **FR-004**: System MUST implement `WorkFileStore` supporting file upsert (`Save`), lookup including soft-deleted rows (`Find`), live visibility query (`ListFor` with empty-owner agent-only Java parity), oldest-first untagged queue with `limit < 1` clamping (`Untagged`), race-free atomic provenance linking (`Link`), oldest-first provenance lookup with empty-input short-circuit (`Messages`), and live storage aggregation (`CountByStorage`).
- **FR-005**: System MUST implement `FileFolderStore` supporting folder upsert (`Save`), soft-delete-filtered `Find`/`List` (`name ASC`)/`Owners`, and per-owner idempotent file placement (`Placements`/`Place`).
- **FR-006**: System MUST implement `SkillStore` supporting `name ASC` full listing (`List`), `Find`, upsert preserving `created_by`/`created_at` (`Save`), ordered binding upsert (`Bind`), and strict three-state `Binding` retrieval (absent vs explicit empty vs ordered list).
- **FR-007**: System MUST implement `SkillDeletionStore` supporting confirmation card upsert (`Save`), `Find`, and `created_at DESC` per-agent history (`ForAgent`).
- **FR-008**: System MUST implement `TaskModelChoiceStore` supporting immutable append (`Save` mapping duplicate `(company_id, task_id, seq)` to conflict) and `seq ASC` retrieval (`List`).
- **FR-009**: System MUST implement `UsageStore` supporting append (`Save`), `at ASC` per-task retrieval (`ForTask`), half-open `[from, to)` window queries with optional employee filtering (`Between`), and exact 6-decimal-place fixed-point currency round-trips (`NUMERIC(16,6)`).
- **FR-010**: System MUST implement `TurnTimingStore` supporting upsert (`Save` normalizing `nil` tools to `[]` JSON array), lossless structured JSONB tool latency persistence, and `started_at ASC` multi-session retrieval (`ForSessions` with empty-slice short-circuit after tenant check).
- **FR-011**: System MUST enforce fail-closed tenant isolation across all 9 stores, pass all static SQL/AST tenant guards and L0–L6 architecture boundary guards, and run all DB operations transparently inside active `TxManager` transactions.

### Key Entities

- **Project & ProjectMember**: Collaborative project workspace and active/inactive employee memberships scoped by `company_id`.
- **ProjectItem**: Exclusive mapping from a resource (`AGENT`/`TASK`/`FILE` + `item_id`) to at most one `project_id`.
- **WorkFile & WorkFileRef**: Indexed work files/links with newline-delimited tags, soft-delete flag, and idempotent `(file_id, message_id)` reply provenance references.
- **FileFolder & FilePlacement**: Per-employee soft-deletable virtual folder tree and per-`(owner, file_id)` placement mapping.
- **Skill, SkillBinding & SkillDeletion**: Reusable scoped instruction skills, ordered CSV bindings distinguishing absent vs empty, and interactive deletion confirmation cards.
- **TaskModelChoice**: Immutable per-`(task_id, seq)` audit record of model routing decisions.
- **UsageRecord**: Five-dimensional token usage and nullable fixed-point USD cost ledger (`token_usage`).
- **TurnTiming**: Per-message 7-stage latency breakdown and structured JSONB per-tool timing array.

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: 100% of static architecture, migration schema, and store tenant-guard checks pass with zero violations across all 23 cumulative tables (10 from `SA-07` + 13 from `SA-08`) and all 18 cumulative stores.
- **SC-002**: 100% of unit and live database integration tests (covering all 10 required test suites in `spec_08 §8` plus `SA-07` regressions) pass under `-race` with zero failures and package coverage `>= 80%`.
- **SC-003**: 16-way concurrent `WorkFileStore.Link` stress test completes with 0 errors and exactly 1 deduplicated provenance link row.
- **SC-004**: Migration `00003_assets_cost.sql` completes clean `Up -> Down -> Up` round-trip in an isolated test schema with zero residual objects or errors.

## Assumptions

- Prerequisites `SA-02` (`internal/infra/db`), `SA-05` (`internal/core/{model,store}` + `shopspring/decimal`), and `SA-07` (`internal/storage/postgres/{migrations.go,helpers.go,guard_test.go}`) are already implemented and green on `main`.
- Business logic (Local/S3 file I/O in `SA-21`, folder 3-level validation in `SA-22`, skill disk installation in `SA-23`, pricing/router logic in `SA-24`/`SA-25`) is explicitly out of scope for `SA-08`.
- Confirmed Java parity resolution (Option A): `WorkFileStore.ListFor` treats `owner == ""` identically to Java `owner == null` (lists only files matching `agentIDs`), avoiding accidental matches against rows with empty `owner`.
