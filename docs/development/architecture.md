# 核心架构

从 [hiro 的 `main`](../../cmd/hiro/main.go) 进入 [`cli.Main`](../../coding/cli/main.go)。普通编程会话与模型辅助的分析会话共用 Agent 循环，分别管理提示词、工具和历史。离线分析跳过模型循环。

## 一次请求的执行路径

| 阶段 | 代码入口 |
| --- | --- |
| 普通会话 | [`coding.Session.Prompt`](../../coding/session_prompt.go) 准备请求，处理[上下文预检](../../coding/session_preflight.go)和[失败恢复](../../coding/session_recovery.go) |
| 分析会话 | [CLI](../../coding/cli/analysis_mode.go) 和 [Web](../../internal/webui/analysis.go) 共用 [`runner.Session.Prompt`](../../internal/analysis/runner/session.go)。CLI 的 `analysis --tool` 直接调用 [`Session.Local`](../../internal/analysis/runner/tools.go) |
| 模型与工具循环 | [`Agent.runLoop`](../../agent/agent_loop.go) 通过[流式接口](../../agent/stream_fn.go)请求[模型提供商](../../ai/)，收到工具调用后[调度执行](../../agent/tool_execution.go)，再将结果交给模型 |
| 普通会话工具调用 | 按[会话配置](../../coding/session_coding_tools.go)和[搜索结果](../../coding/session_coding_search.go)声明工具。Web 端按实际实现和最终参数[绑定权限](../../coding/session_workspace.go)并[隔离 Bash](../../internal/codingagent/sandbox/workspace.go) |
| 编程工具与协作 | [普通会话注册和权限](../../coding/session_coding_tools.go)与[分析会话](../../internal/analysis/runner/session.go)分别配置，共用[子代理调度](../../internal/analysis/runner/team.go)和[后台分析任务](../../internal/analysis/runner/jobs.go) |
| 回合结束 | 取消本轮未结束的子任务。默认只有持久化的 `multi-tier` 会话会在后台[更新记忆](../../coding/session_memory_hooks.go)。SDK 可用 `SetAutoMemoryHooks` 显式开启或关闭，包括临时会话 |

## 子代理调度与进度展示

排查[子代理任务](../usage/coding-tools.md#子代理通信与共享任务)时，可以用同一个成员 ID 核对任务派发、执行结果和 Web 显示的状态。

1. [`ConfigureCodingToolsWithSearch`](../../coding/session_coding_tools.go) 按普通会话的配置注册协作工具。
2. 收到 `spawn_agent` 时，[`Session.agentToolAs`](../../internal/analysis/runner/team.go) 检查容量并分配成员 ID。`newMember` 创建独立上下文，对 `explore` 成员及其后代应用只读限制。`agentTeam.launch` 在独立的 goroutine 中启动任务。
3. 主代理用 `wait_agent` 收集结果。需要协作时，成员还可以通过[收件箱](../../internal/analysis/runner/team_mail.go)交换消息，在[任务板](../../internal/analysis/runner/team_tasks.go)领取任务。
4. [`agentTeam.snapshot`](../../internal/analysis/runner/team_progress.go) 将本轮成员 ID 写入 `currentAgentIds`。Web 通过[事件流](../../internal/webui/feed.go)接收更新，[`AgentProgress`](../../web/src/Chat.tsx) 据此区分「本轮」和「历史」。

## 内核机制与源码索引

下表中的 SDK 子代理工具和沙箱管理器是独立接口。排查 `spawn_agent` 请看[团队调度](../../internal/analysis/runner/team.go)，排查 Web「工作区内修改」请看[工作区权限绑定](../../coding/session_workspace.go)。

| 模块 | 关键行为 | 源码 |
| --- | --- | --- |
| 会话树 | 追加式 JSONL 日志、分支切换、非破坏性上下文编辑和投影重放 | [会话](../../coding/session.go) · [投影](../../internal/codingagent/session_manager_projection.go) |
| 上下文压缩 | 默认使用 `full-summary`。`multi-tier` 自动压缩优先复用当前分支已有的笔记，必要时生成摘要，连续失败时熔断。按空闲时间触发的微压缩需要 SDK 额外开启 `SessionOptions.EnableTimeBasedMicroCompaction` | [笔记覆盖范围](../../coding/session_compaction_memory.go) · [微压缩](../../coding/session_compaction_micro.go) · [熔断](../../coding/session_compaction_breaker.go) |
| 会话笔记 | 按会话 ID 保存 Markdown，按章节更新，用已覆盖的条目 ID 校验笔记是否适用于当前分支 | [更新](../../internal/codingagent/memory/session_memory_updater.go) · [增量合并](../../internal/codingagent/memory/session_memory_delta.go) |
| 项目记忆 | 按工作目录提取长期偏好和项目约定，保存为 Markdown 主题文件。默认系统提示词加载 `MEMORY.md` 索引，读取上限为 200 行和 25,000 字节 | [提取](../../internal/codingagent/memory/extract.go) · [存储](../../internal/codingagent/memory/store.go) · [加载](../../internal/codingagent/memory/prompt.go) |
| 历史检索 | 显式启用后，首次搜索在后台建立 SQLite FTS5 全文索引。后续按需增量更新，另建中文单字和双字索引。回读时校验当前分支并配对工具调用和输出 | [注册](../../coding/session_history.go) · [建库](../../internal/codingagent/history_build.go) · [全文索引](../../internal/codingagent/history_sqlite.go) · [短词索引](../../internal/codingagent/history_han.go) · [回读](../../internal/codingagent/history_read.go) |
| SDK 子代理工具 | 内置 `general-purpose`、`explore`、`plan`。支持用户和项目级 Markdown 角色、工具访问控制、递归限制、异步通知和独立用量统计 | [角色](../../internal/codingagent/subagent/) · [调度](../../coding/session_subagent.go) |
| SDK 沙箱管理器 | Linux bubblewrap 隔离命名空间，只读根目录、可写工作区、敏感目录遮蔽、域名白名单代理和违规日志 | [沙箱](../../internal/codingagent/sandbox/) · [会话接入](../../coding/session_sandbox.go) |
| 权限审批 | `Tool` 和 `Tool(pattern)` 规则按 Deny → Ask → Allow 判定，支持会话白名单和沙箱联动 | [规则](../../internal/codingagent/permissions/) · [审批](../../coding/session_permissions.go) |
| 计划审批 | 普通编程会话按权限进入只读规划，审批绑定当前会话和具体草稿 | [控制器](../../internal/codingagent/planmode/) · [会话接入](../../coding/session_coding_plan.go) |
| 编辑保护 | `FileStateCache` 校验先读后改和外部修改，`FileHistory` 保存编辑前快照并支持按检查点回滚 | [文件状态](../../internal/codingagent/editguard/) · [会话接入](../../coding/session_edit_guard.go) · [回滚](../../coding/session_rewind.go) |
| 扩展与 MCP | 内置扩展、子进程扩展宿主、MCP 客户端和基于 wazero 的 QuickJS 执行环境 | [扩展](../../coding/extension/) · [MCP](../../mcp/) · [适配](../../coding/mcpext/) · [Code Mode](../../codemode/) |
| 只读分析 | 独立配置、样本读取、固定分析器、按需加载技能和报告修订 | [配置](../../internal/analysis/config.go) · [分析器](../../internal/analysis/inspect/) · [Skills](../../internal/analysis/skills.go) · [报告](../../internal/analysis/runner/report_patch.go) |
