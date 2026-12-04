# 03. 核心抽象与插件化引擎：Runtime、MCP 网关与 ModelGateway

> 本文档定义 Go 版最具长期生命力的核心可扩展层：四大面向二期沙箱与多引擎演进的核心接口（`ProcessLauncher`、`AgentRunner`/`StreamParser`、`ModelGateway`、`McpToolProvider`）、V1 落地的 `Claude Code`（含 Go 并发热进程池）与 `Codex` 适配器详设、内置 `/mcp` 协议网关与 `McpGrants`，以及保留飞书/钉钉预置连接器与通用自定义 MCP 连接器的精简设计。

---

## 1. 四大核心可插拔接口（一期立骨，二期零重构演进）

```mermaid
flowchart LR
    Callers["对话引擎 / 任务引擎 / 后台轮次"] --> Registry["RunnerRegistry<br/>按 AgentType 分发"]
    Registry --> Claude["ClaudeRunner (GA)<br/>含 ClaudeWarmPool"]
    Registry --> Codex["CodexRunner (GA)"]
    Registry -. "后续增量插件" .-> Future["DeepSeek / Qwen / Grok ACP / NativeGo ..."]

    Claude & Codex --> GW["ModelGateway 接口<br/>V1: DirectCredentialGateway<br/>V2: ProxyModelGateway (集中网关)"]
    Claude & Codex --> Launch["ProcessLauncher 接口<br/>V1: LocalLauncher (os/exec+Setpgid)<br/>V2: Docker / gVisor / K8s / Worker"]
    Claude & Codex --> MCP["POST /mcp (McpGrants)<br/>动态路由 McpToolProvider 插件"]
```

### 1.1 `ProcessLauncher`：面向沙箱隔离的进程启动抽象

所有 CLI 子进程与 `STDIO` MCP 子进程**严禁直接调用 `exec.Command`**，必须统一经由 `ProcessLauncher` 启动，使二期切入 Docker/gVisor/Kata/远端 Worker 时上层执行器零修改：

```go
package spi

type TempFileSpec struct {
    Prefix  string
    Suffix  string
    Content []byte
    Mode    os.FileMode // 固定 0600，防止多租户同机泄露
}

type ProcessSpec struct {
    CompanyID    string
    OwnerUserID  string            // 供二期定位每员工专属沙箱 sa-<company>-<user12>
    Command      string
    Args         []string
    WorkDir      string
    Env          map[string]string
    StripEnvKeys []string          // 启动前必须清除的宿主机环境变量（如 ANTHROPIC_API_KEY）
    MountFiles   []TempFileSpec    // 需随进程生命周期自动创建的 0600 临时配置文件
}

type ProcessHandle interface {
    Stdin() io.WriteCloser
    Stdout() io.ReadCloser
    Stderr() io.ReadCloser
    Wait() (exitCode int, err error)
    Terminate(grace time.Duration) error // 优雅关闭 stdin -> SIGTERM 整个进程组 -> grace 后 SIGKILL
    Kill() error                         // 立即强杀整个进程组 (-pgid)，杜绝孤儿孙进程
    Close() error                        // 清理全部临时文件与句柄
}

type ProcessLauncher interface {
    Mode() string // "local" | "docker" | "gvisor" | "kata" | "worker"
    Start(ctx context.Context, spec ProcessSpec) (ProcessHandle, error)
}
```

- **V1 `LocalLauncher` 关键强化**：
  - 自动接入 `CliPaths` 解析可执行文件并拼接 `PATH`（私有 Node 目录优先），自动叠加企业代理环境变量与 `NODE_EXTRA_CA_CERTS`；
  - Linux/macOS 开启 `SysProcAttr{Setpgid: true}`，取消或超时时调用 `syscall.Kill(-pgid, SIGKILL)` 整组查杀，彻底杜绝 CLI 衍生的 `node`/`bash` 孙进程泄漏为僵尸进程；
  - 统一管理 `MountFiles`（`0600` 创建并在 `Close()` 中确保删除）。

### 1.2 `AgentRunner`、`RunnerRegistry` 与 `StreamParser`（支持无限新增 CLI）

