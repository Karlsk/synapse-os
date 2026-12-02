# Data Model & Runtime Storage Layout: SA-11

SA-11 introduces **zero PostgreSQL tables or SQL migrations**. All state is ephemeral in-memory or tenant-isolated local filesystem storage:

## 1. Ephemeral OS Mount Files (`LocalLauncher`)

- **Path**: `os.TempDir()` + `<Prefix>*<Suffix>` (via `os.CreateTemp("", mf.Prefix+"*"+mf.Suffix)`)
- **Permissions**: Enforced `0o600` (owner read/write only)
- **Lifecycle**:
  - Created before `cmd.Start()`;
  - Rolled back immediately if any subsequent mount file, pipe setup, or `cmd.Start()` fails;
  - Removed idempotently via `ProcessHandle.Close()` (`sync.Once`).
- **Tenant Isolation**: Per-process unique temp files; never written inside shared agent workspaces.

## 2. In-Memory Runner Registry (`runner.Registry`)

- **Structure**:
  - `mu sync.RWMutex`
  - `runners map[model.AgentType]spi.AgentRunner`
  - `order []model.AgentType` (preserves deterministic registration sequence for `Capabilities()`)
- **Invariants**:
  - Rejects `nil` runner or empty `AgentType` (`apperror.InvalidArg`);
  - Rejects duplicate `AgentType` (`apperror.Conflict`);
  - `Capabilities()` returns a fresh slice copy under `RLock`.

## 3. CLI Session Pointer File (`runner.JSONLineRunner`)

- **Path**: `<workspaceDir>/.superagent/<cli>-session-<sessionId>` (validated via `tenant.SafeJoin`)
- **Permissions**: Directory `0o700`, file `0o600`
- **Lifecycle**: Written whenever the stream parser emits `model.EventSystem` with non-empty payload; read on non-first turns (`!req.IsFirstTurn()`) to pass `resumeID` to `adapter.BuildProcessSpec`.

## 4. Multimodal Image Attachment Store (`runner.ImageAttachmentStore`)

- **Path**: `<root>/<companyId>/<ownerId>/<messageId>/<index>.<ext>`
  - `<root>/<companyId>` resolved via `tenant.Path(ctx, s.root)` (Fail-Closed on missing/invalid tenant)
  - `<ownerId>` and `<messageId>` strictly validated against `^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`
  - `<index>` is 0-based upload ordinal (`0`..`4`)
  - `<ext>` derived strictly from sniffed magic bytes: `png` (`image/png`), `jpg` (`image/jpeg`), `gif` (`image/gif`), `webp` (`image/webp`)
- **Permissions**: Directories `0o750`, committed image files `0o640`
- **Atomicity**: All uploads pre-validated before any directory/file write; each image written to `<index>.<ext>.<rand>.tmp` in the target directory, `Chmod(0o640)`, then `os.Rename` to `<index>.<ext>`.
- **Cleanup**:
  - `DeleteMessage(ctx, ownerID, messageID)` removes `<root>/<companyId>/<ownerId>/<messageId>`;
  - `CleanupTempFiles(ctx, maxAge)` walks `<root>/<companyId>` and removes regular `*.tmp` files whose `ModTime` is older than `time.Now().Add(-maxAge)`.
