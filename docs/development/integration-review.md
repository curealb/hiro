# hiro 产品入口与运行时接入审查

审查基线为 `69e2d8b059`，以本地 `pig` 分支的 `1af518d5ef` 为对照。测评部分另读了工作区原有的 `bench/agentre` 未提交改动和配套报告。本轮按需加载与 Skill 发现的改动单列。文中的行号按审查时的文件定位，后续版本可按符号检索。

本次静态审查从 CLI、Web、SDK 和测评入口追踪到工具注册、声明、审批、执行、结果回读与会话切换。重点检查 hiro 新增代码、已有测试的调用方式和用户可见的承诺。未逐行审计全部上游代码。下文按[验收规范](acceptance.md)分别记录按需加载和后续接入的验证结果。

子目录开发说明引用的 `docs/project/CONTEXT.md`、`docs/typescript-to-go-porting.md`、`docs/extension-api-parity.md` 和 `docs/extension-runtime-cells.md` 在此检出中缺失。对照依据为现有 Go 代码、测试、本地 Pi 源码和 Claude Code v2.1.88 源码。

## P1 和 P2 接入结果

以下结果截至 `a1ef34bee4`。用户操作见 [README 的计划审批和文件回滚](../../README.md#计划审批)。旧配置保留原白名单，需在「编程工具 → 计划审批」启用新工具对。

| 优先级 | 已接入的行为与验证位置 | 提交 |
| --- | --- | --- |
| P1 | 普通编程会话的原生文件工具[检查读取版本](../../coding/session_coding_guard_test.go)，在最终写入句柄上复核。终端和 Web 可[预览及回滚](../../coding/session_rewind.go)，外部修改会阻止回滚 | `6cff2d985f`、`c89914d8b2`、`35b4593be6`、`9eecc93459` |
| P1 | [计划控制器](../../internal/codingagent/planmode/managed.go)审批完整草稿。[宿主](../../coding/session_coding_plan.go)绑定当前权限和会话，拦截过期授权。拒绝可修订，取消不视为批准 | `18be27c811`、`f8d9b433f0`、`a1ef34bee4` |
| P1 | [成员协作结果](../../internal/analysis/runner/team_budget.go)受单条及批次预算约束，每个成员独立计量。大结果可按游标分段读取，过期游标被拒绝 | `02ed95c6dc` |
| P1 | [原地更换会话](../../coding/session_memory_hooks_test.go)先取消并等待旧记忆任务结束，再重建更新器和提取游标 | `aec75cd913` |
| P1 | [分析配置](../../internal/analysis/config.go)和[编程工具筛选](../../coding/session_coding_tools.go)约束缓存与回读依赖。单次 CLI 调用提前拒绝无法复用的缓存操作 | `b0964fd3a8` |
| P2 | [Web 分析设置](../../internal/webui/analysis.go)在分析子配置无效时仍返回活动会话，保留磁盘原值直到用户保存 | `2e71b8364d` |
| P2 | [Web 分析页面](../../web/src/Analysis.tsx)在提交失败或重连后按会话重新读取快照。丢弃已执行请求的响应时，浏览器能恢复结果，没有重复 POST | `0e2c5d95d7` |
| P2 | [分析 CLI](../../coding/cli/analysis_mode.go)在模型级和全局思考档位均未指定时采用供应商默认值 | `ac3140fc13` |
| P2 | [后台记忆调度](../../coding/session_memory_hooks.go)优先遵循 SDK 的显式开关。未设置时跟随压缩策略。关闭仅影响后续调度 | `8596295fa7` |

### 后续接入验证

- Go 定向测试和竞态测试覆盖权限、原地替换、记忆任务、成员结果分页、编辑冲突和审批失效。SDK 同 ID 换日志后，直接加载和按需加载的旧计划工具均不能向新会话提交。
- 真实 90×24 终端配合本地模拟供应商，60 项计划可在 5 页内完整查看。拒绝后尝试写入，实际文件未创建。修订并批准后恢复原权限。手动进入、取消无需模型请求。
- 真实 Chromium 和独立 Web 服务验证[计划审批](../../web/tests/plan-mode.test.mjs)、[回滚、配置修复和丢失响应](../../web/tests/panels.test.mjs)。最终 10 项 Web 定向回归还包含工具筛选、嵌套子代理和工作区沙箱。模型响应由本机模拟。
- 此阶段没有调用远端模型或重跑测评。仅在 Linux 验证。回滚范围仅限当前运行会话的原生文件工具。外部进程未受文件锁约束，多文件回滚遇到 I/O 错误可能部分完成。

## 审查基线中的问题（修复前）

以下保留初次审查证据，对应修复见上表。可用 `git show 2f5f2147b2:docs/development/integration-review.md` 查看原始报告。

### 中 · SDK 原地换会话时，滚动记忆可能继续写入旧文件

[`Session.NewSession`、`SwitchSession`、分叉及原地克隆](../../coding/session_ops.go#L46) 和[扩展的原地替换](../../coding/session_extension_replacement.go#L53) 都会进入 [`ReplaceInner`](../../coding/session.go#L1579)。它替换了会话记录，却没有清除原先缓存的更新器和提取游标。

当旧会话已初始化 [`ensureSessionMemoryUpdater`](../../coding/session_memory_hooks.go#L97) 时，更新器仍持有[原 ID 对应的笔记文件](../../coding/session_compaction_memory.go#L13)。新会话达到更新阈值后，[更新器](../../internal/codingagent/memory/session_memory_updater.go#L176)可能从旧文件读取并写回。此问题限于复用同一 `Session` 对象的路径。[Web 切换工作区或会话](../../internal/webui/session.go#L304)使用 Runtime 重建流程，不能据此断言 Web 也会串写。

### 中 · 子代理协作结果没有接入单条和批次输出预算

[主代理的 `tool.Execute`](../../internal/analysis/runner/tools.go#L205) 将文本交给 [`Session.inline`](../../internal/analysis/runner/tools.go#L373)，按 UTF-8 字节近似计量并限制单次和批次输出。[`newMember`](../../internal/analysis/runner/team.go#L223) 给成员追加的 [`memberTool.Execute`](../../internal/analysis/runner/team_scope.go#L24) 直接返回 `agentToolAs` 的文本。

成员读取较长邮箱、任务列表或下级代理结果时，这部分文本没有走相同的预算控制。分析子代理的[样本工具](../../internal/analysis/runner/team.go#L152)仍有独立预算，[模型轮次、团队总轮次](../../internal/analysis/runner/team.go#L228)和[成员权限](../../internal/analysis/runner/team.go#L384)也有检查。未测量具体增加的 token 或费用。

### 中 · Web 分析默认值失效后，设置页无法自行修复

当用户设置文件可解析，但 `analysis` 子项类型错误、工具名无效或限额不合法时，[`GetAnalysisConfig`](../../internal/codingagent/settings_analysis.go#L14) 返回错误。[`getAnalysis`](../../internal/webui/analysis.go#L38) 直接响应 400，首次打开[分析设置页](../../web/src/Analysis.tsx#L404)没有 `data`，只能刷新，无法显示编辑器。相同错误还会阻止该接口返回活动会话快照。

[保存接口](../../internal/webui/analysis.go#L129)仍可接受完整的有效配置。作为对照，普通编程的 [`getCodingTools`](../../internal/webui/coding_tools.go#L37) 会提供安全默认值供编辑，同时保留磁盘上的无效设置。

### 中 · 缓存写入与回读可以被拆开

有两条独立路径会产生当前用户无法使用的缓存 ID。

1. **离线单次调用。** [`analysisArgs.run`](../../coding/cli/analysis_mode.go#L191) 调用一次 `Session.Local` 就关闭会话。[`tool.run`](../../internal/analysis/runner/tools.go#L252) 允许 `cache_result` 接收 `content`，[`contextTool`](../../internal/analysis/runner/context.go#L97) 保存临时内容并返回 ID。[`Workspace.Close`](../../internal/analysis/files.go#L151) 删除临时文件，下一次 CLI 调用拥有新的 [ID 映射](../../internal/analysis/files.go#L138)。[同一个 Session 上连续调用的测试](../../internal/analysis/runner/extended_test.go#L163)不能证明跨进程可回读。具名报告按设计保留。
2. **工具选择。** [Web 的 `selectTools`](../../web/src/Analysis.tsx#L63) 勾选 `cache_result` 时会连带启用 `read_artifact`，随后可以单独取消后者。[`Config.Validate`](../../internal/analysis/config.go#L198) 和[普通编程会话的二次筛选](../../coding/session_coding_tools.go#L111)均未约束这组依赖。此时工具仍提示通过 `read_artifact` 回读，模型在当前工具集合中无法完成这一步。

### 中 · 编辑保护和计划审批仅在特定宿主装配

| 能力 | 已实现的入口 | 日常会话的实际行为 |
| --- | --- | --- |
| 先读后改、外部修改检测和文件回滚 | [`EnableEditGuard`、`RewindFiles`](../../coding/session_edit_guard.go#L16) | CLI 和 Web 的初始化路径没有调用启用函数。[传入子代理的钩子](../../coding/session_coding_tools.go#L120)在[缓存和历史均为空](../../coding/session_edit_guard.go#L82)时直接返回。工作区路径限制仍单独执行。 |
| 进入计划、写计划文件、审批后退出 | [`EnablePlanMode`](../../coding/session_plan_mode.go#L14) 返回 `enter_plan_mode` 和 `exit_plan_mode` | [Web 手动切换](../../internal/webui/controls.go#L34)设置 `ModePlan` 只读策略。[协作工具 `update_plan`](../../internal/analysis/runner/tools.go#L261)校验并展示步骤。两处均未接入计划文件审批。 |

两项启用调用见[压缩基准的专用宿主](../../test/compactionbench/full.go#L167)和单测。基线 [README 的普通会话说明](../../README.md#核心架构)容易让人理解为每次工具调用都有上述保护。

### 低 · 两项设置没有贯穿到所有调用方

- **分析 CLI 的默认思考强度。** [DeepSeek 能力刷新](../../internal/codingagent/deepseek_models.go#L48)保存供应商默认值，[普通会话](../../coding/session.go#L572)会读取，[Web 分析](../../internal/webui/analysis.go#L155)继承当前会话档位。[`setAnalysisModel`](../../coding/cli/analysis_mode.go#L229)在用户未设置模型级和全局档位时直接使用[默认值 medium](../../internal/codingagent/defaults.go#L12)。仅当两种选择经模型支持范围调整后仍不同时，实际请求才会有差异。
- **SDK 的后台记忆开关。** [`SetAutoMemoryHooks(false)`](../../coding/session_memory_hooks.go#L75) 写入布尔值，但 [`TriggerPostTurnMemoryJobs`](../../coding/session_memory_hooks.go#L135) 在 `multi-tier` 下仍会调度任务。调用者无法用这个开关显式覆盖分层策略的默认行为。

### 待复现 · Web 操作失败后可能暂时看不到已生成的结果

**仅为时序推断。** [服务端分析操作](../../internal/webui/analysis.go#L96)在返回错误前也会更新快照。若浏览器先收到结束忙碌的事件，而本地 POST 仍处于 `pending`，[`Analysis` 的刷新逻辑](../../web/src/Analysis.tsx#L378)会跳过 GET。随后 POST 报错或断开，`finally` 清空 `pending`，但它没有列入刷新依赖。页面可能需要手动刷新才能看到最新结果。若忙碌状态稍后变化，自动刷新仍可能成功。没有证据表明结果已丢失。

## 工具发现与按需加载（`2f5f2147b2`）

| 基线现象 | 本轮改动的核对位置 | 验收时应观察的事实 |
| --- | --- | --- |
| PiG 已有 BM25 和延迟工具，[`CreateToolSearchExtension`](../../coding/extension/builtin/toolsearch/tool.go) 默认注册为非活动工具。[MCP 的 `ensureDiscoveryActive`](../../coding/mcpext/extension.go#L835) 已能为配置成 `deferred` 的服务激活搜索。基线没有把 hiro 普通编程的附加工具统一纳入该流程。 | [搜索匹配](../../coding/extension/builtin/toolsearch/search.go)、[启用条件](../../internal/toolcatalog/mode.go#L35)、[编程会话的 `installSearch`](../../coding/session_coding_search.go#L37)与[分析及子代理的工具安装](../../internal/analysis/runner/search.go#L16) | 分别核对初始请求、命中后的下一次请求和真正执行的工具。禁用、被过滤和未授权的工具不能靠搜索恢复权限。 |
| 基线只有普通编程的 [`codingDescription`](../../internal/analysis/runner/coding.go#L55) 附带已启用 Skill ID，分析模式只说明 `source:name` 格式。 | [两种会话共用的 `tool.Schema`](../../internal/analysis/runner/tools.go#L98) 与[执行前检查](../../internal/analysis/runner/tools.go#L274) | 仅列出本会话允许的 ID。禁用项不可加载，由模型请求加载时，用户拒绝后不得发送正文。 |
| 已加载的扩展可[覆盖默认同名工具](../../coding/session_tool_registry.go#L424)。基线的 Web 审批按名称给只读待遇，导致替换的 `read` 也可能继承权限。 | [实际工具绑定](../../coding/session_workspace.go#L75)和[权限引擎](../../internal/codingagent/permissions/engine.go#L160) | [回归测试](../../coding/session_coding_search_test.go#L307)搜索并加载同名替换后，默认模式拒绝一次，计划模式直接拦截，回调执行次数为零。原生 `grep` 正常放行。 |
| MCP 未处理服务端的常驻提示。 | [曝光规则](../../coding/mcpext/extension.go#L214)和[管理器持久化](../../coding/mcpext/config.go#L271) | 仅布尔值 true 生效。显式配置、隐藏和参数兼容检查优先。 |

### 实现对照

本地 Claude Code v2.1.88 的 `src/tools/ToolSearchTool/prompt.ts` 中，`isDeferredTool` 通过 `alwaysLoad`、MCP 标记与 `shouldDefer` 区分常驻和延迟工具。`src/utils/toolSearch.ts` 的 `getToolSearchMode` 处理环境开关和自动阈值。`src/tools/ToolSearchTool/ToolSearchTool.ts` 处理名称和关键词搜索，`src/services/api/claude.ts` 按已发现集合构造请求。

hiro 复用 PiG 的 BM25 索引和会话工具变更记录。模型先看到常驻工具和有序的候选名称。搜索返回可用名称，下一次请求按供应商现有协议声明命中的工具。普通编程会话的 [`codingTools.load`](../../coding/session_coding_search.go#L127) 在同一把锁内重新核对允许范围、合并已激活集合并回读，分析和子代理各有独立的加载集合。这样可用于 DeepSeek 等没有 Anthropic `tool_reference` 的接口。没有为所有模型强加 Anthropic 专用请求字段。

自动模式按当前代理可延迟的 hiro 工具估算，普通会话切换模型时重新判断。MCP 保留 PiG 的独立曝光策略和异步连接时序，工具清单未返回前无法提前知道服务端的常驻提示。SDK 的原有 `ConfigureCodingTools` 保持直接声明。产品入口显式传入 [`builtin.ToolMatcher()`](../../coding/extension/builtin/tool_search_on.go)，避免轻量 SDK 强制链接搜索引擎。

### 按需加载验证

以下数据采集于接入计划审批之前，普通编程当时有 37 个额外工具。增加两个计划工具后的 39 项配置未重新测量请求大小。

- **本地 CLI 对照**。相同的 8 个原生工具和 37 个 hiro 工具，允许搜索入口，使用 `test-faux/faux-1`、`--no-extensions` 和隔离设置。全部加载首轮有 45 个工具，按需模式有 11 个，含 8 个原生工具、派发、等待和搜索。首个系统事件的 `toolsAdded` 数组按紧凑 UTF-8 JSON 重新编码，从 19,661 字节降至 8,559 字节，约减少 56.5%。该值只覆盖工具定义，不能据此推算总费用、答题率或速度。搜索会增加模型往返。
- **模拟供应商和内存 MCP**。[CLI 回环测试](../../coding/cli/coding_search_test.go)核对打印、JSON、交互终端实际发送的工具。[编程请求与恢复](../../coding/session_coding_search_test.go)、[混合 MCP 目录](../../coding/session_coding_search_mcp_test.go)和[分析与子代理](../../internal/analysis/runner/search_test.go)覆盖搜索后执行、并发合并、重配、拒绝、旧记录恢复和父子隔离。MCP 使用内存服务器。已验证新会话仅保留常驻工具、切回旧会话恢复已发现工具。将 hiro 切到全部加载后，要求延迟加载的 MCP 服务仍保留 PiG 搜索入口。旧版 MCP 搜索记录不会被误认作所有 hiro 工具都已被搜索过。
- **DeepSeek Flash 真实 API**。隔离目录，关闭思考，未开放文件或 Shell。第一条请求要求创建并回读合成任务，模型自行发出两个搜索，随后创建和回读同一个 `task-1`。第二条要求派一名只读成员，主代理通过关键词发现工具、创建任务，未在委派消息中写入标题。`spawn_agent` 返回 `agent-1`，三条子代理用量记录属于该 ID，`wait_agent` 返回完成及正确标题。子代理内部逐步声明由模拟请求测试核对。未重跑 AgentRE-Bench。
- **Web**。使用独立离线服务和真实 Chromium。1360×820 设置编程与分析阈值为 17% 和 23%，375×760 刷新后值保留。插件页仅把当前编程会话改为全部加载。三个写入响应均为 200，GET、设置文件与界面一致，101% 被浏览器校验拦截。未使用个人浏览器或已有服务。仓库内 [8 项 Web 会话测试](../../web/tests/coding-agents.test.mjs)和 [4 项面板测试](../../web/tests/panels.test.mjs)通过。前者使用本机模拟供应商和真实请求适配器，覆盖 4 名并发成员分别搜索、累计 40 轮、旧对话恢复，以及工作区内写入和拒绝沙箱外写入。后者使用 Chromium 和离线模型。

## 有意保留的接口差异与额外抽查

- **RPC 与普通会话。** [交互式 CLI](../../coding/cli/main.go#L1564) 和[打印模式](../../coding/cli/print_mode.go#L156)开启 [`cliSessionFactory.codingTools`](../../coding/cli/cli_session_factory.go#L150)，[纯 RPC 工厂](../../coding/cli/rpc_mode.go#L349)未开启。Web 另在 [`app.bind`](../../internal/webui/session.go#L78)装配。既有 [RPC 工具选择测试](../../coding/cli/rpc_tool_flags_test.go#L37)以 Pi 的默认集合为准。定制 Piglet 也有自己的工具范围。
- **子代理、沙箱和授权。** [SDK 子代理](../../coding/session_subagent.go#L64)与[沙箱管理器](../../coding/session_sandbox.go#L10)是单独的宿主接口。日常编程使用 [`ConfigureCodingToolsWithSearch`](../../coding/session_coding_tools.go#L61)和 [`agentTeam`](../../internal/analysis/runner/team.go#L69)，Web 工作区使用 [`SetBoundPermissions`](../../coding/session_workspace.go#L28)。[权限引擎支持会话白名单](../../internal/codingagent/permissions/approver.go#L106)，[浏览器只返回拒绝或允许一次](../../internal/webui/dialog.go#L105)，与逐次审批的交互一致。
- **MCP 与扩展裁剪。** [CLI 扩展工厂](../../coding/cli/builtin_extensions.go#L21)通过 [`builtin.All`](../../coding/extension/builtin/builtin.go#L44)组装扩展。[`pig_strip_mcp`](../../coding/extension/builtin/mcp_off.go)与[`pig_strip_tool_search`](../../coding/extension/builtin/tool_search_off.go)可在构建时移除注册项。[`--no-mcp` 和 `--no-skills`](../../coding/cli/cli_runtime_build.go#L657)还会过滤额外工具。未实际构建各标签组合。
- **历史和记忆。** [跨会话检索](../../coding/session_history.go#L22)需要显式选择，注册表在[初始创建](../../coding/session_tool_registry.go#L369)和[重载新增默认工具](../../coding/session_tool_registry.go#L628)时检查持久化条件。[`search_history`](../../internal/analysis/runner/context.go#L75)只检索当前对话。分层压缩可以从 [TUI](../../internal/codingagent/interactive_commands.go#L509)和 [Web](../../internal/webui/settings.go#L67)切换，[正常回合结束](../../coding/session_recovery.go#L306)有后台记忆任务入口。
- **测评复现范围。** 工作区的[测评程序](../../bench/agentre/run.py#L164)接入无系统提示对照，并在[请求检查](../../bench/agentre/main.go#L134)后比较两组首轮摘要。工作区的普通 CLI 配对报告 `agentre-coding-pair.md`说明临时测评程序未随报告分发。[测评说明](../../bench/agentre/README.md)区分完整 CLI 与 PiG SDK 对照。现有脚本不可直接复现所有历史 CLI 实验，本次未重新跑分。