```go
package spi

type RunnerCapabilities struct {
    Type            domain.AgentType
    SupportImages   bool
    SupportStdioMCP bool
    SupportWarmPool bool
    Maturity        string // "ga" | "beta" | "experimental"
}

type EventSink func(ev domain.AgentEvent)

type AgentRunner interface {
    Type() domain.AgentType
    Capabilities() RunnerCapabilities
    Run(ctx context.Context, req domain.AgentRunRequest, sink EventSink) error
    RunChat(ctx context.Context, req domain.AgentRunRequest, sink EventSink) error
}

// StreamParser 抽象每家 CLI 的 NDJSON 行流式解析，新增 CLI 只需实现配置模板 + Parser 即可注册
type StreamParser interface {
    ParseLine(line []byte) ([]domain.AgentEvent, error)
    Finish() []domain.AgentEvent
    Usage(fallbackModel string) (tokens []domain.TokenUsage, cliCostUSD *float64)
}
```

- **`RunnerRegistry` 插件注册中心**：启动装配时调用 `registry.Register(claudeRunner)`、`registry.Register(codexRunner)`。后续新增 `GLM`、`DeepSeek`、`Qwen`、`Kimi`、`Gemini`、`Grok ACP` 或 Go 内置引擎，只需在 `internal/runtime/runner/` 新增单个文件实现 `AgentRunner`（或复用通用 `JSONLineRunner` 基座模板）并注册一行即可生效，**任务、对话与调度引擎零改动**。
- **取消机制简化**：直接采用 Go 原生 `context.Context` 替代原版 `Cancellation` 对象——外层将 `cancelFn` 存入 `activeRuns[sessionOrTaskID]`，用户点停止调用 `cancelFn()`，`ProcessLauncher` 监听 `<-ctx.Done()` 立即终止整个子进程组。

### 1.3 `ModelGateway`：面向集中式网关的凭证与端点抽象

```go
package spi

// ResolvedEndpoint 描述本回合发往底层 CLI 的模型访问参数
type ResolvedEndpoint struct {
    CredentialID string // V1 故障归因用
    BaseURL      string
    APIKey       string
    Bearer       bool
    ProxyMode    bool   // V2 集中式网关开启后为 true，计量改由网关侧完成
}

type ModelGateway interface {
    Resolve(ctx context.Context, providerKey string, excludeCredID string) (*ResolvedEndpoint, error)
    ReportEndpointFailure(ctx context.Context, providerKey string, ep *ResolvedEndpoint, reason string) (*ResolvedEndpoint, error)
}
```

- **V1 实现 (`DirectCredentialGateway` + `EnvAssembler`)**：通过依赖反转端口 `CredentialResolver` 委托 L2 `CredentialService` 严格按当前租户解析加密密钥池，无密钥即透传 `403 Forbidden`（绝不回退宿主机环境变量）；零输出端点报错时仅对可恢复端点故障（`IsEndpointFailure`）触发切换。配套 `EnvAssembler` 对子进程实施**宿主机敏感环境变量白名单过滤**（强制剥离 `SECRET_KEY`/`DATABASE_URL`/`PGPASSWORD`/`SUPER_ADMIN_TOKEN`/S3/IM/宿主机模型 Key）并按厂商组装 Claude/Codex 凭据与企业代理/CA。
- **V2 平滑演进 (`ProxyModelGateway`)**：二期上线集中式三协议网关后，只需替换该接口实现，向沙箱下发 `http://<gateway>/v1` + 单回合临时代理令牌，真实厂商 Key 彻底留在控制面，上层全部执行器零改动。

---

## 2. V1 两大 GA 适配器详设：`Claude Code` 与 `Codex`

### 2.1 `ClaudeRunner` + Go 并发热进程池 (`ClaudeWarmPool`)

1. **冷启动执行规格**：
   - 完整对齐 [../SuperAgent/02_Agent执行运行时与CLI-ACP协议适配.md](../SuperAgent/02_Agent执行运行时与CLI-ACP协议适配.md) §4.3：固定注入 `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1`，清除宿主机 `ANTHROPIC_*`，通过 `0600` 临时 `--settings` 文件双重覆盖 `env` 块（有图片时附 `"enableArtifact": false`），通过临时 `--mcp-config` + `--strict-mcp-config` 完整透传 HTTP/SSE/STDIO MCP，以 `--` 隔离提示词防参数注入。
   - **双分支自愈重试**：首轮报 `"is already in use"` 自动切 `--resume <sessionId>` 重试；续跑报 `"No conversation found with session ID"` 抑制错误、发 `THINKING` 提示并清空 `agentSessionId` 重开新会话（携带完整记忆结转）。
   - **原生图片支持**：有图片时切 `--input-format stream-json` 经 `stdin` 发送含 base64 `image` 块的 JSON 行。
