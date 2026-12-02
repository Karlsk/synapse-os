# Feature Specification: SA-11 Runtime Launcher & Runner Framework

**Feature Branch**: `011-sa11-runtime-launcher-runner-framework`  
**Created**: 2026-12-02  
**Status**: Draft  
**Input**: `docs/SuperAgent-Go/DDD/L1/spec_11_runtime_launcher_runner_framework.md` — SA-11（spec 11）Runtime Launcher & Runner Framework：进程启动器、大行管道、Runner 注册表与图片附件存储。

## User Scenarios & Testing *(mandatory)*

### User Story 1 - Isolated Subprocess Launching & Process-Group Teardown (Priority: P1)

Runtime adapters (Claude Code, Codex, STDIO MCP servers, and future CLI plugins) need a safe, uniform way to start external command-line tools with secret-bearing temporary configuration files, clean up all spawned child and grandchild processes deterministically on timeout or user cancellation, and stream large single-line structured outputs and diagnostic stderr without truncation or pipe deadlocks.

**Why this priority**: Every CLI runtime adapter (`SA-12`, `SA-13`) and STDIO MCP transport (`SA-14`) depends on this execution foundation; leaked grandchild processes, truncated large outputs, or exposed temporary credential files directly cause production outages and security incidents.

**Independent Test**: Can be fully tested by launching a real local subprocess that spawns a long-lived grandchild process, mounts restricted temporary files referenced via argument placeholders, emits multi-megabyte single-line stdout and noisy stderr, and verifying process-group teardown, file permissions/cleanup, full line delivery, and rolling diagnostic capture.

**Acceptance Scenarios**:

1. **Given** a launch specification with mounted temporary configuration files and `${mount:<Key>}` argument placeholders, **When** a process is started, **Then** every mounted file is created with owner-only read/write permissions (`0600`), argument placeholders resolve to the mounted paths, and all temporary files are removed idempotently upon close or immediately rolled back if startup fails.
2. **Given** a running subprocess that spawns grandchild processes in its process group, **When** the caller cancels the turn context or invokes forced termination, **Then** the entire process group (child and all descendants) is terminated with zero orphan processes remaining.
3. **Given** a running subprocess, **When** graceful termination is requested with a grace window, **Then** stdin is closed and a termination signal is sent to the entire process group; if the process exits within the grace window termination succeeds cleanly, otherwise a forced kill is issued to the entire process group after the grace window expires.
4. **Given** a subprocess emitting a single structured output line up to 16 MiB (e.g., 4 MiB JSON frame) and continuous stderr exceeding 2 KiB including noisy runtime warnings, **When** output is scanned and stderr is drained concurrently, **Then** the 4 MiB line is read intact without truncation or buffer errors, stderr never blocks the child, noise lines are filtered from the diagnostic tail, and only the trailing 2 KiB of relevant stderr is retained while redacted debug logs are emitted.

---

### User Story 2 - Pluggable Runner Registry & Reusable NDJSON CLI Runner Framework (Priority: P1)

Downstream chat, task, and automation services need a single thread-safe registry to look up execution engines by type and inspect declared capabilities without hardcoding adapters, while current and future NDJSON CLI adapters need a reusable execution template, standardized five-dimensional token billing utilities, and corporate-aware executable path and environment resolution.

**Why this priority**: Establishes the pluggable engine backbone required for V1 dual-GA runtimes (Claude Code and Codex) and zero-touch incremental CLI plugins without modifying upstream business domains.

**Independent Test**: Can be independently tested by registering mock runners concurrently, running a stub NDJSON adapter through the template runner with a fake process launcher across first-turn, resume, credential-missing, timeout, non-zero exit, and logged-token scenarios, and verifying executable discovery and corporate network environment construction.

**Acceptance Scenarios**:

