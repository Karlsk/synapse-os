# L1 Runtime 手动冒烟测试指南（SA-11 + SA-14 + SA-12 Claude + SA-13 Codex）

本指南用于在 L2–L5 Web 层尚未装配前，直接验证 L0+L1 执行运行时双 GA 引擎闭环：
- **`SA-11`**（`LocalLauncher`、`CliPaths`、16 MiB 大行扫描、进程组清理）
- **`SA-14`**（`EnvAssembler` 宿主机机密剥离、`McpGrants` 动态 HMAC 令牌与 `StandIn`/`Release`、`McpDispatcher`）
- **`SA-12`**（`ClaudeRunner`、`ClaudeStreamParser`、`ClaudeWarmPool` 多租户 LRU 热池、禁用 Auto-Memory 与差分计费）
- **`SA-13`**（`CodexRunner`、`CodexStreamParser`、TOML MCP 翻译与令牌 env 隔离、UUID 线程持久化续跑、8 项扩展契约）

---

## 一、零外部依赖自动化冒烟（真实 OS 子进程 + 真实回环 `/mcp`）

无需外网、无需 API Key、零费用。两条用例均通过真实 `LocalLauncher` 拉起真实 OS 子进程，并向本地 `httptest` 上的 `McpDispatcher` 发起真实回环 HTTP `POST /mcp` 调用：

```bash
cd synapse-server

# 1) Claude 真实子进程 + 0600 挂载 + 热池同 PID 复用 + StandIn/401 + 差分计费
go test -race -count=1 -v -run '^TestClaudeRuntimeEndToEndSmoke$' ./internal/runtime/claude/...

# 2) Codex 真实子进程 + 宿主机机密剥离 + TOML MCP/env 令牌 + 0600 线程落盘与第 2 轮 resume + 5 维拆桶
go test -race -count=1 -v -run '^TestCodexRuntimeEndToEndSmoke$' ./internal/runtime/codex/...

# 3) 全量 L1 Runtime + 8 项扩展契约 + 架构守卫回归
go test -race -cover ./internal/runtime/... ./internal/
```

---

## 二、`SA-12` 真实 `claude` CLI + 真实大模型手动冒烟

支持 Anthropic 官方或任意兼容 Anthropic Messages API（`/v1/messages`）的厂商（如小米 MiMo V2.6 Pro、DeepSeek、智谱 GLM、Kimi、中转网关等）；测试使用独立 `0600` 临时 `--settings`，**不修改本机 `~/.claude/settings.json`**，并自动禁用宿主机 Auto-Memory。

### 2.1 前置与环境变量

如尚未安装 CLI：`npm install -g @anthropic-ai/claude-code`

| 环境变量 | 必填 | 说明 |
|---|:---:|---|
| `SYNAPSE_TEST_API_KEY` | 是 | API Key 或 Bearer Token（仅经 `0600` `--settings` 与子进程 env 传入） |
| `SYNAPSE_TEST_BASE_URL` | 否 | 兼容端点地址（如 `https://token-plan-cn.xiaomimimo.com/anthropic`、`https://api.deepseek.com/anthropic`） |
| `SYNAPSE_TEST_BEARER` | 否 | `true` 走 `ANTHROPIC_AUTH_TOKEN`（Bearer），`false`（默认）走 `ANTHROPIC_API_KEY` |
| `SYNAPSE_TEST_MODEL` | 否 | 指定模型名（如 `mimo-v2.6-pro`、`deepseek-chat`、`claude-sonnet-4-5`） |
| `SYNAPSE_TEST_CLAUDE_CMD` | 否 | 自定义 `claude` 路径（留空自动经 `CliPaths` 搜索） |
| `HTTP_PROXY` / `HTTPS_PROXY` / `NO_PROXY` / `NODE_EXTRA_CA_CERTS` | 否 | 企业代理与自签 CA（请确保 `NO_PROXY` 含 `127.0.0.1,localhost`） |

### 2.2 执行命令

测试源码：[manual_smoke_test.go](../../synapse-server/internal/runtime/claude/manual_smoke_test.go)（`//go:build manual`）

```bash
cd synapse-server

# 示例：小米 MiMo V2.6 Pro（Token Plan）
export SYNAPSE_TEST_CLAUDE_CMD="$(which claude)"
export SYNAPSE_TEST_API_KEY="你的Key"
export SYNAPSE_TEST_BASE_URL="https://token-plan-cn.xiaomimimo.com/anthropic"
export SYNAPSE_TEST_BEARER=true
export SYNAPSE_TEST_MODEL="mimo-v2.6-pro"

go test -tags=manual -count=1 -v -run '^TestManualClaudeLiveSmoke$' ./internal/runtime/claude/...
```

### 2.3 验收核对点（Claude）
1. Turn 1 出现 `TOOL_USE mcp__superagent__smoke_ping` 与 `TOOL_RESULT PONG company=acme-manual message=msg-manual-1 tag=turn1 ...`，且无多余 `Write ~/.claude/projects/.../memory/`；
2. Turn 1 结束后 `WarmPool stats after turn: {IdleCount:1 InFlight:0 MaxSize:2}`；
3. Turn 2 复述暗号「蓝鲸-42」，再次调用 `smoke_ping` 返回 `message=msg-manual-2 tag=turn2`（证明 `StandIn` 切换成功）；
4. 两轮均有 `TOKENS_DELTA` 差分计数，退出后无残留进程与 `/tmp/superagent-*.json`。

