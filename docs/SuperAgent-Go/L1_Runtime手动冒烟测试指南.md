# L1 Runtime 手动冒烟测试指南（SA-11 + SA-14 + SA-12）

本指南用于在 L2–L5 Web 层尚未装配前，直接验证已完成合入的 L1 执行运行时闭环：
- **`SA-11`**（`LocalLauncher`、`CliPaths`、16 MiB 大行扫描、进程组清理）
- **`SA-14`**（`EnvAssembler` 宿主机机密剥离、`McpGrants` 动态 HMAC 令牌与 `StandIn`/`Release`、`McpDispatcher`）
- **`SA-12`**（`ClaudeRunner`、`ClaudeStreamParser`、`ClaudeWarmPool` 多租户 LRU 热池与差分计费）

---

## 一、零外部依赖冒烟（真实 OS 子进程 + 真实回环 `/mcp`）

无需安装 `claude` CLI、无需外网、零 API 费用。该用例通过真实 `LocalLauncher` 启动子进程，端到端验证：
1. 宿主机敏感环境变量（`SECRET_KEY`、`SYNAPSE_PG_DSN`、`SUPER_ADMIN_TOKEN`）在 OS 进程边界被彻底剥离；
2. `--settings` 与 `--mcp-config` 以严格 `0600` 权限落盘挂载，且关闭时自动删除；
3. 子进程向本地 `httptest` 上的 `McpDispatcher` 发起真实回环 HTTP `POST /mcp` 工具调用，并正确还原租户上下文；
4. 热进程池第 2 轮**复用同一个 OS PID**，`StandIn` 将常驻令牌映射至 `msg-2` 并在回合结束立刻 `Release`（随后探测返 `401`）；
5. 多轮累计成本与 Token 精确差分（`0.30 - 0.12 = 0.18`），优雅停机后进程组无残留。

在 `synapse-server/` 目录执行：

```bash
cd synapse-server
go test -race -v -run '^TestClaudeRuntimeEndToEndSmoke$' ./internal/runtime/claude/...
```

预期看到：
- `PASS: TestClaudeRuntimeEndToEndSmoke`（耗时通常 < 1s）
- 如需顺带回归整个 L1 Runtime + 架构守卫：
  ```bash
  go test -race -cover ./internal/runtime/... ./internal/
  ```

---

## 二、真实 `claude` CLI + 真实大模型手动端到端冒烟

当你需要亲眼验证**真实 Anthropic / 兼容中转站模型流式回复、热池亚秒级续聊、真实 Claude 调用本地 `/mcp` 工具**时，按以下步骤操作。

### 2.1 前置准备

1. **安装 Claude Code CLI**（需 Node.js ≥ 20）：
   ```bash
   # 如需走国内镜像可附加：NPM_CONFIG_REGISTRY=https://registry.npmmirror.com
   npm install -g @anthropic-ai/claude-code
   claude --version
   ```
2. **准备测试凭据**（Anthropic 官方 API Key 或兼容中转站 Key + BaseURL）。

### 2.2 环境变量说明

| 环境变量 | 必填 | 说明 |
|---|:---:|---|
| `SYNAPSE_TEST_API_KEY` | 是 | 测试用 API Key 或 Bearer Token（不会落盘日志，仅经 `0600` `--settings` 与子进程 env 传入） |
| `SYNAPSE_TEST_BASE_URL` | 否 | 中转站/私有代理地址，如 `https://api.example.com`（留空直连官方） |
| `SYNAPSE_TEST_BEARER` | 否 | 设为 `true` 时走 `ANTHROPIC_AUTH_TOKEN`（Bearer），默认 `false` 走 `ANTHROPIC_API_KEY` |
| `SYNAPSE_TEST_MODEL` | 否 | 指定模型，如 `claude-sonnet-4-5`（留空用 CLI 默认） |
| `SYNAPSE_TEST_CLAUDE_CMD` | 否 | 自定义 `claude` 可执行文件路径（留空自动经 `CliPaths` 查找） |
| `HTTP_PROXY` / `HTTPS_PROXY` / `NO_PROXY` / `NODE_EXTRA_CA_CERTS` | 否 | 企业出站代理与自签根证书（自动透传子进程） |

### 2.3 执行命令

测试源码位于 [manual_smoke_test.go](../../synapse-server/internal/runtime/claude/manual_smoke_test.go)（带 `//go:build manual` 标签，不会影响常规 `go test ./...`）：

```bash
cd synapse-server

# 1) 直连 Anthropic 官方示例
SYNAPSE_TEST_API_KEY="sk-ant-你的Key" \
go test -tags=manual -v -run '^TestManualClaudeLiveSmoke$' ./internal/runtime/claude/...

# 2) 使用中转站 + 自定义模型示例
SYNAPSE_TEST_API_KEY="你的中转Key" \
SYNAPSE_TEST_BASE_URL="https://你的中转域名" \
SYNAPSE_TEST_MODEL="claude-sonnet-4-5" \
go test -tags=manual -v -run '^TestManualClaudeLiveSmoke$' ./internal/runtime/claude/...
```

### 2.4 人工验收核对清单

运行日志应清晰打印两轮对话，逐项核对以下 5 点即视为冒烟通过：

1. **首轮真实调用本地 `/mcp` 工具**：
   - 出现 `[Turn 1] TOOL_USE mcp__superagent__smoke_ping` 与 `TOOL_RESULT PONG company=acme-manual message=msg-manual-1 tag=turn1 ...`；
   - 回复中确认记住暗号「蓝鲸-42」。
2. **热进程池驻留生效**：
   - 第 1 轮结束后日志打印 `WarmPool stats after turn: {IdleCount:1 InFlight:0 MaxSize:2}`。
3. **第 2 轮亚秒级热复用 + 上下文延续 + `StandIn` 生效**：
   - 第 2 轮 `firstText` 延迟明显低于第 1 轮（省去冷启动引导）；
   - 回复准确说出「蓝鲸-42」；
   - 第 2 轮再次调用 `smoke_ping` 返回 `message=msg-manual-2 tag=turn2`（证明热进程常驻令牌已通过 `StandIn` 自动切到第 2 轮 Grant）。
4. **差分计费准确**：
   - 第 1 轮与第 2 轮均打印 `USAGE_DELTA_USD=...` 与 `TOKENS_DELTA=[...]`，且第 2 轮仅为增量而非两轮之和。
5. **优雅清理无残留**：
   - 测试结束后检查 `ps aux | grep claude` 无残留孤儿进程，`/tmp/superagent-*.json` 临时文件已自动删除。

---

## 三、常见问题排查

| 现象 | 可能原因与处理 |
|---|---|
| `cannot find "claude" in PATH` | 尚未安装 CLI，或全局 npm bin 未加入 PATH；先执行 `npm install -g @anthropic-ai/claude-code` 或设置 `SYNAPSE_TEST_CLAUDE_CMD=/绝对路径/claude` |
| 第 1 轮报 `401` / `403` / `authentication_error` | 检查 `SYNAPSE_TEST_API_KEY`、`SYNAPSE_TEST_BASE_URL` 以及中转站是否需要 `SYNAPSE_TEST_BEARER=true` |
| Claude 未调用 `smoke_ping` 或工具报网络错误 | 若设置了 `HTTP_PROXY`/`HTTPS_PROXY`，请确认 `NO_PROXY` 包含 `127.0.0.1,localhost`，防止回环 `/mcp` 流量被企业代理劫持 |
| 测试结束过慢或超时 | 检查网络连通性或外层代理配置；测试内单回合默认超时 `120s` |