1. **Given** an empty runner registry, **When** adapters are registered and queried concurrently, **Then** duplicate or invalid registrations are rejected with explicit conflict/invalid-argument errors, lookups return the exact registered adapter, and capability listings preserve deterministic registration order under concurrent access.
2. **Given** an NDJSON CLI adapter wrapped by the template runner, **When** a turn starts without configured credentials, **Then** no subprocess is started and a clear localized error event instructing the user to configure the API key is emitted.
3. **Given** a valid first turn and subsequent follow-up turn for a session, **When** the adapter emits a system event carrying its external session identifier, **Then** the template runner persists that identifier under the workspace session directory with restricted permissions (`0600`), supplies it automatically on the follow-up turn, forwards parsed events in strict monotonic sequence order, filters noisy stderr warnings on non-zero exit, handles timeouts cleanly, and emits a final token-usage event combining parsed and logged token counts while omitting zero-usage entries.
4. **Given** a configured private Node directory and corporate network settings (HTTP/HTTPS proxy, no-proxy, custom CA bundle, private npm registry), **When** resolving CLI executables and building child environments, **Then** the private Node bin directory takes precedence over host `PATH` and fallback bin directories, stripped host variables are removed, corporate network variables are injected, and caller-provided explicit environment overrides take highest precedence.

---

### User Story 3 - Tenant-Isolated Multimodal Image Attachment Storage (Priority: P2)

Employees attaching images to chat or task messages need reliable, tenant-isolated local attachment storage kept separate from agent workspaces, enforcing strict format sniffing, size/count caps, and path-traversal defenses so agents cannot tamper with attachments and browsers cannot execute disguised scripts.

**Why this priority**: Required by multimodal chat and task workflows (`SA-12`, `SA-13`, `SA-28`, `SA-30`) and L5 attachment serving (`SA-38`), while remaining independently testable from process launching and runner orchestration.

**Independent Test**: Can be independently tested by saving, listing, reading, URL-formatting, deleting, and cleaning up temporary image attachments across two separate tenants with valid PNG/JPEG/GIF/WebP payloads, spoofed media types, rejected formats (SVG/HTML), oversized payloads, >5 images, and path-traversal identifiers.

**Acceptance Scenarios**:

1. **Given** an authenticated tenant context and up to 5 valid Base64-encoded PNG, JPEG, GIF, or WebP images (each ≤ 5 MiB), **When** saved for a valid UUID owner and message, **Then** files are validated atomically before any write (ignoring client-declared media types in favor of magic-byte sniffing), written atomically under the tenant-isolated attachment root, listed in upload index order, readable with verified media type, and mapped to canonical image download URLs.
2. **Given** invalid inputs (missing tenant context, non-UUID or path-traversal owner/message ID, >5 images, invalid Base64, image > 5 MiB, or disguised SVG/HTML payload), **When** saving or reading attachments, **Then** missing tenant context fails closed, invalid saves reject with exact validation errors without creating partial files, invalid lists return empty, and out-of-bounds/invalid/cross-tenant reads fail with not-found errors.
3. **Given** stored message attachments or stale crashed `*.tmp` files, **When** deleting a message's attachments or running temporary file cleanup with a max-age threshold, **Then** the message directory is completely removed and expired temporary files under the tenant directory are cleaned up accurately without touching committed images.

---

### Edge Cases