2. **Go 并发长驻热进程池 (`ClaudeWarmPool`)**：
   - **多租户键控与数据结构**：严格以 `warmKey{CompanyID, SessionID}` 为主键（`CompanyID` 经 `tenant.Require(ctx)` Fail-Closed 提取，严禁跨租户复用）；`sync.Mutex` 保护 `container/list` 双向链表 + `map[warmKey]*list.Element` + `inFlight` 集合实现 O(1) LRU（默认上限 `max = 20`，空闲超时 `10m`），并实时上报 `obs.Metrics.CLIWarmPoolSize` (`superagent_cli_warm_pool_size`)。
   - **优雅生命周期接线**：通过 `RegisterLifecycle(bgGroup)` 将 30s 周期空闲清扫循环挂入 L0 `lifecycle.BackgroundGroup`（`bgCtx` 取消自动触发 `CloseAll()`），并通过 `RegisterShutdown(sm)` 挂入 `lifecycle.ShutdownManager` 的 `PhaseConnections`（5s 预算），幂等关闭全部空闲及在途热进程。
   - **执行期移出池**：取用会话时立即从 LRU 移出至 `inFlight`，确保无并发争抢、不被后台清扫误杀；仅在 `outcomeDone && alive && ctx.Err() == nil` 时归还，超容淘汰队尾并在**锁外**优雅关闭（`stdin.Close()` -> `SIGTERM` -> 2s -> `SIGKILL` -> `Close()`）。
   - **9 维 SHA-256 指纹**：对 `companyID`、`workspaceDir`、`model`、`systemPrompt`（不含 `memory`）、`allowedTools`、`skipPermissions`、`hasImages`、剥离平台自身 Bearer 的 `mcpConfig` 及 `endpoint(baseUrl/bearer/apiKey)` 计算 SHA-256，任一变化即销毁重建，仅更换每回合自身 MCP Token 不触发重建。
   - **Stand-In 令牌与定点差分计量**：回合起止自动执行 `grants.StandIn(standing, current)` / `defer grants.Release(standing)`；使用 `decimal.Decimal` 定点数跟踪上次 `reportedCost` 与 `reportedTokens`，每轮扣减前值后仅发出本轮增量并剔除零消耗模型；`outcomeNothing` 自动销毁热进程无缝降级冷启动 `Run()`；`outcomeBroken` 补记 `UnreportedTokens()` 后报错退出。

### 2.2 `CodexRunner` 与新 CLI 适配器扩展契约

- 通过 `ProcessLauncher` + `gateway.EnvAssembler.ForCodex` 执行 `codex exec --json --skip-git-repo-check`，支持 `-c model_provider="openai"`、`-c openai_base_url`、白名单受控推理强度 `-c model_reasoning_effort`（`low`/`medium`/`high`/`xhigh`，默认空串不注入）、`-c mcp_servers.<name>.*` + `SUPERAGENT_MCP_TOKEN_<UPPER>` 环境变量传递 HTTP Bearer 令牌、`--image=<absPath>` 原生多图、`stdin` 每轮前置 `<system>...</system>`（仅首轮/新线程含记忆），拒绝 `-` 开头模型名防参数注入。
- 严格校验 `.superagent/codex-sessions/<sessionId>`（目录 `0700` / 文件 `0600`、`tenant.SafeJoin` 防穿越）内的 `threadId` 符合 36 位 UUID 正则，阻断工作区篡改导致的命令行参数注入。
- `CodexStreamParser` 解析 `thread.started` / `item.started|completed` / `turn.completed|failed` / 顶层 `error`（静默 `item.type=error` 配置警告），按 `uncachedInput = max(0, totalInput - cacheRead - cacheWrite)` 拆分出不重叠的五维 `TokenUsage`，绝不发射 `USAGE`。
- **能力元数据声明**：`Capabilities()` 明确返回 `SupportImages: true, SupportStdioMCP: false, SupportWarmPool: false, Maturity: "ga"`，便于前端与日志清晰提示 STDIO 连接器仅对 Claude 生效。
- **新 CLI 适配器 8 项扩展契约（`adapter_contract_test.go` 自动化验真）**：任何后续新增 CLI 适配器（复用 `runner.JSONLineRunner` 或直连 `spi.AgentRunner`）必须通过能力自描述一致、仅经 `ProcessLauncher` 启动、密钥零入 `argv`、`ctx` 取消即停且不发伪造 `RESULT`、`Seq` 严格单调递增、非零退出必报 `EventError`、Token 五维非负且零用不发、`RunnerRegistry` 零类型断言即插即用 8 项不变量校验。

---

## 3. 内置 MCP 网关 (`POST /mcp`) 与 `McpGrants`

