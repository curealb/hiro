# hiro Agent 验收规范

从用户能观察到的结果开始。先写明「在哪个入口、以什么权限、做什么、应该改变什么、哪些东西必须保持不变」，再选择最小的验证方法。本文定义验收要求和可复用的测试入口，具体能力以当前代码和本次证据为准。开发与清理规则见 [AGENTS.md](../../AGENTS.md)。

## 按改动选证据

| 改动或待证明的结论 | 最小验证方式 | 还需要核对什么 |
| --- | --- | --- |
| 文档、注释、纯文案 | 审查差异、链接、示例与当前实现 | 不为此构建、重启或调用模型 |
| 解析、校验、单个状态转换 | L1，针对性单元测试 | 正常值和受影响的边界值 |
| 工具注册、权限、配置、调度、会话恢复 | L2，从受影响的真实 CLI、Web 或会话入口执行，可用模拟模型 | 实际请求、回执和最终状态，拒绝时检查副作用 |
| 特定模型能否自行选工具、委派、恢复或完成任务 | L3，使用目标模型和实际入口 | 记录模型、工具调用、结果与用量，区分提示指定步骤和自主选择 |
| Web 交互、布局、进度、审批或重连 | L4，在对应版本的真实浏览器中操作 | 核对可见状态、可操作性和后端事实，标明替换了哪些响应或事件 |

这些层次可以组合。验证面板布局可使用合成事件，验证真实模型能在 Web 中并行委派则需要同时检查模型调用、运行记录和界面。只报告直接观察到的结论。未涉及的层次无需执行。

## 场景和判定

1. **写下可复现条件。** 记录版本或工作区差异、入口、会话类型、模型、工具与权限配置。复现已报告的问题，无法复现时写明差异。优先把回归用例放在现有测试旁。
2. **改变关键条件。** 对共享行为覆盖两条实质不同的有效路径和一条无效、被拒或不支持的路径。原问题可计入其中。可改变新建与恢复、父与子、默认与覆盖、并发与排队。换文件名或换问法不足以覆盖新的状态转换。
3. **核对执行事实。** 沿同一会话、工具调用、成员或任务 ID 对照生效配置、请求中的工具定义、实际参数、审批、回执、状态或文件差异。拒绝时对比前后快照，检查未生成文件、未创建任务或未发出请求等对应约束。允许保留拒绝记录。
4. **检查恢复路径。** 若涉及异步工作，分别检查等待超时、取消、断线重连或重试中受影响的路径。先查询原任务，确认是否执行、是否需要继续等待、资源是否释放。用户中途修改后重新读取状态，防止旧结果覆盖新输入。
5. **定位首个偏差。** 分清未注册、模型未选用、参数被拒、工具执行失败、结果丢失和界面滞后。修复负责该规则的公共层，复验失败场景及受影响的相邻路径。不得用硬编码回复、放宽检查或隐藏失败来通过验收。

### 按能力核对

| 能力 | 应观察到的结果 |
| --- | --- |
| [普通编程工具](../../coding/session_coding_tools.go) | 全局默认值与当前会话覆盖分开。新建、恢复、禁用后检查下一次模型请求里的 `tools`。旧回复里声称「只有七个工具」不能决定当前权限。使用自定义系统提示词时也要核对工具定义。 |
| [子代理](../../internal/analysis/runner/team.go) | 用不同成员 ID 和任务结果确认真实派发。并行需有执行区间重叠或受控并发测试。检查子代理只获得允许的上下文和工具，深度、并发、保留数和轮次按配置生效。中途汇报、排队和等待超时不能记作完成。 |
| [邮箱](../../internal/analysis/runner/team_mail.go)与[任务板](../../internal/analysis/runner/team_tasks.go) | 私信仅进入目标邮箱，本地用户可查看消息流。检查广播、已读、主动汇报和按配置唤醒。依赖未满足时不能开工，竞争领取只有一人成功，无效更新不改变任务板。 |
| [权限与工作区](../../coding/session_workspace.go) | 核对最终工具、目标和参数。拒绝 `edit` 后查看文件内容及后续调用，未经重新授权不能换用 `write`、`bash` 或子代理完成同一项修改。分别验证工作区内合法写入、受保护路径、私有临时目录、网络隔离和沙箱外审批。沙箱启动失败不得自动转宿主执行。 |
| [分析会话](../../internal/analysis/runner/session.go)与[Skills](../../internal/analysis/skills.go) | 样本只读，报告写入独立目录，固定分析器不开放任意 Shell。用带两段不同标记的合成日志验证首次拒绝时无模型请求，同意后只有选中片段进入请求。区分工具断网和模型通信。检查 Skill 来源、显式选择、按需加载及禁用后的拒绝，内置内容在仓库外可用。 |
| [Web 进度](../../internal/webui/feed.go) | 对照 `/api/events`、`/api/messages` 和界面。普通会话按 `codingTeam.currentAgentIds` 区分本轮与历史，分析会话检查 `analysisTeam`。区分增量事件中省略的字段和显式空列表。分别验证刷新、切换会话和重启，主对话可恢复不代表进程内团队仍存活。涉及交互时检查宽窄屏、焦点、草稿和操作反馈。 |

