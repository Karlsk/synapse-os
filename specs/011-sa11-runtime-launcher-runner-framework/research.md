# Phase 0 Research: SA-11 Runtime Launcher & Runner Framework

## 1. Java Reference Audit & Parity Verification

All mapped Java files in `/Users/gaorenjie/Documents/Coding/aiops-workspace/orgin/SuperAgent` were audited line-by-line against `docs/SuperAgent-Go/DDD/L1/spec_11_runtime_launcher_runner_framework.md` and existing Go contracts (`internal/core/model`, `internal/core/spi`, `internal/core/tenant`, `internal/infra/config`):

| Area | Java Reference | Verification Finding | Decision |
|---|---|---|---|
| Subprocess launching & cancellation | `ClaudeCliAgentRunner.java:114-121,204-222,430-460`, `ClaudeWarmSessions.java:362-379`, `Cancellation.java:11-35` | Go replaces `ProcessBuilder` + `Cancellation` with `spi.ProcessLauncher` + `context.Context` + Unix `Setpgid: true` `-pgid` signaling + enforced `0600` temp files. | Follow `spec_11` §4.1.1 & §5.1 verbatim; enforce `0o600` on all mounted temp files (even if caller leaves `Mode == 0` or passes wider bits) to satisfy `spi/runtime.go:20` and `spec_11` §9. |
| Large line scanning & stderr drain | `ClaudeCliAgentRunner.java:463-478`, `JsonLineCliRunner.java:250-267` | Java `BufferedReader.readLine()` has no 64 KiB cap; Go `bufio.Scanner` defaults to 64 KiB. Java filters `NODE_TLS_REJECT_UNAUTHORIZED` & `--trace-warnings` and retains trailing 2048 chars. | `NewLineScanner` configures 64 KiB init / 16 MiB max; `RollingTail` retains trailing 2048 B with front-copy compaction; `DrainStderr` is nil-reader safe and uses `opts.Logger.DebugContext`. |
| `JSONLineRunner` precondition & lifecycle | `JsonLineCliRunner.java:34-272`, `QwenCliAgentRunner.java:39-40`, `KimiCliAgentRunner.java:45-46` | Every Java `JsonLineCliRunner` subclass inherits or calls `super.precondition(request)` checking `request.credential() == null` first with exact Chinese message `"还没有配置 <cliName> 的 API Key：请到 Models 页的 API Key 里添加"`. | `JSONLineRunner.Run` runs `adapter.Precondition(req)` (emitting its error if non-nil) and also enforces `req.Credential == nil` fail-closed default check with the exact localized error message. |
| `Tokens` five-dim split & emission | `Tokens.java:13-53`, `TokenUsage.java:15-26`, `UsageRecorder.java:18-33` | `total() = input + cacheRead + cacheWrite + output`; `nothingUsed() = total() == 0`; `fromTotalInput` sets `input = max(0, totalInput - cacheRead - cacheWrite)` and `cacheWrite1h = 0`. `model.TokenUsage.CLICostUSD` is `*decimal.Decimal` (`shopspring/decimal` unmarshals both JSON numbers and strings). | Implement `NewEvent`, `EmitTokens`, `ParseTokens`, `FromTotalInput`, `WithModel` in `internal/runtime/runner/tokens.go` without modifying `internal/core/model`. |
| `CliPaths` discovery & env assembly | `CliPaths.java:22-113` + L0 `config.BuildNetworkRuntime` (`internal/infra/config/network.go`) | Private Node `<nodeRoot>/current/bin` first, then host `PATH`, then `/opt/homebrew/bin`, `/usr/local/bin`, `$HOME/.npm-global/bin`, `$HOME/.local/bin`. Windows checks `.exe`, `.cmd`, `.bat`, bare; Unix checks regular + exec bit (`mode&0o111 != 0`). | Implement `CliPaths` satisfying `launcher.PathResolver`; `BuildEnv` applies: copy `base` minus `strip` → merged `PATH` → `ExtraChildEnv` & explicit `NetworkOptions` (`HTTP_PROXY`/`http_proxy`, `HTTPS_PROXY`/`https_proxy`, `NO_PROXY`/`no_proxy`, `NODE_EXTRA_CA_CERTS`, `NPM_CONFIG_REGISTRY`) → `extra` overrides last. |
| `ImageAttachmentStore` | `ImageAttachmentStore.java:32-216`, `AttachmentNotFoundException.java:6-11` | Java regex `[0-9a-fA-F-]{36}` tightened in `spec_11` §5.5 to canonical UUID `^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`. All 7 error strings match Java verbatim. | Enforce `tenant.Path(ctx, s.root)` first on every method (Fail-Closed). Pre-validate all uploads atomically before touching disk; write `*.tmp` + `Chmod(0o640)` + `Rename`; `DeleteMessage` & `CleanupTempFiles` scoped inside tenant dir. |

## 2. Go Concurrency, Safety & Race-Free Design Decisions

1. **Zero Data Races on `localHandle`**:
   - Capture `pid := cmd.Process.Pid` into an immutable field immediately after `cmd.Start()` succeeds so `Kill()`/`Terminate()` never read `cmd.Process` concurrently with `cmd.Wait()`.
   - Guard `stdin.Close()` with `stdinOnce sync.Once` so concurrent `Terminate()` and `Close()` never double-close the pipe fd.
   - Guard `cmd.Wait()` with `waitOnce sync.Once`, setting `h.exited.Store(true)` and closing `h.done` inside `waitOnce.Do`, immediately releasing the `ctxWatcher` goroutine.
   - Check `if h.exited.Load() || h.pid <= 0 { return nil }` before issuing `syscall.Kill(-h.pid, sig)` so recycled PIDs are never signaled after process exit.
2. **Placeholder Substitution in `LocalLauncher.Start`**:
   - Support both exact `${mount:<Key>}` arguments and embedded placeholders (e.g., `--settings=${mount:settings}`) for keys present in `mounted`, while leaving unknown placeholders untouched.
3. **Stderr Routing (`MergeStderr` / `DiscardStderr` / default pipe)**:
   - Call `cmd.StdoutPipe()` first; when `spec.MergeStderr` is true, assign `cmd.Stderr = cmd.Stdout` (Go stdlib duplicates the pipe writer fd into child stderr) and return `nil` from `handle.Stderr()`; when `spec.DiscardStderr` is true, assign `cmd.Stderr = io.Discard` and return `nil` from `handle.Stderr()`; otherwise attach `cmd.StderrPipe()`.
4. **Session File Path Safety in `JSONLineRunner`**:
   - Store CLI session IDs at `<workspaceDir>/.superagent/<cli>-session-<sessionId>` with dir `0o700` and file `0o600`.
   - Validate via `tenant.SafeJoin(filepath.Join(req.WorkspaceDir, ".superagent"), filename)` so a malformed `sessionID` cannot escape `.superagent/`.
5. **Cross-Platform Compilation**:
   - `proc_unix.go` (`//go:build !windows`): `Setpgid: true`, `syscall.Kill(-pid, sig)` ignoring `syscall.ESRCH`.
   - `proc_windows.go` (`//go:build windows`): `setProcGroup` no-op, `signalProcGroup`/`killProcGroup` via `os.FindProcess(pid)` + `p.Kill()`.
   - Verify with `GOOS=windows go build ./internal/runtime/launcher/...` during verification.