- **协议规范**：完整实现 MCP Streamable-HTTP JSON-RPC 2.0（`protocolVersion: "2024-11-05"`），`GET /mcp` 返回 `405`，无 `id` 通知返回 `202 Accepted`，鉴权走 `Authorization: Bearer <48-hex>`（无效返 `401`）。
- **工具级错误统一修复**：在 `internal/web/mcp` 统一拦截所有 `McpToolError` 及预期领域异常（如任务不存在/忙碌、参数非法），返回 JSON-RPC `result` + `"isError": true`（文本前缀 `"错误："`），彻底修复原版 `TaskMcpTools` 漏捕异常导致返回 `-32603` 的问题。
- **`McpGrants` 内存并发管理**：`sync.RWMutex` 维护 `grants[token]`、`companies[token]`、`standIns[standingToken] = activeToken` 及进程内随机 32B `hmacKey`（签发 `<48-hex>.<16-hex>` 动态令牌并以恒定时间比对防篡改）；每条 Grant 绑定 `CompanyID`、`Kind (CHAT|TASK|SUPER)`、`Owner`、`AgentID`、`TaskID`、`SessionID`、`MessageID`、`Workspace`；回合结束 `defer grants.Close(token)` 确定性吊销；工作区文件校验使用双侧 `filepath.EvalSymlinks` + `filepath.Rel` 强校验防软链接与兄弟前缀逃逸且为常规文件；服务就绪后经 L0 `lifecycle.BackgroundGroup` + `httpclient` 异步发起 `ping` 自检记录 `SelfStatus`。
- **`McpClient` 双信任策略隔离**：外部只读 `tools/list` 客户端（协议 `2025-06-18`，支持 Streamable HTTP / Legacy SSE / Stdio）强制消费 L0 `httpclient` 双客户端并校验 `Profile()`：默认 `TrustUntrusted` 走 `UntrustedEgressClient`（`DialContext` 级拦截回环/私网与 DNS Rebinding），仅管理员显式配置的私网连接器使用 `TrustInternalAdmin`（`TrustedClient`，含企业代理与自签 CA）；Stdio 统一经 `spi.ProcessLauncher` 启动与 `Kill()+Close()` 清理。

---

## 4. V1 精简后的企业集成与连接器设计

按最终锁定边界，**砍掉 GitHub / Gitee / Notion / Confluence 4 套预置 SaaS 集成与 OAuth**，保留**飞书/钉钉企业生态 + 通用自定义 MCP 连接器**：

| 类别 | V1 保留清单 | 核心实现规格 |
|---|---|---|
| **企业集成 (`IntegrationService`)** | 1. **`feishu`** (`domain`: `feishu`/`lark`, `appId`, `appSecret*`)<br>2. **`dingtalk`** (`clientId`, `clientSecret*`) | 密文经 `SecretCipher` 存入 `system_setting`；更新发布 `IntegrationChanged(key)` 驱动 IM 长连接热重载；`AppUrl` 解析公网回调基址 |
| **预置系统连接器（公司初始化播种）** | 1. **`feishu-docs`**（`OAUTH`，进程内 `OWN_TOOLS`，由 `FeishuDocTools` 直接消费员工 OAuth 令牌）<br>2. **`dingtalk-tools`**（`NONE`，默认关闭，`STDIO`: `npx -y dingtalk-mcp@latest`，依赖 `dingtalk` 集成注入 AppKey/Secret 与 `ACTIVE_PROFILES`） | 列表顶部同步合成 3 个状态行：`superagent`（内置 MCP 自检）、`feishu`（IM 连接状态 + 8 位绑定码）、`dingtalk`（IM 连接状态 + 8 位绑定码）；`FeishuDocsOAuthClient` 保留 10 分钟单次防 CSRF `state` 与 `singleflight`/每用户锁提前 10 分钟刷新（4xx 自动删旧凭证） |
| **通用自定义 MCP 连接器** | 管理员按需自由增删改企业内网或第三方 MCP | 支持 `STDIO` / `HTTP` / `SSE` 三种传输，支持 `NONE` / `SHARED_TOKEN` / `PERSONAL_TOKEN` 认证；`McpClient`（协议 `2025-06-18`）提供只读 `tools/list` 探测（STDIO 120s / HTTP & SSE 30s，按 `(company, connector, viewer)` 缓存 10 分钟）；回合运行期按发起员工动态装配为 `McpServerSpec` 并自动注入 `--mcp-config` 与 `mcp__<name>` 允许规则 |