---

## 三、`SA-13` 真实 `codex` CLI + 真实大模型手动冒烟

支持两种鉴权方式：
- **方式 A（最省事，免额外 Key）**：直接复用本机已登录的 Codex 账号（`SYNAPSE_TEST_CODEX_USE_LOCAL_AUTH=true`，传 `Credential: nil`）；
- **方式 B（商业多租户路径）**：显式传入 OpenAI 或兼容 OpenAI Responses API 的 Key + BaseURL（走 `CODEX_API_KEY` + `-c model_provider="openai"` + `-c openai_base_url=...`）。

### 3.1 前置与环境变量

如尚未安装 CLI：`npm install -g @openai/codex`（确认 `codex --version` 可运行）

| 环境变量 | 必填 | 说明 |
|---|:---:|---|
| `SYNAPSE_TEST_CODEX_USE_LOCAL_AUTH` | 二选一 | 设为 `true` 复用本机已登录的 Codex 认证 |
| `SYNAPSE_TEST_CODEX_API_KEY` | 二选一 | 显式注入子进程 `CODEX_API_KEY`（绝不进 argv） |
| `SYNAPSE_TEST_CODEX_BASE_URL` | 否 | 兼容端点 BaseURL（与 `SYNAPSE_TEST_CODEX_API_KEY` 搭配，需支持 OpenAI Responses API） |
| `SYNAPSE_TEST_CODEX_MODEL` | 否 | 指定模型名（留空用 Codex 默认模型） |
| `SYNAPSE_TEST_CODEX_REASONING` | 否 | 白名单推理强度：`low` / `medium` / `high` / `xhigh` |
| `SYNAPSE_TEST_CODEX_CMD` | 否 | 自定义 `codex` 路径（留空自动经 `CliPaths` 搜索） |

### 3.2 执行命令

测试源码：[manual_smoke_test.go](../../synapse-server/internal/runtime/codex/manual_smoke_test.go)（`//go:build manual`）

```bash
cd synapse-server

# 方式 A：复用本机已登录的 codex 账号
SYNAPSE_TEST_CODEX_USE_LOCAL_AUTH=true \
go test -tags=manual -count=1 -v -run '^TestManualCodexLiveSmoke$' ./internal/runtime/codex/...

# 方式 B：显式传入 OpenAI / 兼容 API Key
export SYNAPSE_TEST_CODEX_API_KEY="sk-你的Key"
# 可选：export SYNAPSE_TEST_CODEX_BASE_URL="https://你的兼容端点/v1"
# 可选：export SYNAPSE_TEST_CODEX_MODEL="gpt-5-codex"
# 可选：export SYNAPSE_TEST_CODEX_REASONING="medium"
go test -tags=manual -count=1 -v -run '^TestManualCodexLiveSmoke$' ./internal/runtime/codex/...
```

### 3.3 验收核对点（Codex）
1. Turn 1 打印 `SYSTEM thread=<36位UUID>` 与 `verified persisted Codex thread file: .../.superagent/codex-sessions/<id> -> <uuid>`；
2. Turn 1 出现 `TOOL_USE MCP: superagent.smoke_ping`（证明 TOML `-c mcp_servers.superagent.*` 与 `SUPERAGENT_MCP_TOKEN_SUPERAGENT` 生效）；
3. Turn 2 经 `codex exec ... resume <uuid> -` 续跑成功，准确答出暗号「青龙-99」并再次调用 `smoke_ping`（`tag=turn2`）；
4. 两轮均打印 `TOKENS=[...]`（且 `input` 与 `cacheRead` 已按 `FromTotalInput` 拆为不重叠桶），绝不打印 `USAGE` 事件。

---

## 四、常见问题排查

| 现象 | 可能原因与处理 |
|---|---|
| 提示 `... is not set` 被 `SKIP` | 在 zsh 单独赋值时漏了 `export`；请用 `export VAR=...` 或内联在 `go test` 命令同一行，并加上 `-count=1` |
| `cannot find "claude"/"codex" in PATH` | 先安装对应 CLI，或设置 `SYNAPSE_TEST_CLAUDE_CMD="$(which claude)"` / `SYNAPSE_TEST_CODEX_CMD="$(which codex)"` |
| Claude 报 `401`/`403` | 在 `SYNAPSE_TEST_BEARER=true` 与 `false` 之间切换一次，核对 Key 与 `BaseURL` 集群 |
| Codex 连第三方兼容端点报 404 / unsupported | 确认该端点支持 OpenAI Responses API，或改用方式 A（本机已登录 Codex 账号）先验证 CLI 与 `/mcp` 闭环 |
| `/mcp` 工具报网络错误 | 若配了代理，确认 `NO_PROXY` 包含 `127.0.0.1,localhost` 避免回环请求被代理拦截 |
