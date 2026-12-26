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
| 多层上下文压缩 | 支持 `/compaction <full-summary\|multi-tier>` 动态切换。可选 PiG 原始全量摘要，或三层压缩（Tier-1 零成本微压缩 → Tier-2 滚动会话记忆复用 → Tier-3 LLM 摘要兜底）+ 连续失败熔断器 | `internal/codingagent/compaction/`、`coding/session_compaction_*.go` |
| 记忆系统 | 跨会话项目长期记忆（`MEMORY.md` 200 行 / 25 KB 双限截断 + 主题文件 + 系统提示注入）、单会话滚动笔记（`session-memory/<sessionID>.md`），以及回合结束后台自动更新与提取 | `internal/codingagent/memory/`、`coding/session_memory_*.go` |
| [跨会话历史检索](#跨会话历史检索) | 按需搜索对话、命令和工具输出，按条目 ID 回读 JSONL 原文。SQLite FTS5 索引在后台增量更新，支持单字和双字中文检索 | [工具注册](coding/session_history.go)、[搜索](internal/codingagent/history_search.go)、[回读](internal/codingagent/history_read.go)、[后台索引](internal/codingagent/history_build.go) |
| 进程内 Subagent | 内置 `general-purpose` / `explore` / `plan` 角色 + 分层 Markdown 定义（`~/.hiro/agent/agents/*.md`、`<cwd>/.hiro/agents/*.md`）、工具白/黑名单与防递归隔离、后台异步任务与 `<task-notification>` 回传、独立 usage 记账 | `internal/codingagent/subagent/`、`internal/codingagent/tools/subagent.go`、`coding/session_subagent.go` |
| 本地轻量沙箱 | Linux `bubblewrap` 命名空间隔离（只读根文件系统、工作区可写绑定、敏感目录遮蔽、PID/UTS/IPC/网络隔离）、宿主机域名白名单 HTTP/HTTPS 正向代理、违规日志与 `stderr` 失败标注，通过 `BashTool.SpawnHook` 接入 | `internal/codingagent/sandbox/`、`coding/session_sandbox.go` |
| 权限与审批 | `Tool` / `Tool(pattern)` 规则语法（`Deny → Ask → Allow`）、5 种权限模式（`default` / `acceptEdits` / `plan` / `bypassPermissions` / `dontAsk`）、交互审批与会话动态白名单、与沙箱联动的 `AutoAllowBashIfSandboxed` | `internal/codingagent/permissions/`、`coding/session_permissions.go` |
| Plan Mode | 只读规划状态机、每会话独立可写计划文件（`<agentDir>/plans/<sessionID>.md`）、`enter_plan_mode` / `exit_plan_mode` 内置工具与退出人工审批门 | `internal/codingagent/planmode/`、`internal/codingagent/tools/plan_mode.go`、`coding/session_plan_mode.go` |
| 编辑防错护栏 | `FileStateCache`（先读后改校验与外部修改过时冲突检测）+ `FileHistory`（编辑前快照备份与按检查点无损回滚 `RewindFiles`） | `internal/codingagent/editguard/`、`coding/session_edit_guard.go` |
| 扩展与 MCP | Go 内置扩展、子进程扩展宿主、MCP 客户端集成与 `codemode`（QuickJS on wazero） | `coding/extension/`、`mcp/`、`coding/mcpext/`、`codemode/` |

## 快速开始

### 构建与运行

需要 Go 1.27 或更高版本。从仓库根目录运行以下命令。

```bash
# 构建 hiro 可执行文件
GOTOOLCHAIN=local go build -o ./bin/hiro ./cmd/hiro

# 启动交互式会话
./bin/hiro
```

首次进入交互式设置时，可以用方向键选择头像，按 Enter 确认，再选择是否分享匿名使用数据。按 Esc 可跳过设置。

| 会话命令 | 用途 |
| --- | --- |
| `/compaction` | 查看或切换上下文压缩策略（`full-summary` / `multi-tier`） |
| `/sprite` | 切换终端角色形象 |
| `/purge` | 管理 DeepSeek 系统提示词。默认模板目录为 `~/.hiro/agent/purge/deepseek/`，参见[示例](examples/purge/) |
| `/exit` | 退出当前会话 |

### 浏览器界面

在目标项目的工作目录中启动。前端已嵌入 hiro，运行和常规 Go 构建都无需 Node.js。

```bash
./bin/hiro web                         # 本机默认打开浏览器
./bin/hiro web --no-open --port 3080   # SSH 或 VS Code 端口转发
./bin/hiro web --continue              # 继续最近一次会话
./bin/hiro web --require-token         # 共享机器上要求使用私密链接
```

首次使用或重启后，直接打开 [http://127.0.0.1:3080/](http://127.0.0.1:3080/)。服务只监听 `127.0.0.1`。远程使用时，在本机运行 `ssh -N -L 3080:127.0.0.1:3080 user@host`，或在 VS Code 的“端口”面板转发 3080。如果本地转发端口不同，打开对应的本地地址。

固定端口默认允许浏览器直接访问。**能连接该端口的本机用户和进程也能浏览服务端目录、切换工作区和控制 Agent**。请勿公开转发端口。共享机器上请加 `--require-token`，首次使用时打开终端打印的完整链接。通过端口转发访问时只替换端口，保留 `#` 后的令牌。

私密链接在同一 Agent 目录和固定端口下保持不变，浏览器会记住已验证的链接。要撤销旧链接，按 Ctrl+C 停止服务，删除 Agent 目录中的 `web/access-<端口>.json`（默认 `~/.hiro/agent/web/access-3080.json`），再用 `--require-token` 启动。`--port 0` 自动选择空闲端口，每次启动都要求使用新的临时链接，仅当前标签页记住令牌。

侧栏「工作区」旁的文件夹加号可添加运行 hiro 的机器上的目录，支持绝对路径和 `~`。在 WSL 下可以直接粘贴资源管理器复制的路径，包括带引号的 Windows 盘符路径（默认挂载点）和当前发行版的 `\\wsl.localhost\发行版名\…`。点击目录可展开历史，用行尾的新建按钮或输入框上方的工作区菜单切换项目。侧栏支持重命名、排序和搜索。移除仅取消收藏，原会话仍可从「未分组」中打开。工作区列表保存在 Agent 目录下的 `web/workspaces.json`，服务启动目录始终可用。

网页沿用 hiro 的模型配置、工具和项目会话。左侧可搜索、恢复历史会话，输入框右下角可以切换模型和支持的思考强度，蓝色数字显示预估上下文用量，点击可查看详情。Enter 发送，Shift+Enter 换行。展开工具行可查看参数和输出。默认允许只读工具，写入、编辑和执行命令需要逐次确认。刷新页面可恢复当前生成进度和待审批项。一个服务的所有标签页共享当前会话，生成或审批期间需先完成或停止操作才能切换会话。

侧栏底部的「设置」也可用 Ctrl / ⌘ + 逗号打开。主题、字号、发送快捷键、思考和工具详情的显示保存在当前浏览器。切换模型、思考强度和压缩策略作用于当前会话。「设为全局默认模型」、自动压缩和自动重试会保存到 Hiro 配置，终端也会使用。

在「设置 → 账号」中登录提供商或填写 API Key。使用 ChatGPT 账号时，选择「OpenAI Codex → 登录」。通过 SSH 或 VS Code 转发端口时，推荐「设备码登录」。授权期间保持设置面板打开，切换设置页或关闭面板会取消登录。凭据保存在运行 Hiro 的主机上，登录完成后模型列表自动更新。

使用官方 DeepSeek API 时，Hiro 在启动或网页登录后从 [模型列表接口](https://api-docs.deepseek.com/zh-cn/api/list-models/) 同步思考档位、默认强度、上下文窗口和单次输出上限。「模型默认」标记服务端的默认档位，手动选择优先。模型信息缓存在 Agent 目录下的 `models-store.json`，4 小时内复用。离线或请求失败时沿用缓存，没有缓存时使用内置配置。

如果运行 Hiro 的用户已在本机 Codex 中用 ChatGPT 登录，可选择「OpenAI Codex → 复用本机 Codex 登录」。Hiro 按请求只读使用 `$CODEX_HOME/auth.json`（默认 `~/.codex/auth.json`），只保存复用开关。登录过期时请先在 Codex 中刷新登录。点击「取消复用」可恢复 Hiro 原有的配置。如果登录只保存在系统钥匙串或另一台电脑上，请使用独立登录。

在「设置 → 模型」中搜索并勾选要显示的模型，也可按提供商整组隐藏。这个选择只影响当前浏览器的模型菜单，已选模型和全局默认值保持不变。「关闭思考」关闭模型的额外推理，对话仍可正常使用。「通用 → 显示思考过程」只影响页面显示。

加载内置 `/purge` 扩展后，在输入框发送 `/purge help` 可查看指令说明，`/purge status` 显示启用状态和模板路径，`/purge deepseek list` 标出当前模板。也可以在「设置 → DeepSeek」切换模板。将 Markdown 模板放进面板显示的目录后点刷新。

网页中的「纯净模式」（Pure Mode）对应配置值 `strict`。模板选择和启用状态分别保存，全局生效。开启后，下一次 DeepSeek 请求将使用所选模板正文和当前工作目录替换默认系统提示词，其他模型不受影响。

新会话默认使用标准模式与「逐次审批」。输入框左下的权限菜单还可选择「只读」「工作区内修改」或「完全访问」。「工作区内修改」仅对当前工作区内的普通文件和新文件自动批准内置 `write`、`edit`，链接、其他写入和执行命令仍需确认。「完全访问」允许当前会话直接执行命令、修改工作区内外的文件，无需逐次审批。仅在可信环境中使用。计划模式限制为只读工具，返回标准模式后恢复之前的权限选择。切换会话会重置模式和权限。

「插件」列出当前工作区已加载的扩展、工具、指令、模板和技能。可在此重新加载本地扩展、调整当前会话的工具列表，或将指令插入草稿。工具开关不改变审批策略。输入 `/` 时，补全菜单用不同图标和颜色区分技能、设置、普通插件和 MCP。进入「插件 → MCP」可筛选 MCP 工具。点击「查看状态」或发送 `/mcp` 可查看服务器状态，尚未配置服务器时会显示配置文件位置。

「自动化任务」支持单次、每天和固定间隔。任务按所选工作区和模型在独立会话中串行运行，限时 30 分钟，仅提供 `read`、`grep`、`find` 和 `ls`，不加载扩展、MCP 或项目配置。提示词保存在 Agent 目录的 `web/tasks.json`，运行会消耗模型额度。关闭浏览器不影响调度，停止服务会中止正在执行的任务。服务重启后，逾期的任务最多补跑一次。同一 Agent 目录仅一个 Web 服务管理任务。移除工作区不会取消已有任务，可在面板中暂停或删除。

在输入框开头键入 `/` 可以搜索指令和技能，方向键选择，Tab 补全，Esc 关闭。网页还支持 `/settings`、`/plugins`、`/tasks`、`/info`、`/shortcuts` 打开对应面板。

输入框的加号可以选取浏览器所在电脑的文件，也可以拖入文件或粘贴截图。输入 `@` 可引用当前工作区内的文件或历史对话，选中后可移除，发送时才读取。历史引用限最近 20 条提问和回答，每条最多 2048 字，不带工具输出和原附件。

每条消息的附件和引用合计最多 8 份，总大小不超过 8 MiB。支持单份 256 KiB 以内的 UTF-8 文本，图片需要模型支持。附件随消息发送给模型并进入会话历史，不会在项目目录生成副本。

「更多」提供快捷键和会话详情。点击对话顶部的标题也能打开详情，重命名会话或将当前提问和回复正文导出为 Markdown。

界面基于 [DeepSeek Harness](https://github.com/deepseek-ai/deepseek-harness) 的布局和组件迁移。开发与测试见 [web/README.md](web/README.md)。

### 跨会话历史检索

项目记忆适合保存长期约定。要找回某次排障时实际运行的命令或当时的报错，可以让 Agent 直接查历史会话。

历史检索**默认关闭**。在原工作目录启动持久化会话，用 `+` 将两个工具追加到默认工具集。

```bash
./bin/hiro --tools +history_search,+history_read
```

也可以在设置的 `defaultTools` 列表中追加 `"+history_search"` 和 `"+history_read"`。临时会话无法使用这两个工具。

启用后，可以用自然语言提问。

> 上次排查内存泄漏时，哪条命令能稳定复现问题？请核对当时的工具输出，只给出命令和证据，不要重新执行。

1. `history_search` 按字面子串搜索，例如“内存泄漏”。结果按时间从新到旧排列，包含片段、`sessionId` 和 `entryId`。
2. `history_read` 用 `sessionId` 和 `entryIds` 回读命中位置附近的原文，配对工具调用和返回结果，区分建议过的命令和实际执行过的命令。

两个工具只访问与当前会话使用**同一存储目录和工作目录**的持久化会话。每个会话只读当前分支，包括常规压缩前仍可见的记录。已删除或替换的内容不会通过历史工具恢复。

首次搜索会触发后台建库，索引保存在会话存储目录的 `.hiro-history/` 下。搜索无需等待建库、升级或增量更新完成，索引不可用或尚未同步时会按需查询 JSONL 原文。

**检索结果可能随下一次请求发送给模型。** 工具会遮盖常见凭据并限制返回长度，但仍可能漏掉敏感信息。请妥善保护原始日志和本地索引。

详见[工具参数、索引维护与性能基准](test/historybench/README.md)和 [SQLite FTS5 对照实验](test/historybench/fts5.md)。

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

# 离线验证历史搜索、原文回读和 SQLite 索引（使用合成会话，无需 API 密钥）
GOTOOLCHAIN=local go test -tags historyfts5 ./coding ./internal/codingagent ./test/historybench -run '^TestHistory' -count=1

# 运行 Session 集成测试（含 WSL2/Linux bwrap 端到端测试）
GOTOOLCHAIN=local go test ./coding/...

# 静态检查
GOTOOLCHAIN=local go vet ./agent/... ./coding/... ./internal/codingagent/...
```

## 致谢

本项目的运行时底座、Provider 抽象、TUI 与会话树设计基于 [Pi-in-Go/PiG](https://github.com/Pi-in-Go/PiG)（遵循 MIT 协议，详见 [LICENSE](LICENSE) 与 [NOTICE](NOTICE)）。
