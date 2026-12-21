# Agent 机制对照索引：PiG (Go) vs Claude Code (TS)

本仓库（`hiro`，基于 [Pi-in-Go/PiG](https://github.com/Pi-in-Go/PiG) 精简改造）用于通过 Go 二次开发学习编码 Agent 的关键机制。这里只关注 Agent 内核，不涉及 TUI / CLI / 前端。

对照的两份源码：

- **PiG (Go)**：本仓库源码（`agent/`、`ai/`、`coding/`、`internal/codingagent/` 等）。
- **Claude Code (TS)**：同级目录 `../claude-code-source-code/`（`@anthropic-ai/claude-code` v2.1.88 还原源码，108 个 feature-gated 模块缺失；机制文档见 `../claude-code-source-code/docs/learn/`）。

## 核心调用链对照

**Claude Code (TS)**

```
QueryEngine.submitMessage()                 ../claude-code-source-code/src/QueryEngine.ts
  -> queryLoop()                            ../claude-code-source-code/src/query.ts
  -> callModel() / withRetry()              src/services/api/claude.ts, withRetry.ts
  -> StreamingToolExecutor / runTools       src/services/tools/StreamingToolExecutor.ts, toolOrchestration.ts
  -> toolExecution (validate -> hooks -> permission -> call)  src/services/tools/toolExecution.ts
  -> compact / microcompact / attachments   src/services/compact/*, src/utils/attachments.ts
  -> stopHooks / tokenBudget -> 下一轮或结束  src/query/stopHooks.ts, tokenBudget.ts
```

**PiG (Go)**

```
coding.AgentSession.Prompt()                coding/session_prompt.go, coding/session.go
  -> agent.Agent.Prompt()                   agent/agent_prompt.go, agent/agent.go
  -> agentLoop / runLoop                    agent/agent_loop.go
  -> streamFn -> ai provider                agent/stream_fn.go -> ai/*
  -> executeToolCalls / runToolCall         agent/tool_execution.go, agent/run_tool_call.go
  -> preflight / recovery / compaction      coding/session_preflight.go, session_recovery.go, internal/codingagent/compaction/
  -> 下一轮或结束
```

## 机制对照总表

| 机制 | Claude Code（`../claude-code-source-code/`） | PiG（本仓库 Go 源码） |
| --- | --- | --- |
| Agent Loop | `src/query.ts`、`src/QueryEngine.ts`、`src/query/stopHooks.ts` | `agent/agent_loop.go`、`agent/agent.go`、`coding/session.go` |
| Tool Use / 调度 | `src/Tool.ts`、`src/services/tools/*`、`src/tools/*Tool` | `agent/tool_execution.go`、`agent/run_tool_call.go`、`internal/codingagent/tools/*`、`coding/nested_tool_calls.go` |
| 权限 / 审批 | `src/utils/permissions/*`（规则、模式、分类器）、`src/hooks/toolPermission/*` | `agent/tool_call_hook_*.go`、`coding/session_extension_hooks.go`、`internal/codingagent/trust_manager.go`；无内置权限分类器 |
| Context Engineering | `src/constants/prompts.ts`、`src/utils/attachments.ts`、`src/utils/claudemd.ts` | `internal/codingagent/prompts/*`、`coding/resource_loader.go`、`internal/truncate/*` |
| 上下文压缩 | `src/services/compact/*`（microCompact、sessionMemoryCompact、autoCompact） | `internal/codingagent/compaction/compaction.go`、`coding/compaction_api.go`、`coding/session_recovery.go`；无 microCompact |
| 记忆 | `src/services/SessionMemory/*`、`src/services/extractMemories/*`、`src/memdir/*`、`src/services/autoDream/*` | `internal/codingagent/session_manager*.go`（JSONL 会话树）；无内置长期记忆 |
| Prompt / Skills | `src/constants/prompts.ts`、`src/skills/*`、`src/tools/SkillTool` | `internal/codingagent/prompts/*`、`internal/codingagent/skills*.go`、`internal/codingagent/prompt_templates.go` |
| Planning | `src/tools/{EnterPlanModeTool,ExitPlanModeTool,TodoWriteTool,Task*Tool}` | 无内置 Plan Mode / Todo |
| MCP | `src/services/mcp/*`、`src/tools/{MCPTool,ToolSearchTool}` | `mcp/*`、`coding/mcpext/*`、`coding/session_graph_mcp.go` |
| Subagent / Multi-agent | `src/tools/AgentTool/*`、`src/tasks/*`、`src/utils/swarm/*`、`src/coordinator/*` | 无内置；可通过扩展 + `agent.Agent` 实现 |
| Editing Experience | `src/tools/File{Read,Edit,Write}Tool`、`src/utils/fileHistory.ts`、`fileStateCache.ts` | `internal/codingagent/tools/*`；无 read-before-edit / rewind |
| Failure Recovery | `src/services/api/withRetry.ts`、`src/query.ts`（熔断/降级） | `ai/assistant_retry.go`、`coding/session_retry_scheduler.go`、`coding/session_recovery.go` |
| Hooks / 扩展 | `src/utils/hooks/*`、`src/types/hooks.ts` | `coding/extension_runner.go`、`coding/extension/*`、`extensions/sdk/*` |
| 会话与投影 | `src/utils/sessionStorage.ts` | `internal/codingagent/session_manager*.go`、`session_manager_projection.go` |
| 模型 / API / 缓存 | `src/services/api/claude.ts`、`promptCacheBreakDetection.ts` | `ai/*`、`ai/cache_warming.go`、`coding/model_*.go`、`coding/session_cache_warming.go` |
| 可观测性 | `src/services/analytics/*`、`src/utils/telemetry/*` | `telemetry/*`、`internal/usagetotals/*`、`agent/timings.go` |

## 常用开发命令

```bash
# 运行指定模块测试（使用本机 Go 工具链）
GOTOOLCHAIN=local go test ./agent/...
GOTOOLCHAIN=local go test ./internal/codingagent/compaction/...
GOTOOLCHAIN=local go test ./coding/...

# 静态检查
GOTOOLCHAIN=local go vet ./agent/... ./coding/... ./internal/codingagent/...
```

## 对照学习路线

| 顺序 | 机制主题 | Claude Code 学习文档（`../claude-code-source-code/docs/learn/`） | 对应 PiG (Go) 核心目录 |
| --- | --- | --- | --- |
| 1 | 上下文压缩（多层压缩） | `context-compaction.md` | `internal/codingagent/compaction/`、`coding/session_recovery.go` |
| 2 | 长期记忆 | `agent-memory-system.md` | `internal/codingagent/session_manager*.go`（补长期记忆） |
| 3 | Agent Loop | `agent-loop.md` | `agent/agent_loop.go`、`agent/agent.go`、`coding/session.go` |
| 4 | Tool Use 与调度 | `tool-use-system.md` | `agent/tool_execution.go`、`internal/codingagent/tools/` |
| 5 | Context Engineering | `context-engineering.md` | `internal/codingagent/prompts/`、`coding/resource_loader.go` |
| 6 | Planning / Subagent | `planning.md`、`subagent.md` | 基于 `agent/` 与 `coding/extension/` 二次开发 |
| 7 | Failure Recovery | `failure-recovery.md` | `ai/assistant_retry.go`、`coding/session_recovery.go` |
