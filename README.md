# hiro

`hiro` 是一个基于 Go 构建的轻量级、可扩展编码 Agent 运行时与命令行工具（基于 [Pi-in-Go/PiG](https://github.com/Pi-in-Go/PiG) 二次开发），默认配置目录为 `~/.hiro`，入口命令位于 `cmd/hiro`。

项目聚焦于编码 Agent 的内核机制建设，提供可组合的会话管理、多层上下文压缩、长期记忆、进程内子代理、本地轻量沙箱、权限审批、Plan Mode 与编辑防错护栏。

## 核心架构

```text
coding.Session.Prompt()                     coding/session_prompt.go, coding/session.go
  -> agent.Agent.Prompt()                   agent/agent_prompt.go, agent/agent.go
  -> agentLoop / runLoop                    agent/agent_loop.go
  -> streamFn -> ai provider                agent/stream_fn.go -> ai/*
  -> BeforeToolCallHook (Permissions / Plan Mode / EditGuard)
  -> executeToolCalls / runToolCall         agent/tool_execution.go, internal/codingagent/tools/*
     -> BashTool.SpawnHook (Local bwrap + Proxy Sandbox)
  -> AfterToolCallHook (FileStateCache refresh)
  -> preflight / recovery / compaction      coding/session_recovery.go, internal/codingagent/compaction/
  -> post-turn background memory jobs       coding/session_memory_hooks.go
```

## 内核机制总览

| 模块 | 核心能力 | 主要目录 / 文件 |
| --- | --- | --- |
| 会话与树状投影 | 追加式 JSONL 会话日志、分支切换、非破坏性上下文编辑与投影重放 | `internal/codingagent/session_manager*.go`、`coding/session.go` |
| 多层上下文压缩 | 支持 `/compaction <summary\|layered>` 动态切换：原生全量摘要，或三层分层压缩（Tier-1 零成本微压缩 → Tier-2 滚动会话记忆复用 → Tier-3 LLM 摘要兜底）+ 连续失败熔断器 | `internal/codingagent/compaction/`、`coding/session_compaction_*.go` |
| 记忆系统 | 跨会话项目长期记忆（`MEMORY.md` 200 行 / 25 KB 双限截断 + 主题文件 + 系统提示注入）、单会话滚动笔记（`session-memory/<sessionID>.md`），以及回合结束后台自动更新与提取 | `internal/codingagent/memory/`、`coding/session_memory_*.go` |
| 进程内 Subagent | 内置 `general-purpose` / `explore` / `plan` 角色 + 分层 Markdown 定义（`~/.hiro/agent/agents/*.md`、`<cwd>/.hiro/agents/*.md`）、工具白/黑名单与防递归隔离、后台异步任务与 `<task-notification>` 回传、独立 usage 记账 | `internal/codingagent/subagent/`、`internal/codingagent/tools/subagent.go`、`coding/session_subagent.go` |
| 本地轻量沙箱 | Linux `bubblewrap` 命名空间隔离（只读根文件系统、工作区可写绑定、敏感目录遮蔽、PID/UTS/IPC/网络隔离）、宿主机域名白名单 HTTP/HTTPS 正向代理、违规日志与 `stderr` 失败标注，通过 `BashTool.SpawnHook` 接入 | `internal/codingagent/sandbox/`、`coding/session_sandbox.go` |
| 权限与审批 | `Tool` / `Tool(pattern)` 规则语法（`Deny → Ask → Allow`）、5 种权限模式（`default` / `acceptEdits` / `plan` / `bypassPermissions` / `dontAsk`）、交互审批与会话动态白名单、与沙箱联动的 `AutoAllowBashIfSandboxed` | `internal/codingagent/permissions/`、`coding/session_permissions.go` |
| Plan Mode | 只读规划状态机、每会话独立可写计划文件（`<agentDir>/plans/<sessionID>.md`）、`enter_plan_mode` / `exit_plan_mode` 内置工具与退出人工审批门 | `internal/codingagent/planmode/`、`internal/codingagent/tools/plan_mode.go`、`coding/session_plan_mode.go` |
| 编辑防错护栏 | `FileStateCache`（先读后改校验与外部修改过时冲突检测）+ `FileHistory`（编辑前快照备份与按检查点无损回滚 `RewindFiles`） | `internal/codingagent/editguard/`、`coding/session_edit_guard.go` |
| 扩展与 MCP | Go 内置扩展、子进程扩展宿主、MCP 客户端集成与 `codemode`（QuickJS on wazero） | `coding/extension/`、`mcp/`、`coding/mcpext/`、`codemode/` |

## 快速开始

### 构建与运行

```bash
# 构建 hiro 可执行文件
GOTOOLCHAIN=local go build -o ./bin/hiro ./cmd/hiro

# 启动交互式会话
./bin/hiro
```

常用会话命令：
- `/compaction`：查看并切换上下文压缩策略（`summary` / `layered`）
- `/sprite`：切换终端内联角色形象
- `/purge`：管理 DeepSeek 严格模式系统提示词（模板位于 `~/.hiro/agent/purge/deepseek/`）
- `/exit`：退出当前会话

### 运行测试与静态检查

```bash
# 运行各核心内核模块测试
GOTOOLCHAIN=local go test ./internal/codingagent/compaction/...
GOTOOLCHAIN=local go test ./internal/codingagent/memory/...
GOTOOLCHAIN=local go test ./internal/codingagent/subagent/...
GOTOOLCHAIN=local go test ./internal/codingagent/sandbox/...
GOTOOLCHAIN=local go test ./internal/codingagent/permissions/...
GOTOOLCHAIN=local go test ./internal/codingagent/planmode/...
GOTOOLCHAIN=local go test ./internal/codingagent/editguard/...

# 运行 Session 集成测试（含 WSL2/Linux bwrap 端到端测试）
GOTOOLCHAIN=local go test ./coding/...

# 静态检查
GOTOOLCHAIN=local go vet ./agent/... ./coding/... ./internal/codingagent/...
```

## 致谢

本项目的运行时底座、Provider 抽象、TUI 与会话树设计基于 [Pi-in-Go/PiG](https://github.com/Pi-in-Go/PiG)（遵循 MIT 协议，详见 [LICENSE](LICENSE) 与 [NOTICE](NOTICE)）。