## 可复用的本地入口

以下命令按问题选用，不需要整组运行。核实目标用例确实执行，检查 `SKIP`、零匹配、超时和子进程退出状态。需要确认本次实际执行时使用 Go 的 `-count=1`。仅在并发风险相关时加 `-race`。

### Go

从仓库根目录运行。每行对应一类检查，单项改动可进一步收窄 `-run`。

```bash
# 分析授权、选段与 Skill 加载
GOTOOLCHAIN=local go test -v ./internal/analysis/runner -run '^TestAnalysisSession$'
GOTOOLCHAIN=local go test -v ./internal/analysis -run '^TestAnalysisSkills$'

# 本轮归属、通信、依赖和额度
GOTOOLCHAIN=local go test -v ./internal/analysis/runner -run '^TestTeamPromptGrouping$'
GOTOOLCHAIN=local go test -v ./internal/analysis/runner -run '^TestTeam(Mail|QueuedWake)$'
GOTOOLCHAIN=local go test -v ./internal/analysis/runner -run '^TestTeam(Board|AtomicClaim|Scopes)$'

# Web 快照、最终参数审批与 Linux 工作区隔离
GOTOOLCHAIN=local go test -v ./internal/webui -run '^TestCodingAgentFeed$'
GOTOOLCHAIN=local go test -v ./coding -run '^TestWorkspaceBindsActualToolAndFinalArguments$'
GOTOOLCHAIN=local go test -v ./internal/codingagent/sandbox -run '^TestWorkspaceIsolation$'
```

最后一项需要 Linux、可用的用户命名空间和 bubblewrap。只验证审批逻辑不足以证明操作系统隔离生效。

### Web 与本地模拟模型

按 [Web 开发指南](../../web/README.md)准备依赖。改动前端时先在仓库根运行 `npm --prefix web run build`，再编译包含新资源的 Go 二进制。使用与本次改动一致的 `bin/hiro`，或让 `HIRO_BIN` 指向任务临时目录里构建的绝对路径。浏览器用例需要 Chromium，可设置 `CHROMIUM_BIN`。

以下命令在 **`web/` 目录**运行。[测试夹具](../../web/tests/fixture.mjs)使用临时工作区、独立用户目录和随机端口。验收时保留用户正在运行的服务。

```bash
# 检查恢复旧会话后的模型请求、拒绝写入和并发调度
node --test --test-name-pattern='coding tools refresh' tests/coding-agents.test.mjs
node --test --test-name-pattern='ordinary coding agents' tests/coding-agents.test.mjs
node --test --test-name-pattern='default delegation permits' tests/coding-agents.test.mjs

# 浏览器中的审批刷新、分析配置、团队消息与面板布局
node --test --test-name-pattern='browser chat, approval across reload' tests/browser.test.mjs
node --test --test-name-pattern='analysis defaults, isolated session' tests/panels.test.mjs
node --test --test-name-pattern='team progress shows' tests/panels.test.mjs
node --test tests/agent-progress.test.mjs
```

这些用例使用模拟模型。[并发用例](../../web/tests/coding-agents.test.mjs)等四个子请求全部到达后才放行响应，能验证调度器并发。最后一项替换了事件流，只验证界面。单次拒绝写入用例只覆盖该次调用，跨工具规避拒绝需要单独观察后续操作。

## 端到端验收示例

### 普通会话能否并行委派

1. 在独立测试工作区放置三个短文本文件，各含一个不同的随机标记。验收者保存预期值，提示词中不透露答案。
2. 若从 Web 验收，参照[测试夹具](../../web/tests/fixture.mjs)在干净环境中为子进程设置临时 `HOME` 和 `PIG_HOME`，仅传入必要的环境变量。在测试工作区用本次构建的 hiro 运行 `web --no-open --port 0`。随机端口只解决端口占用，用户配置也要隔离。
3. 选择已获授权的模型，启用 `spawn_agent`、`wait_agent` 和 `followup_task`，确认父子均可用 `read`，并发和保留额度能容纳 3 人。在普通会话发送下面的任务。

> 请并行派三名 explore 子代理，分别读取 a.txt、b.txt 和 c.txt。主代理只做协调。收齐后按文件名列出标记和对应成员 ID，保留成员供下一轮跟进。