- What happens when `Start` is invoked with an already-canceled context? No temporary mount files are created, no subprocess is launched, and the context error is returned immediately.
- What happens when temporary file creation succeeds for the first mount file but fails for the second mount file or `cmd.Start()` fails? All previously created temporary files for that call are immediately deleted before returning the error.
- What happens when `Wait()` or `Close()` is called multiple times concurrently on a process handle, or `Kill()`/`Terminate()` is called after the process has already exited? Both `Wait()` and `Close()` are idempotent and race-free; post-exit signals are suppressed so recycled OS PIDs are never signaled.
- What happens when a subprocess merges or discards stderr (leaving `Stderr()` nil)? The stderr drainer handles nil readers safely without panicking.
- What happens when a subprocess emits a single stdout line larger than 16 MiB? The runner detects the buffer-limit error, kills the process group, and emits a clear error event reporting the 16 MiB buffer limit.
- What happens when `FromTotalInput` receives `cacheRead + cacheWrite > totalInput`? Uncached input tokens clamp cleanly to `0` (never negative).
- What happens when all reported token usage entries have zero billed tokens (`input + cacheRead + cacheWrite + output == 0`)? No `TOKENS` event is emitted at all.
- What happens when a client uploads 2 valid images followed by 1 invalid image (e.g., SVG)? Atomic pre-validation fails before touching disk so zero files are written for that message.

## Requirements *(mandatory)*

### Functional Requirements

- **FR-001**: The execution launcher MUST implement the `ProcessLauncher` SPI in local mode (`"local"`), rejecting pre-canceled contexts without side effects, mounting temporary files with enforced `0600` permissions, resolving `${mount:<Key>}` argument placeholders, launching commands directly without invoking shell wrappers (`sh -c` / `cmd /c`), and rolling back temporary files on startup failure.
- **FR-002**: On Unix platforms, launched subprocesses MUST execute in their own process group (`Setpgid: true`), and both graceful termination (`Terminate(grace)`: close stdin → `SIGTERM` to `-pgid` → wait up to `grace` → `SIGKILL` to `-pgid`) and forced termination (`Kill()` / context cancellation) MUST target the entire process group to prevent orphan descendants; Windows builds MUST provide a clean compilation fallback.
- **FR-003**: Process handles MUST support idempotent, race-free `Wait()` and `Close()`, suppress signaling once exited, support `MergeStderr` and `DiscardStderr` options, and clean up all mounted temporary files on `Close()`.
- **FR-004**: Stream utilities MUST provide a configurable line scanner defaulting to 64 KiB initial buffer and 16 MiB maximum line length, a concurrency-safe fixed-capacity rolling stderr tail buffer defaulting to 2048 bytes, and a stderr drain helper that continuously consumes stderr, emits redacted debug logs when a logger is supplied, and excludes configured noise substrings from the retained tail.
- **FR-005**: The runner registry MUST support thread-safe `Register`, `Get`, and registration-ordered `Capabilities` queries, rejecting nil or empty-type registrations with invalid-argument errors and duplicate engine types with conflict errors.
- **FR-006**: The generic NDJSON CLI runner (`JSONLineRunner`) MUST wrap a `JSONLineAdapter` and `ProcessLauncher` to provide: precondition enforcement (including default missing-credential localized error), workspace session-ID persistence (`<workspaceDir>/.superagent/<cli>-session-<sessionId>`, dir `0700`, file `0600`), optional `LoggedTokensHook` before/after token collection, stdin payload delivery, concurrent stderr draining with Node warning suppression (`NODE_TLS_REJECT_UNAUTHORIZED`, `--trace-warnings`), 16 MiB line scanning, monotonic event sequencing, timeout and non-zero exit error reporting, and deferred token emission.
- **FR-007**: Shared runner utilities MUST provide `CanWrite`, `BuildPromptWithMemory`, `ModelOrDefault`, `NewEvent`, `EmitTokens` (suppressing zero-usage entries), `ParseTokens`, `FromTotalInput` (non-negative uncached input calculation), and `WithModel` (populating blank model names with fallback or `"default"`).
- **FR-008**: Executable path resolution (`CliPaths`) MUST implement `launcher.PathResolver` without introducing a cyclic dependency between `launcher` and `runner`, searching `<nodeRoot>/current/bin`, host `PATH`, and standard extra bin directories in order-preserving deduplicated sequence, applying platform-appropriate executable lookup rules, and building child environments by stripping specified keys, setting merged `PATH`, applying corporate proxy/CA/npm settings (including `config.NetworkRuntime`), and letting explicit per-call `extra` variables win.
- **FR-009**: Multimodal image attachment storage (`ImageAttachmentStore`) MUST enforce Fail-Closed tenant isolation via `tenant.Path(ctx, root)`, enforce strict 36-character UUID validation on `ownerID` and `messageID`, validate all uploads atomically prior to writing (max 5 images, standard Base64, max 5 MiB per image, magic-byte sniffing restricted to PNG/JPEG/GIF/WebP while ignoring client-declared media types), write atomically via temp file + rename (`0750` dirs, `0640` files), and support `List`, `Read` (404 not-found with exact message), `URLs`, `DeleteMessage`, and `CleanupTempFiles`.
- **FR-010**: All packages MUST strictly adhere to L0–L6 unidirectional layering and L1 same-layer isolation (`internal/runtime/launcher` isolated from `internal/runtime/runner`, zero imports of `internal/storage`, L2–L5 packages, `pgx`/`goose`, raw `http.Client`, or any Redis driver; `os/exec` confined exclusively to `internal/runtime/launcher`).