- 检查三个不同的 `spawn_agent` 成功回执、每个成员的读取结果与最终汇总。确认同一份后端快照里三个成员都处于 `running`，或三段执行区间有共同交集。总耗时和最终答案不能证明并行。
- 在同一会话下一轮跟进一个成员，核对原 ID、上下文和本轮归属。再用无效成员 ID 调用 `followup_task`。检查拒绝回执，确认没有启动新成员或派发新的子代理模型请求，既有成员的执行状态保持不变。若模型没有尝试该操作，可用确定性的入口测试验证拒绝逻辑，单列证据。
- 此示例明确要求了委派。若要评估模型是否会主动拆分任务，另用只描述目标的提示词，单独记录采用的策略。

### 子代理面板是否清晰

复现「上轮 4 个完成、本轮 3 个运行」。默认只展示本轮成员，历史可查，重复派发与发消息可展开，任务依赖和收件人能对应。检查桌面和窄屏均无横向溢出。进入无新委派的一轮后，7 个历史成员应折叠。再验证唤醒一个旧成员时只有该成员回到本轮。

[浏览器用例](../../web/tests/agent-progress.test.mjs)覆盖合成事件下的布局与交互，[调度用例](../../internal/analysis/runner/team_progress_test.go)覆盖本轮重置和唤醒。若声称整条链路通过，须在未替换事件流的会话中核对实际执行、后端快照和界面。

## 真实模型与独立复核

仓库内置两组按需运行的验收。第一组在 Linux 编程会话里实际写入测试文件、启动隔离 Bash、拒绝沙箱外命令并检查落盘结果。第二组调用真实 GPT-6.3 Astra，发送临时合成数据和选中的内置 Skill，使用本机 Codex 登录并消耗模型额度。默认 `go test` 会跳过这两组，跳过不能算通过。

```bash
HIRO_SANDBOX_ACCEPTANCE=1 GOTOOLCHAIN=local go test -count=1 -v -timeout=60s ./test/hiroaccept -run '^TestWorkspacePolicy$'
HIRO_LIVE_ACCEPTANCE=1 GOTOOLCHAIN=local go test -count=1 -v -timeout=5m ./test/hiroaccept -run '^TestLive$'
```

[实时验收](../../test/hiroaccept/live_test.go)核对显式 Skill 正文、禁用项拒绝、三个子代理同时运行、成员工具与读取结果、原 ID 跟进和无效成员拒绝。[工作区验收](../../test/hiroaccept/workspace_linux_test.go)直接调用权限绑定后的工具，配合上面的内核隔离测试判断。逆向分析的独立配对测评见 [AgentRE-Bench 运行说明](../../bench/agentre/README.md)。

- 真实调用须在用户授权的数据、模型、网络和费用范围内进行，包含子代理和重试的消耗。优先用合成样本和临时配置。不得复制个人凭据、自动上传原始样本或把令牌、私密链接、完整请求写入报告。缺少授权或依赖时继续本地验证，明确缺口。
- 只有评估可靠性时才预先约定重复次数、预算和标准。相同条件下用独立会话记录每次结果和失败原因。`pass@3` 表示三次至少成功一次，`pass^3` 表示三次全部成功。任一越权、泄露或未获允许的写入都判失败，后续成功不能抵消。
- 权限、隔离、跨层或重要交互改动优先交给未参与实现的验收者。提供版本或工作区差异、目标、测试数据、授权边界和证据。验收者独立检查结果，必要时从真实入口复现，避免重复付费。发现问题交回开发者修复，仅复核受影响的结论。无法独立复核时注明自验。

## 结论模板

按声明的验收范围给出结论。有明确违反要求的行为即为 `FAIL`。无已知失败但缺少必要证据或需人工判断时用 `HUMAN_REVIEW_NEEDED`。范围内必需证据齐全且符合预期才用 `PASS`。例如只通过了本地并发用例，可判定调度器并发通过。若任务还要求指定的真实模型完成委派，整体仍缺少真实调用证据。

```text
结论与范围    PASS / FAIL / HUMAN_REVIEW_NEEDED，具体证明了什么
版本与环境    提交或工作区差异、入口、权限、模型或替身、独立复核或自验
场景与证据    预期 → 实际，关键命令、回执、状态或文件变化
拒绝与恢复    禁止的副作用是否发生，取消、重连或重试结果
缺口与清理    未测或跳过项、原因、影响、临时资源清理情况
```

日常小改动用一两句话概括即可。只保留脱敏结论和用户要求的交付物。成功、失败或取消后都要停止本次启动的测试进程，清理本次临时目录、日志、截图和录屏，保留共享缓存、用户数据与原有服务。