### Key Entities

- **ProcessSpec & ProcessHandle**: Launched subprocess description (command, args, workdir, env/strip lists, mounted temp files, stderr mode) and lifecycle handle (stdio streams, wait, graceful terminate, kill, close).
- **RollingTail & DrainOptions**: Bounded diagnostic stderr buffer and noise-filtering/redacted-logging configuration.
- **RunnerRegistry & JSONLineAdapter**: Pluggable registry mapping `AgentType` to `AgentRunner` implementations and extension contract for NDJSON CLI engines.
- **CliPaths & NetworkOptions**: Private-Node-first executable locator and corporate network environment assembler.
- **ImageAttachmentStore & StoredImage**: Tenant-partitioned local disk store for validated raster image attachments and read-back payload with verified MIME type.

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: Canceling or terminating a launched subprocess kills 100% of spawned child and grandchild processes within the configured grace/kill window with zero orphan PIDs remaining (`ESRCH`).
- **SC-002**: Single-line structured outputs up to 4 MiB (within the 16 MiB cap) stream intact with zero truncation errors, and stderr bursts exceeding 2048 bytes never deadlock and retain strictly ≤ 2048 trailing bytes excluding ignored warnings.
- **SC-003**: All 9 verification test groups specified in `spec_11` §8 pass cleanly under Go's race detector (`go test -race ./...`) with zero data races and ≥ 80% statement coverage in both `internal/runtime/launcher` and `internal/runtime/runner`.
- **SC-004**: Static architecture guards (`internal/arch_test.go`), `gofmt`, `go vet`, and `go build` pass with zero warnings or boundary violations, and all prior L0/L1 packages (`SA-01`–`SA-10`) remain 100% green.

## Assumptions

- **Prerequisites Ready**: `SA-01` (`internal/core/apperror`, `internal/infra/config`, `internal/infra/obs`, `internal/infra/lifecycle`), `SA-04` (`internal/core/tenant`, `internal/arch_test.go`), and `SA-06` (`internal/core/model`, `internal/core/spi`) are merged on `main` and verified green.
- **Out of Scope (Deferred to Later Specs)**: `ClaudeRunner` / `ClaudeWarmPool` (`SA-12`), `CodexRunner` (`SA-13`), `ModelGateway` / `McpGrants` / `McpClient` (`SA-14`), and HTTP attachment download routes (`SA-38`).
- **Storage & Infra Boundary**: Zero PostgreSQL tables or migrations and zero Redis dependencies are introduced in `SA-11`; event persistence and token billing records are handled by upstream L3 consumers via `spi.EventSink`.
- **Platform Testing**: Unix process-group (`Setpgid` / `-pgid`) tests execute natively on macOS/Linux development and CI hosts; `proc_windows.go` is verified via build constraints and cross-compilation check (`GOOS=windows go build ./internal/runtime/launcher/...`).
