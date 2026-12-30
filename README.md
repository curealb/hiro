# hiro

hiro 是用 Go 实现的多智能体编程与本地静态分析工具，提供终端和 Web 两种入口。你可以让多个子代理并行读代码、共享发现并协作完成修改，也可以在独立的只读会话中检查 ELF、PE、反编译文本和日志。

[快速开始](#快速开始) · [编译与启动](#编译与启动) · [只读分析](#本地只读分析) · [工具与子代理](#编程工具与子代理) · [计划审批](#计划审批) · [文件回滚](#编辑保护和文件回滚) · [工作区沙箱](#工作区沙箱) · [Web](#浏览器界面) · [核心架构](#核心架构) · [开发与测试](#运行测试与静态检查)

| 想做什么 | 从哪里开始 |
| --- | --- |
| 修改项目、运行测试 | 打开普通编程会话，在 Web 中按需选择[工作区权限](#权限和计划模式) |
| 先审阅方案再动手 | 在交互终端输入 `/plan`，或在 Web 选择「计划模式」 |
| 并行排查多个模块 | 为[子代理](#子代理通信与共享任务)分配任务，通过收件箱和任务列表同步进度 |
| 离线查看二进制或日志 | 使用 `hiro analysis --tool` 在本机执行一次只读操作，无需模型账号 |
| 让模型协助分析样本 | 用 `hiro analysis` 或「插件 → 分析」开启独立会话，首次发送片段前确认 |

## 快速开始

### 编译与启动

安装 [Go 1.27.5](.go-version)，在仓库根目录执行对应平台的命令。可执行文件内置 Web 静态资源、分析 Skills 和 DeepSeek 提示词。使用仓库已有的前端资源时无需安装 Node.js。

**Linux 或 WSL（Bash）**

```bash
GOTOOLCHAIN=local go build -o ./bin/hiro ./cmd/hiro
./bin/hiro web --no-open --require-token
```

**Windows（PowerShell）**

```powershell
go build -o ./bin/hiro.exe ./cmd/hiro
.\bin\hiro.exe web --no-open --require-token
```

打开终端打印的私密链接。默认监听 `127.0.0.1:3080`，端口被占用时在启动命令末尾加 `--port 0` 自动选择空闲端口。在「设置 → 账号」登录或填写 API Key，选择模型后即可开始对话。

只用终端时，Linux 或 WSL 运行 `./bin/hiro`，Windows 运行 `.\bin\hiro.exe`。

**在 Linux 或 WSL 同时编译两个平台**

安装 GNU Make 后，按需选择一条命令。

| 命令 | 生成的程序 |
| --- | --- |
| `make build` | 当前 Linux 架构的 `bin/hiro` |
| `make windows` | Windows x64 的 `bin/hiro.exe` |
| `make build windows` | 同时生成以上两个文件 |

在 WSL 里直接运行 `go build` 默认生成 Linux 程序，即使输出文件名以 `.exe` 结尾。要在 Windows 上运行，请复制交叉编译生成的 `bin/hiro.exe`。没有 Make 时，可在 Bash 中执行等价命令。

```bash
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -o ./bin/hiro.exe ./cmd/hiro
```

<details>
<summary>修改前端、Skills 或提示词后如何重新编译</summary>

修改 Web 前端时，使用仓库指定的 [Node.js 24.22.2](.node-version) 更新静态资源。

```bash
npm --prefix web ci
npm --prefix web run build
```

然后按上面的平台命令重新编译并重启 hiro。提交前端修改时，一并提交 [internal/webui/dist/](internal/webui/dist/) 的变化，供 Go 通过 `go:embed` 嵌入。Git 会忽略 `bin/` 下的本地程序和 `web/node_modules/`。

只修改[内置 Skills](internal/analysis/skills/) 或 [DeepSeek 提示词](#deepseek-提示词)时，直接重新编译 Go 程序即可。

</details>

### 在终端使用

```bash
# 打开编程会话，用 /login 登录，/model 选择模型
./bin/hiro

# 离线检查刚构建的二进制，无需模型账号
./bin/hiro analysis --tool binary_info --args '{"path":"hiro"}' ./bin
```

两条命令可独立运行。在 Linux 上，第二条命令会列出 hiro 自身的 ELF 架构和节信息。

### 体验一次并行协作

打开 hiro 仓库所在的工作区，在普通会话中发送下面的任务。

> 请并行派三名 explore 子代理，分别检查 `go.mod` 的 Go 版本、`web/package.json` 的测试命令和 `internal/analysis/skills` 下的内置技能。主代理只协调，收齐后按成员 ID 列出结论和文件依据。

展开「子代理」查看本轮的三个成员、各自使用的工具和结果。继续让其中一个成员补充证据，观察「本轮」和「历史」的变化。每个子代理会单独调用模型并消耗额度。若协作工具未启用，请检查「插件 → 编程工具」。

以下命令均从仓库根目录运行。处理其他项目时，可在目标目录用 hiro 的绝对路径启动，或在 Web 中添加工作区。

<details>
<summary>终端命令与配置目录</summary>

首次设置时用方向键选择头像，按 Enter 确认，再选择是否分享匿名使用数据。按 Esc 可跳过设置。

| 命令 | 用途 |
| --- | --- |
| `/login`、`/model` | 登录提供商、选择模型 |
| `/settings`、`/hotkeys` | 调整发送和排队偏好、查看当前快捷键 |
| `/plan`、`/plan cancel` | 进入只读规划，或放弃本次计划审批 |
| `/rewind` | 列出当前会话的[文件检查点](#编辑保护和文件回滚) |
| `/compact [摘要要求]` | 立即压缩当前上下文，可为本次摘要补充要求 |
| `/compaction` | 选择压缩策略，支持 `full-summary`（默认）和 `multi-tier` |
| `/purge status` | 查看 [DeepSeek 提示词](#deepseek-提示词)的启用状态和模板路径 |
| `/sprite` | 切换终端角色形象 |
| `/exit` | 退出会话 |

用户设置保存在 `<AgentDir>/settings.json`，项目设置位于 `<工作区>/.hiro/settings.json`。`<AgentDir>` 默认为 `~/.hiro/agent`，可用 `PIG_CODING_AGENT_DIR` 指定。使用 `HIRO_HOME`、`PIG_HOME` 或 `XDG_CONFIG_HOME` 时，参见[配置根目录的查找顺序](internal/configroot/configroot.go)。

在交互式 CLI 的 `/settings` 搜索 **Send shortcut** 和 **While running**，用 Enter 切换。两项设置保存在用户配置中，和 [Web 输入偏好](#发送与换行) 分开保存。组合键需要终端能区分修饰键。部分旧终端把 Ctrl + Enter 和 Ctrl + J 都编码为换行符，选择 Ctrl + Enter 发送时，两者都会发送。

</details>

## 本地只读分析

`hiro analysis` 支持 ELF、PE、通用二进制、UTF-8 反编译文本和日志。请将待分析文件放在单独目录中，工具使用相对路径读取普通文件，不跟随符号链接。分析会话有独立的消息历史和工具列表，不继承普通会话的 Shell、编辑工具、MCP、自动加载的技能或项目提示词。

[终端用法](#在终端中分析) · [Web 配置](#在网页中分析) · [工具清单](#工具清单) · [Skills 与本机来源](#分析-skills)

| 使用方式 | 数据范围 |
| --- | --- |
| `analysis --tool` | 只调用一次本机工具，不启动模型，不查询外部服务 |
| CLI 或 Web 分析会话 | 每个新会话首次请求模型前需确认。模型可接收问题、本次对话、所选 Skill 正文、工具片段和分析结果 |
| 可选的外部资源 | 默认关闭。启用后，每次向 MCP 或搜索服务发送查询前，单独确认目的地和参数 |

**原始文件不会自动作为附件上传，但短文本可能完整出现在工具片段中。** 请先移除无关的敏感文件。发送图片预览和模型主动请求加载 Skill 都需要单独确认。

### 在终端中分析

将选项放在样本目录前。以下命令各自独立，文件名按实际样本替换。

```bash
# 离线查看文件结构、截取日志、跨文件查找或比较前 512 字节
./bin/hiro analysis --tool binary_info --args '{"path":"program"}' ./samples
./bin/hiro analysis --tool log_view --args '{"path":"app.log","startLine":20,"lines":30}' ./samples
./bin/hiro analysis --tool search_files --args '{"query":"timeout","depth":3}' ./samples
./bin/hiro analysis --tool compare_files --args '{"path":"a.bin","otherPath":"b.bin","length":512}' ./samples
```

```bash
# 用当前模型和内置 Skill 完成一次分析
./bin/hiro analysis --skill builtin:log-analysis ./samples "按行号整理 app.log 的异常时间线"

# 省略问题进入交互模式，只启用指定工具
./bin/hiro analysis --tools ls,read,grep,save_report ./samples
```

* `--model provider/id` 指定模型。分析 CLI 依次采用模型单独设置、全局设置、供应商默认思考档位，均未指定时使用 `medium`，最终限制在模型支持的档位内。
* `--tools` **替换**本次工具列表，`--tools ""` 禁用全部工具。
* 交互时用 `/tools`、`/skills` 查看列表，用 `/skill builtin:analysis-report 整理已核实的结论` 调用技能，用 `/exit` 结束会话。手动调用技能需要启用 `load_skill`。

### 在网页中分析

1. 在「插件 → 分析」填写服务端的样本目录，点击「开始分析」。会话沿用开始时选定的模型和资源限制。
2. 需要临时调整时，打开「会话配置」，按组或逐项选择工具和 Skills，点击「应用到本次会话」。
3. 输入问题。需要指定 Skill 时，在「手动调用技能」中选择一项再发送。

各标签页共享当前分析会话。结束分析、切换主会话或停止服务会清除分析对话和临时选择。

如果用户设置文件可解析但分析配置无效，「设置 → 分析」会显示警告和可编辑的默认值，点击保存后才覆盖旧配置。分析请求断线或报错时，页面会重新读取对应会话的状态，不自动重发任务。

要为新建的 CLI 和 Web 分析会话**设置全局默认值**，在「设置 → 分析」选择工具和 Skills，调整读取限制、子代理配额和外部服务地址，点击「保存全局默认值」。配置写入用户 `settings.json` 的 `analysis` 字段，项目配置无法覆盖。

### 工具清单

分析模式有 41 项工具，新配置默认开启 22 项。协作、后台任务和外部资源等 19 项按需开启，已有配置保留原选择。

<details>
<summary>分析工具与默认开关</summary>

| 用途 | 默认启用 | 按需开启 |
| --- | --- | --- |
| 目录与文本 | `ls`、`directory_tree`、`find`、`read`、`read_many`、`grep`、`search_files`、`log_view` | — |
| 文件与二进制 | `file_info`、`binary_info`、`hex_view`、`strings_view`、`compare_files`、`view_image` | — |
| 受限任务与报告 | `save_report` | `exec_command`、`write_stdin`、`apply_patch` |
| 上下文与技能 | `search_history`、`compact_context`、`cache_result`、`read_artifact`、`update_plan`、`request_user_input`、`load_skill` | — |
| 子代理协作 | — | `spawn_agent`、`wait_agent`、`list_agents`、`send_message`、`read_mailbox`、`followup_task`、`interrupt_agent`、`close_agent` |
| 共享任务 | — | `task_create`、`task_get`、`task_list`、`task_update` |
| 外部资源 | — | `list_mcp_resources`、`list_mcp_resource_templates`、`read_mcp_resource`、`web_search` |

</details>

**样本和报告分开存放。** `save_report` 在 `<AgentDir>/analysis/<随机目录>/` 下新建 `.md` 或 `.txt`。报告和临时片段可用 `read_artifact` 按本次会话的 ID 分段回读。正常关闭时清理自动暂存的片段，保留显式保存的报告。

`cache_result` 需要同时启用 `read_artifact`。单次 `analysis --tool` 调用结束就会关闭会话，不能使用这两个工具。需要分段回读时请在同一分析会话内操作，跨会话保留结果请用 `save_report`。

<details>
<summary>读取范围、上下文与原生分析器</summary>

* 行号从 1 开始，字节偏移从 0 开始。查找使用字面量。`read_many` 一次最多读取 12 个文件。`search_files` 最多检查 256 个文件、共 16 MiB，跳过大于 2 MiB 的文件。`compare_files` 只比较指定区间。

* `search_history` 只查本次分析对话。`compact_context` 用摘要替代模型上下文中的较早轮次，界面保留原记录。`cache_result` 可暂存文本或按调用 ID 保存工具结果。单次和整批输出预算按 UTF-8 字节保守估计。

* 内置分析器在 Go 进程内只读访问样本，不执行样本，不发起网络请求。Linux 上可给 `binary_info` 传入 `"native":true`，以固定参数调用 `readelf` 或 `objdump`。

* 原生分析需要 `/usr/bin` 下的 `prlimit`、支持 `--ro-bind-fd` 的 `bwrap` 和对应分析器。子进程断网、只读，隔离不可用时直接报错。内存和文件大小限制针对原生子进程。

</details>

<details>
<summary>后台任务、报告修订与子代理</summary>

* `exec_command` 和 `write_stdin` 配对启用。前者按 `operation` 和 `path` 运行已启用的固定分析器，后者按任务 ID 轮询或用 Ctrl+C 取消。不提供任意 Shell、交互终端或自定义命令行参数。

* `apply_patch` 依赖 `save_report`，以本会话报告 ID 和精确匹配的 `@@` 差异块创建修订版。原报告保持不变，样本和自动暂存的片段不可修订。

* 子代理共用当前模型和并发上限，额外消耗模型额度。[子代理限制](#子代理限制)单独配置。子代理只能使用已启用的只读样本工具和协作工具，不能联网或写报告。

* 请在本轮结束前等待任务完成。轮末取消未完成的子代理任务和后台分析任务。已完成的子代理可继续跟进，调整会话工具或技能会清空子代理。

```bash
./bin/hiro analysis --tools spawn_agent,wait_agent,close_agent,search_files,read,save_report ./samples \
  "分别委派两个子代理核对 client 和 server 目录下的日志，等待结果后保存 summary.md"
```

</details>

<details>
<summary>配置只读 MCP 资源与联网搜索</summary>

在「设置 → 分析 → 外部服务」添加可信的 Streamable HTTP MCP 服务，或支持 JSON 响应的 SearXNG 搜索端点（通常以 `/search` 结尾）。仅接受 HTTPS 或本机回环 HTTP，URL 中不能含凭据、查询参数或片段。

在「分析工具 → 外部资源」启用对应工具。分析会话只能选择已配置的服务。MCP 仅读取资源列表、模板和文本资源，不运行服务端工具或本地 stdio 命令。

</details>

### 分析 Skills

[8 份内置 Skills](internal/analysis/skills/) 随 Git 分发，构建时通过 `go:embed` 嵌入 hiro。修改正文后需重新构建。默认启用内置来源，正文按需加载。

<details>
<summary>按用途查找 Skill，或引用本机目录</summary>

| 用途 | 内置 Skill |
| --- | --- |
| 识别结构和比较二进制 | [binary-overview](internal/analysis/skills/binary-overview/SKILL.md)、[elf-analysis](internal/analysis/skills/elf-analysis/SKILL.md)、[pe-analysis](internal/analysis/skills/pe-analysis/SKILL.md)、[binary-comparison](internal/analysis/skills/binary-comparison/SKILL.md) |
| 阅读代码、反编译文本和日志 | [code-scout](internal/analysis/skills/code-scout/SKILL.md)、[decompiled-reader](internal/analysis/skills/decompiled-reader/SKILL.md)、[log-analysis](internal/analysis/skills/log-analysis/SKILL.md) |
| 整理证据和结论 | [analysis-report](internal/analysis/skills/analysis-report/SKILL.md) |

要引用本机 Skill，先选择来源，再勾选具体条目。hiro 读取来源目录直接子目录中的 `SKILL.md` 说明，按需加载正文，不执行附带脚本。调用时使用 `来源:名称` 区分同名技能，例如 `builtin:log-analysis`。

| 可选来源 | 目录 |
| --- | --- |
| `codex` | `$CODEX_HOME/skills`，默认 `~/.codex/skills` |
| `agents` | `~/.agents/skills` |
| `hiro` | `<AgentDir>/skills` |
| `project` | 当前工作区的 `.agents/skills`，与样本目录独立 |

</details>

## 编程工具与子代理

普通会话的子代理有独立上下文，接收分派内容、后续消息和工具结果。父会话的完整对话不会自动传给子代理。

| Web 入口 | 生效范围 |
| --- | --- |
| 设置 → 编程工具 | 保存到用户 `settings.json` 的 `codingTools` 字段。新开的普通 CLI、Web 会话读取这套默认值 |
| 插件 → 编程工具 | 调整当前会话，或载入全局默认值后再应用。可选模型、子代理权限、工具、技能来源、资源限额和外部服务 |
| 插件 → 编程工具 → 手动调用技能 | 将明确选择的 Skill 正文和任务发到当前聊天并记入历史。模型自行请求 `load_skill` 时另行确认 |
| 插件 → 工具 | 开关原有的 `read`、`grep`、`find`、`ls`、`write`、`edit`、`bash` 等工具 |

普通编程会话可选 39 个额外工具，其中 37 个来自[工具清单](#工具清单)，另外两个用于[计划审批](#计划审批)。4 个同名文件工具沿用原生实现。新配置默认开启 12 个协作工具、`update_plan`、`request_user_input`、`load_skill` 和计划审批工具对。已有工具白名单保持原样。

### 工具按需加载

编程和分析会话默认按需加载。启用工具决定可用范围，加载方式决定何时把参数定义发给模型。普通编程保留已选原生工具、`spawn_agent` 和 `wait_agent`。独立分析还保留基础样本查看、产物读取与报告保存工具。只有存在可延迟工具时才需要额外的搜索入口。每个子代理独立加载，仍受角色、深度和父会话选择限制。

例如让模型创建共享任务并回读。它先从 `tool_search` 的名称清单选择工具，传入 `{"query":"select:task_create,task_list"}`，下一次模型请求带上两个工具的完整定义，再分别执行创建和回读。也可按单个名称、关键词、`+必需词` 或 `mcp__服务名` 前缀搜索。默认最多返回 5 项，可用 `max_results` 调整，也兼容 `limit`。搜索只加载定义，执行时仍检查权限、沙箱和必要的用户确认。

在「设置 → 编程工具」和「设置 → 分析」分别修改全局默认值。在插件页的编程工具或分析会话配置中临时覆盖。对应用户 `settings.json` 的 `codingTools.toolSearch`、`analysis.toolSearch`，均为字符串。

| 值 | 行为 |
| --- | --- |
| `""` 或省略 | 跟随环境变量 `ENABLE_TOOL_SEARCH`，环境未设置时按需加载 |
| `"true"` 或 `"auto:0"` | 总是按需加载可延迟工具 |
| `"false"` 或 `"auto:100"` | 直接声明已启用的 hiro 工具 |
| `"auto"` 或 `"auto:N"` | 工具名称、说明和参数总字节数按约 4 字节一个 token 估算。达到模型窗口的 N% 时启用，默认 10%，未知窗口时直接声明 |

```bash
ENABLE_TOOL_SEARCH=auto:5 ./bin/hiro
./bin/hiro --tools read,tool_search,task_create,task_list -p '创建一条标题为 verify 的任务，再列出任务'
```

- 严格的 `--tools` 白名单要包含 `tool_search` 才能搜索。省略它、显式排除它、同名自定义实现占用入口或构建时裁剪搜索模块，都会让选中的 hiro 工具直接声明。`--no-extensions` 仍可使用 hiro 自身的发现入口。纯 RPC 与自定义 Piglet 保留各自的工具配置。
- 重新打开编程会话时恢复已加载且仍允许的工具。旧版全量声明不会被当作搜索记录。搜索结果和工具定义可在自定义系统提示词下使用。手动调用 Skill 保持独立，搜索 `load_skill` 不会发送 Skill 正文。
- 普通编程会话的 MCP 仍按服务和单工具的 `exposure` 配置运行。未显式配置时，服务器可以通过 `_meta["anthropic/alwaysLoad"] = true` 请求常驻，异步连接完成后才可用。独立分析只提供受控的 MCP 资源读取。

### 子代理通信与共享任务

在聊天区展开「子代理」或「团队协作」，可以查看消息的发送方、接收方、时间和已读状态，以及每个任务的负责人、依赖和结果。分析会话有独立的团队面板。

> 请创建两个共享任务，先检查测试入口，再核对测试覆盖范围。让第二个任务依赖第一个。派两名只读子代理分别领取，第一名完成后私信第二名，并向主代理汇报。收齐结果后列出证据。

成员通过私信协作或向主代理主动汇报。私信默认会唤醒已完成的成员，广播只投递消息。刷新浏览器可以继续查看团队。团队状态保存在当前进程的会话内存中，重启服务后需要重新派发。

<details>
<summary>消息投递、任务依赖与等待结果</summary>

- **私信和广播**。用 `send_message` 向指定 ID 发送消息，例如 `{"id":"agent-2","message":"测试入口在 web/tests"}`。发给 `parent` 可主动汇报给主代理，发给 `*` 会广播给发送者以外的当前成员。运行中的成员在下一次模型请求前接收消息。私信默认可唤醒已完成的成员，满额时等待空位。广播留在空闲成员的收件箱，避免同时唤醒整个团队。
- **收件箱**。`read_mailbox` 读取并确认自己的未读消息，`includeRead: true` 预览最近的消息，不改变已读状态。广播在全部收件人接收后显示为已读。每轮团队最多发送 256 条消息，会话保留最近 256 条，优先淘汰已读消息。不要通过私信发送敏感信息，Web 会向本地用户展示团队消息。
- **共享任务**。`task_create` 用 `subject` 和可选的 `dependsOn` 创建任务。`task_list` 查看列表，`task_get` 读取详情。成员用 `task_update` 将状态设为 `in_progress` 领取依赖已完成的任务，设为 `pending` 释放，设为 `completed` 并附上 `result` 确认完成。只有主代理可指派其他成员或调整待办任务的依赖。关闭成员会释放其未完成的任务。
- **收集结果**。用 `wait_agent` 在本轮收齐结果。收到 `status: message` 是中途汇报，`morePending: true` 表示还有后续结果，都应继续等待。轮次用尽时可用 `followup_task` 继续。父回合结束会取消未完成的任务。切换会话、重配工具、变更权限或重启服务后需要重新派发，团队状态只保存在当前进程的会话内存中。

</details>

### 子代理限制

在「设置 → 编程工具 → 子代理设置」保存默认值，或在「插件 → 编程工具」调整当前会话。配置对应 `codingTools.agents`，分析模式单独使用 `analysis.agents`。已保存的工具选择和显式限额优先。升级后如需新工具，请在「子代理协作」和「共享任务」中勾选。

<details>
<summary>并发、嵌套、模型请求预算与自动唤醒</summary>

| 字段 | 新配置默认值 | 含义 |
| --- | --- | --- |
| `maxAgents` | 64 或 32 | 有效内存超过 4 GiB 时为 64，否则为 32。所有层级共用并发上限，手动派发满额时需等任务完成后重试 |
| `maxDepth` | 3 | 主代理下方允许的委派层数。设为 1 关闭嵌套。嵌套需要同时启用 `spawn_agent` 和 `wait_agent` |
| `maxTurns` | 0 | 单个子代理每次任务的模型请求上限 |
| `maxTotalTurns` | 0 | 一次主代理回合中所有子代理共享的模型请求上限 |
| `maxRetained` | 0 | 保留的运行中和空闲成员总数。设置上限时须大于等于并发数，`close_agent` 可清除成员上下文 |
| `autoWake` | true | 私信自动唤醒已完成的成员。关闭后可用 `followup_task` 手动继续 |

三个值为 0 的字段各自表示不限。并发和深度也可分别用 `CLAUDE_CODE_MAX_CONCURRENT_SUBAGENTS`、`CLAUDE_CODE_MAX_SUBAGENT_SPAWN_DEPTH` 提供启动默认值。并发和层数参考 [Claude Code 的子代理配置](https://code.claude.com/docs/en/sub-agents#concurrent-subagent-limit)。hiro 对所有运行中的成员统一计数。

</details>

- 默认跟随父模型。自选模型会收到分派内容、发送给该成员的消息、读取的共享任务和工具结果。嵌套和自动唤醒会产生额外模型用量。
- 每个成员独立计算单条和同批协作结果预算。较长的邮箱、任务和等待结果按页返回，模型使用同一工具和返回的 `cursor` 继续读取，按顺序拼接 `chunk`。翻页不会再次消费消息或完成通知。
- 子代理默认只能使用父会话已启用的原生文件工具 `read`、`grep`、`find`、`ls` 及允许的协作工具。`general`、`worker` 可额外勾选 `edit`、`write`、`bash`，继续接受父会话的权限检查和沙箱限制。`explore`、`plan` 及其后代始终只读。
- 文件分析使用工作区相对路径。`exec_command` 和 `write_stdin` 只运行和轮询固定分析器，`apply_patch` 只修订独立报告。执行项目命令用 `bash`，修改源码用 `edit` 或 `write`。联网检索、读取 MCP 资源和发送图片预览需确认。

终端同样支持按名称限定可用工具。下面的命令只开放读取和基本协作能力。

```bash
./bin/hiro --tools read,grep,find,ls,spawn_agent,wait_agent,list_agents,close_agent
```

## 权限和计划模式

普通 Web 会话默认使用标准模式和「逐次审批」。同一 Web 服务运行期间，切换会话或刷新页面会恢复各自的权限和计划模式。重启服务后回到默认设置。旧计划不会自动获批。插件页的工具开关不改变审批规则。

在输入框左下角调整权限。空闲时立即生效，回复中修改会标为「下轮」，可以撤销。当前任务及其引导消息沿用原权限，下一条尚未开始的追加消息或下一次独立发送使用新权限。切换失败时保留原权限，未发送的追加消息可取回。

| 权限 | 行为 |
| --- | --- |
| 逐次审批 | 允许只读工具，写入、编辑和执行命令逐次确认 |
| 只读 | 仅使用只读工具 |
| 工作区内修改 | 自动允许工作区内的普通文件编辑，在断网沙箱中运行内置 Bash。沙箱外执行需单独确认 |
| 完全访问 | 当前会话可直接执行命令、修改工作区内外的文件，无需逐次审批。仅在可信环境中使用 |

### 计划审批

1. 在 Web 选择「计划模式」，或在交互终端输入 `/plan`。模型也可调用 `enter_plan_mode`。升级后若原有白名单缺少这对工具，在「设置 → 编程工具 → 计划审批」开启，当前会话可在「插件 → 编程工具」临时开启。终端已安装的同名扩展命令优先。
2. 规划期间禁止修改项目文件、执行 Bash 和回滚。模型用 `exit_plan_mode` 的 `plan` 参数提交完整 Markdown。hiro 先写入 `<AgentDir>/plans/<sessionID>.md` 再展示全文供审批。Unix 下计划目录须为当前用户私有。终端用 PgUp / PgDn 翻页，方向键选择，回车确认。
3. 拒绝后仍在计划模式，模型可以修订再提交。批准后恢复原权限，后续写入仍按原策略检查。没有交互审批时不会自动批准。手动切回「标准模式」或输入 `/plan cancel` 会放弃审批，磁盘保留最后提交的草稿。

`update_plan` 仅展示步骤进度。已设为「只读」的会话不能借计划审批提升权限。如需只读检查样本并禁用任意 Shell，请使用[本地只读分析](#本地只读分析)。

### 编辑保护和文件回滚

普通 CLI 与 Web 会话默认启用先读后改。内置 `edit`、`write` 修改已有文件前需要先用 `read` 读取。磁盘内容变化后需要重新读取，新建文件可直接写入。子代理使用相同检查。原有写入授权仍然生效。

在「插件 → 编程工具 → 文件回滚」预览受影响的文件，或在交互终端输入 `/rewind`，再执行列表中对应的 `/rewind <标识>`。选择的修改及其后的修改都会撤销，新建文件会被删除，聊天记录保留。检查点只覆盖当前运行会话最近 100 次原生文件修改，切换或关闭会话后清除。Bash 和外部程序的写入不在回滚范围内。

回滚前会检查整组文件，发现外部修改、工作区外路径或受保护路径时拒绝执行。多文件回滚期间若发生 I/O 错误，部分文件可能已恢复。

### 工作区沙箱

在普通 Web 会话中选择「工作区内修改」。hiro 会先用当前项目实际启动一次沙箱。需要支持用户命名空间和 `openat2` 的 Linux 或 WSL2，以及支持 `--bind-fd` 和 `--ro-bind-fd` 的 `/usr/bin/bwrap`。启用失败时会显示原因并保留之前的权限，请查看输入框左下角的当前选择。

<details>
<summary>工作区写入、私有临时目录和沙箱外执行</summary>

- 内置 **Bash** 可以直接编译、测试和清理工作区文件。命令不能访问外网，使用精简环境和只读系统工具。已有的顶层 `.git`、`.hiro`、`.agents` 和 `.codex` 以只读方式挂载。项目中的普通文件可被修改或删除。
- 同一工作区沙箱内的命令共用**私有临时目录** `/tmp`。例如一条命令写入 `/tmp/race3.log`，下一条可查看或删除它，宿主机的同名文件保持不变。切换到其他权限、切换会话或正常关闭服务后清理。Go 模块缓存只读，编译缓存存放在私有临时目录中。
- 内置 `write` 和 `edit` 只自动处理工作区内未受保护的普通单链接文件和新文件。工作区外路径、链接和受保护路径需要确认。执行时再次校验自动批准的路径。
- 如需联网下载依赖或写入工作区外，模型可另行提交带理由的**沙箱外执行**申请，参数为 `sandbox_permissions=require_escalated`。核对命令和理由后选择「允许一次」或「拒绝」。沙箱内失败的命令不会自动在宿主机重跑。

</details>

沙箱只隔离内置 Bash，文件编辑另有路径限制。普通会话的只读工具、扩展、MCP 服务和模型 API 不在 Bash 沙箱中。请仅加载可信的扩展。工作区包含跨目录的外部硬链接、额外挂载或特殊文件时，沙箱可能拒绝运行。

## 浏览器界面

```bash
./bin/hiro web                         # 启动并打开浏览器
./bin/hiro web --continue              # 继续最近一次会话
./bin/hiro web --no-open --port 3080   # 指定端口，不自动打开浏览器
./bin/hiro web --require-token         # 共享机器上要求使用私密链接
```

默认地址为 <http://127.0.0.1:3080/>，服务只监听本机回环地址。

> **共享机器请加 `--require-token`。** 固定端口默认允许直接访问。能连接该端口的用户和进程可以浏览服务端目录、切换工作区和控制 Agent。请勿将端口转发到公网。

<details>
<summary>SSH、VS Code 端口转发与私密链接</summary>

在远端执行 `./bin/hiro web --no-open --require-token`，在本机执行以下命令，或在 VS Code 的「端口」面板转发 3080。

```bash
ssh -N -L 3080:127.0.0.1:3080 user@host
```

首次访问时打开远端终端打印的完整链接。若本地端口不同，只替换端口，保留 `#` 后的令牌。

* 同一 Agent 目录和固定端口会复用私密链接，浏览器会记住已验证的链接。

* 撤销旧链接时，按 Ctrl+C 停止服务，删除 `<AgentDir>/web/access-<端口>.json`，再用 `--require-token` 启动。

* `--port 0` 自动选择空闲端口，每次启动都会生成新链接。只有当前标签页会记住令牌。

</details>

### 账号和模型

在「设置 → 账号」登录后，模型列表会自动更新。凭据保存在运行 hiro 的主机上。

<details>
<summary>DeepSeek 模型信息、Codex 登录与设置范围</summary>

使用官方 DeepSeek API 时，hiro 在启动或网页登录后从 [模型列表接口](https://api-docs.deepseek.com/zh-cn/api/list-models/) 同步思考档位、默认强度、上下文窗口和单次输出上限。「模型默认」标记服务端的默认档位，手动选择优先。模型信息缓存在 Agent 目录下的 `models-store.json`，4 小时内复用。离线或请求失败时沿用缓存，没有缓存时使用内置配置。

* 使用 **ChatGPT 账号**时，选择「OpenAI Codex → 登录」。远程使用时建议选「设备码登录」。授权期间保持账号面板打开，切换设置页或关闭面板会取消登录。

* 如果同一用户已登录 Codex，可选择「OpenAI Codex → **复用本机 Codex 登录**」。hiro 只保存开关，按请求只读访问 `$CODEX_HOME/auth.json`，默认为 `~/.codex/auth.json`。过期后请在 Codex 中刷新登录。「取消复用」可恢复原配置。凭据仅存于系统钥匙串或其他电脑时，请独立登录。

| 设置范围 | 可调整的内容 |
| --- | --- |
| 当前浏览器 | 主题、字号、发送快捷键、追加消息行为、思考过程和工具详情的显示。「设置 → 模型」可筛选菜单中显示的模型 |
| 当前会话 | 在输入框右下角切换模型和思考强度，在设置中选择压缩策略。「关闭思考」会关闭模型的额外推理 |
| CLI 和 Web 共用 | 全局默认模型、全局和单个模型的默认思考强度、保存到全局的轮换范围、自动压缩、自动重试、「运行」设置及[新分析会话的默认值](#在网页中分析) |

「设置 → 模型」可设置轮换范围。选「仅应用到本会话」临时生效，选「保存到全局」同时修改后续会话的默认范围。全选表示不限制，新增的模型也会加入。焦点在消息输入框时，Ctrl + P 切到下一个模型，Ctrl + Shift + P 切回上一个。浏览器里隐藏的菜单项仍可参与轮换。

「设置 → 运行」可分别指定引导和追加消息逐条发送或一次发送全部，也可设置传输方式、HTTP 空闲超时、缓存预热和图片处理。预热可能产生额外模型费用。

</details>

### 工作区和对话

1. 点击侧栏「工作区」旁的文件夹加号，选择**服务端目录**。点击工作区查看历史，用行尾按钮新建会话，或从输入框上方切换工作区。
2. 默认按 Enter 发送，Shift + Enter 换行。输入 `/` 搜索指令和技能，用方向键选择、Tab 补全、Esc 关闭。输入 `@` 引用文件或历史对话。
3. 展开工具行查看参数和输出。点击蓝色数字或对话标题，可查看上下文、累计用量和估算费用，也可以手动压缩、重命名和导出会话。

同一服务的所有标签页共享当前会话。刷新页面可恢复生成进度、排队消息和待审批项。生成或审批期间，完成或停止当前操作后才能切换会话。

#### 发送与换行

在 Web「设置 → 通用」可独立设置以下两项，刷新后保留。Mac 浏览器也可用 ⌘ 代替 Ctrl。

| 设置 | 默认 | 另一种选择 |
| --- | --- | --- |
| 发送快捷键 | Enter 发送，Ctrl + Enter 换行 | Ctrl + Enter 发送，Enter 换行 |
| 追加消息行为 | 引导当前任务（`steer`），让模型在下一步调整方向 | 加入队列（`followUp`），等当前任务结束再处理 |

Shift + Enter 始终换行。任务运行中，按 **Ctrl + Shift + Enter** 可为这一条消息反选引导或追加。也可直接点击「引导」或「追加」，Alt + Enter 固定追加。CLI 的固定追加键见 `/hotkeys`。

压缩期间也可以排队，取消压缩后消息仍会发送。停止任务后，尚未处理的消息保留为「未发送」，不会自动重发。队列和未发送消息只保存在服务内存中，重启后清空。

点击「撤回」可把指定消息取回输入框，Alt + ↑ 取回最后一条。撤回时如果断线，先核对输入框和队列。草稿还未取回时可在原标签页重试，关闭原标签页后可在 30 秒后从其他页面取回。若草稿已回填但队列仍显示「确认取回」，点击该按钮只会确认，不会重复插入。

<details>
<summary>浏览器命令与快捷键</summary>

| 入口 | 操作 |
| --- | --- |
| `/settings` 或 Ctrl / ⌘ + 逗号 | 打开设置 |
| `/plugins` | 查看或重载扩展、调整工具、插入指令，或进入[独立分析会话](#在网页中分析) |
| 「插件 → MCP」或 `/mcp` | 在面板筛选 MCP 工具，查看服务器状态和配置文件位置 |
| `/tasks` | 管理自动化任务 |
| `/plan`、`/plan cancel` | 进入或退出计划模式 |
| `/compact [摘要要求]`、`/compaction` | 手动压缩当前上下文、打开压缩设置 |
| `/model [提供商/模型]`、`/thinking [强度]`、`/compaction [策略]` | 不带参数打开设置，带参数直接切换当前会话 |
| `/scoped-models` | 选择可轮换的模型 |
| `/login [提供商]`、`/logout [提供商]` | 打开账号设置，可确认移除 Hiro 保存的凭据 |
| `/trust` | 查看当前和已保存的信任决定，可选择信任当前目录、信任父目录或不信任当前目录。保存后重启生效 |
| `/copy`、`/changelog` | 将最后一条回复复制到浏览器剪贴板、按版本查看更新日志 |
| `/bug [问题描述]`、`/share` | 下载本地诊断报告、预览并确认上传当前分支 |
| `/new`、`/name 名称`、`/reload` | 新建会话、重命名当前会话、重载插件 |
| `/tree`、`/fork`、`/clone` | 切换分支或添加标签、从旧提问前分叉、复制当前分支到新会话 |
| `/resume` | 在已添加的工作区搜索历史正文、恢复会话、归档或确认删除会话 |
| `/info` 或 `/session`、`/export`、`/import` | 打开会话详情，查看用量或选择导出、导入文件 |
| `/shortcuts` 或 `/hotkeys` | 查看快捷键 |

切换分支不会回滚工作区文件。分叉时只将原提问的文字放回输入框，附件需要重新添加。生成分支摘要和压缩上下文可能产生模型费用。

Markdown 仅导出提问与回复正文。JSONL 和 HTML 仅导出当前分支，前者可恢复会话，后者用于离线阅读。文件可能包含附件和工具输出，请谨慎分享。导入当前版本的可信 JSONL 文件（最多 64 MiB）会在当前工作区创建新会话并切换过去，保留原会话。

请等当前任务结束再发送指令。用 `! 命令` 在服务端执行 Bash，命令和输出会进入后续模型上下文。用 `!! 命令` 可从模型上下文排除这次执行。两者都写入会话历史，都要求启用内置 Bash 并遵守当前权限。只读和计划模式禁止执行。工作区沙箱不接受扩展接管命令。

`/bug` 默认只下载诊断 ZIP，不上传。可选择附上完整分支，或确认把会话发给当前模型生成摘要。`/share` 会先显示服务地址和分享范围，确认后才上传。完整记录可能包含系统提示、附件、工具输出和 `!!` 记录。任何拿到分享链接的人都可能查看，请先检查敏感内容。

</details>

<details>
<summary>工作区路径、附件和历史引用</summary>

* 工作区支持绝对路径和 `~`。在 WSL 下可粘贴带引号的 Windows 盘符路径（默认挂载点），或当前发行版的 `\\wsl.localhost\发行版名\…`。

* 侧栏支持搜索、重命名和排序。移除工作区仅取消收藏，原会话仍在「未分组」中。工作区列表保存在 `<AgentDir>/web/workspaces.json`，服务启动目录始终可用。

* 使用侧栏会话行末的「…」归档或确认删除。归档只隐藏 Web 列表中的会话，可在「已归档」中搜索和取消归档。归档标记保存在 `<AgentDir>/web/archives.json`，CLI 仍能读取原会话。操作当前会话时会先在同一工作区新建会话。删除会移除会话文件及其所有分支，请谨慎确认。

* 点击「加载更早的消息」后，同一标签页切回会话或刷新会恢复展开范围和阅读位置。切换分支或压缩后，原消息已无法定位时回到最近一页。

* 用加号、拖放或粘贴截图添加浏览器所在电脑上的附件。发送前可预览图片，发送后点击缩略图可放大。`@` 引用在发送时读取。每份历史引用最多包含最近 20 条提问和回答，每条最多 2048 字，不含工具输出和原附件。

* 单条消息最多 8 份附件和引用，合计不超过 8 MiB。单份 UTF-8 文本最多 256 KiB，图片需模型支持。附件会发送给模型并进入会话历史，项目目录中不生成副本。

</details>

<details>
<summary>自动化任务的执行范围与调度</summary>

任务可单次、每天或按固定间隔运行。hiro 按所选工作区和模型，在独立会话中串行执行任务，每次限时 30 分钟。任务仅可用 `read`、`grep`、`find` 和 `ls`，不加载扩展、MCP 或项目配置。提示词保存在 `<AgentDir>/web/tasks.json`，执行会消耗模型额度。

关闭浏览器不影响调度。停止服务会中止运行中的任务，重启后每个逾期任务最多补跑一次。同一 Agent 目录仅一个 Web 服务管理任务。移除工作区后已有任务仍会运行，可在任务面板暂停或删除。

</details>

## DeepSeek 提示词

要让自定义系统提示词随程序分发，将文件放在 [examples/purge/](examples/purge/) 目录下，例如 `compress.md`。[embed.go](examples/purge/embed.go) 已用 `//go:embed *.md` 匹配该目录的模板。按[编译与启动](#编译与启动)中的平台命令重新构建。要随 Git 分发，记得把新增的 Markdown 文件纳入版本控制。

CLI 和 Web 的普通会话启动时，内置 `/purge` 扩展会在 `<AgentDir>/purge/deepseek/` 补齐缺失的模板，保留已有同名文件。Windows 默认目录为 `%USERPROFILE%\.hiro\agent\purge\deepseek\`。仅供本机使用的模板也可以直接放在这个目录下。

安装模板不会改变当前选择或启用状态。在「设置 → DeepSeek」选择模板并启用「纯净模式」，或在终端依次输入 `/purge deepseek use code-re` 和 `/purge deepseek on`。未指定模板时仍读取 `<AgentDir>/purge/deepseek.md`。

<details>
<summary>查看和切换 /purge 模板</summary>

| 会话命令 | 用途 |
| --- | --- |
| `/purge help`、`/purge status` | 查看帮助、启用状态和实际模板路径 |
| `/purge deepseek list` | 列出模板，星号标出当前选择 |
| `/purge deepseek use <名称>` | 按文件名选择模板，省略 `.md` |
| `/purge deepseek source <路径>` | 指定自定义文件 |
| `/purge deepseek on`、`/purge deepseek off` | 启用纯净模式或恢复默认系统提示词 |

</details>

模板选择和开关分别保存，全局生效。纯净模式对应配置值 `strict`。开启后，下一次普通 DeepSeek 请求会用去除 YAML 头部后的模板正文和当前工作目录替换默认系统提示词。其他模型和独立分析会话不受影响。

## 跨会话历史检索

普通会话的历史检索**默认关闭**。要找回上次排障时执行的命令和工具输出，在原工作目录启动持久化会话，用 `+` 将两个工具追加到默认工具集。

```bash
./bin/hiro --tools +history_search,+history_read
```

也可将 `"+history_search"` 和 `"+history_read"` 追加到设置的 `defaultTools` 列表。临时会话无法使用这两个工具。普通会话和[分析模式](#本地只读分析)中的 `search_history` 都只查各自的本次对话。

<details>
<summary>按条目核对历史命令和实际返回值</summary>

> 上次排查内存泄漏时，哪条命令能稳定复现问题？请核对当时的工具输出，只给出命令和证据，不要重新执行。

1. `history_search` 按字面子串搜索，按时间从新到旧返回片段、`sessionId` 和 `entryId`。
2. `history_read` 用 `sessionId` 和 `entryIds` 回读附近的原文，配对工具调用和返回结果，区分建议过的命令和实际执行过的命令。

只检索与当前会话使用**同一存储目录和工作目录**的持久化会话。每个会话只读当前分支，包括常规压缩前仍可见的记录。已删除或替换的内容不会恢复。

</details>

**检索结果可能随下一次请求发送给模型。** 工具会遮盖常见凭据并限制返回长度，但仍可能漏掉敏感信息。请妥善保护原始日志和本地索引。

首次搜索会触发后台建库，SQLite FTS5 索引保存在会话存储目录的 `.hiro-history/` 下。索引不可用或尚未同步时，搜索会按需查询 JSONL 原文。详见[工具参数、索引维护与离线验证](test/historybench/README.md)。

## 核心架构

普通会话与分析会话共用 Agent 循环，分别管理提示词、工具和历史。可从以下入口追踪一次请求。

| 阶段 | 代码入口 |
| --- | --- |
| 普通会话 | [`coding.Session.Prompt`](coding/session_prompt.go) 准备请求，处理[上下文预检](coding/session_preflight.go)和[失败恢复](coding/session_recovery.go) |
| 分析会话 | [CLI](coding/cli/analysis_mode.go) 和 [Web](internal/webui/analysis.go) 共用 [`runner.Session`](internal/analysis/runner/session.go) 和[工具注册表](internal/analysis/runner/tools.go)。离线 `--tool` 直接走 `Session.Local` |
| 模型与工具循环 | [`Agent.runLoop`](agent/agent_loop.go) 通过[流式接口](agent/stream_fn.go)请求[模型提供商](ai/)，收到工具调用后[调度执行](agent/tool_execution.go)，再将结果交给模型 |
| 普通会话工具调用 | 按[会话配置](coding/session_coding_tools.go)和[搜索结果](coding/session_coding_search.go)声明工具。Web 端按实际实现和最终参数[绑定权限](coding/session_workspace.go)并[隔离 Bash](internal/codingagent/sandbox/workspace.go) |
| 编程工具与协作 | [普通会话注册和权限](coding/session_coding_tools.go)与[分析会话](internal/analysis/runner/session.go)分别配置，共用[子代理调度](internal/analysis/runner/team.go)和[后台分析任务](internal/analysis/runner/jobs.go) |
| 回合结束 | 取消本轮未结束的子任务。普通会话可在后台[更新记忆](coding/session_memory_hooks.go) |

以并行读取文件为例，普通会话在 [ConfigureCodingToolsWithSearch](coding/session_coding_tools.go) 注册协作工具。[newMember](internal/analysis/runner/team.go) 为成员分配独立上下文并限制工具，`launch` 启动任务。成员通过[收件箱](internal/analysis/runner/team_mail.go)交换消息，在[任务板](internal/analysis/runner/team_tasks.go)领取任务。主代理用 `wait_agent` 收集结果，Web 通过[事件流](internal/webui/feed.go)展示[本轮成员和历史](web/src/Chat.tsx)。

<details>
<summary>内核机制与源码索引</summary>

下表中的 SDK 子代理工具和沙箱管理器是独立接口。排查 `spawn_agent` 请看[团队调度](internal/analysis/runner/team.go)，排查 Web「工作区内修改」请看[工作区权限绑定](coding/session_workspace.go)。

| 模块 | 关键行为 | 源码 |
| --- | --- | --- |
| 会话树 | 追加式 JSONL 日志、分支切换、非破坏性上下文编辑和投影重放 | [会话](coding/session.go) · [投影](internal/codingagent/session_manager_projection.go) |
| 上下文压缩 | 全量摘要或分层压缩。分层策略依次使用微压缩、滚动记忆和模型摘要，连续失败时熔断 | [压缩](internal/codingagent/compaction/) · [熔断](coding/session_compaction_breaker.go) |
| 记忆 | 项目 `MEMORY.md` 按 200 行和 25 KB 双重限制截断，另有主题文件和 `session-memory/<sessionID>.md` 滚动笔记 | [存储](internal/codingagent/memory/) · [提取](coding/session_memory_extract.go) |
| 历史检索 | 后台增量索引、中文单字和双字搜索、按条目回读原文 | [注册](coding/session_history.go) · [索引](internal/codingagent/history_build.go) · [搜索](internal/codingagent/history_search.go) · [回读](internal/codingagent/history_read.go) |
| SDK 子代理工具 | 内置 `general-purpose`、`explore`、`plan`。支持用户和项目级 Markdown 角色、工具访问控制、递归限制、异步通知和独立用量统计 | [角色](internal/codingagent/subagent/) · [调度](coding/session_subagent.go) |
| SDK 沙箱管理器 | Linux bubblewrap 隔离命名空间，只读根目录、可写工作区、敏感目录遮蔽、域名白名单代理和违规日志 | [沙箱](internal/codingagent/sandbox/) · [会话接入](coding/session_sandbox.go) |
| 权限审批 | `Tool` 和 `Tool(pattern)` 规则按 Deny → Ask → Allow 判定，支持会话白名单和沙箱联动 | [规则](internal/codingagent/permissions/) · [审批](coding/session_permissions.go) |
| 计划审批 | 普通编程会话按权限进入只读规划，审批绑定当前会话和具体草稿 | [控制器](internal/codingagent/planmode/) · [会话接入](coding/session_coding_plan.go) |
| 编辑保护 | `FileStateCache` 校验先读后改和外部修改，`FileHistory` 保存编辑前快照并支持按检查点回滚 | [文件状态](internal/codingagent/editguard/) · [会话接入](coding/session_edit_guard.go) · [回滚](coding/session_rewind.go) |
| 扩展与 MCP | 内置扩展、子进程扩展宿主、MCP 客户端和基于 wazero 的 QuickJS 执行环境 | [扩展](coding/extension/) · [MCP](mcp/) · [适配](coding/mcpext/) · [Code Mode](codemode/) |
| 只读分析 | 独立配置、样本读取、固定分析器、按需加载技能和报告修订 | [配置](internal/analysis/config.go) · [分析器](internal/analysis/inspect/) · [Skills](internal/analysis/skills.go) · [报告](internal/analysis/runner/report_patch.go) |

</details>

## 运行测试与静态检查

从仓库根目录按改动范围选择命令。修改 Web 界面时，按 [Web 开发指南](web/README.md)重新构建前端并运行浏览器测试。

有 GNU Make 时，运行 `make help` 查看[日常命令](Makefile)和 [SDK 与上游维护命令](automation/make/maintenance.mk)。

| 命令 | 作用 |
| --- | --- |
| `make check` | 构建 hiro，运行默认范围的测试和 `go vet` |
| `make test`、`make vet` | 默认覆盖命令入口、分析、Web、更新日志和 purge。可用 `make test PKGS=./internal/analysis/...` 指定范围 |
| `make web-build`、`make web-test` | 前者更新静态资源，后者编译程序并运行浏览器测试。修改前端后按此顺序执行 |
| `make lint`、`make secrets` | 使用 [configs/](configs/) 中的规则运行 Go 检查和 Git 历史凭据扫描，后者需要本机安装 Gitleaks |
| `make clean` | 仅移除 `bin/hiro` 和 `bin/hiro.exe`，保留目录中的其他文件 |

验证工具调用、子代理协作、沙箱权限或 Web 状态时，参见 [Agent 验收规范](docs/development/acceptance.md)。真实模型验收需要单独启用，会消耗模型额度。

<details>
<summary>按模块选择 Go 测试或静态检查</summary>

```bash
# 只读分析及其 CLI、Web 和设置入口
GOTOOLCHAIN=local go test ./internal/analysis/...
GOTOOLCHAIN=local go test ./coding/cli ./internal/webui ./internal/codingagent -run '^TestAnalysis'

# 历史检索、原文回读与 SQLite 索引，使用合成会话，无需 API 密钥
GOTOOLCHAIN=local go test -tags historyfts5 ./coding ./internal/codingagent ./test/historybench -run '^TestHistory' -count=1

# 普通会话与各内核模块，含 WSL2/Linux bwrap 集成测试
GOTOOLCHAIN=local go test ./coding/...
GOTOOLCHAIN=local go test ./internal/codingagent/{compaction,memory,subagent,sandbox,permissions,planmode,editguard}/...

# 静态检查
GOTOOLCHAIN=local go vet ./agent/... ./coding/... ./internal/codingagent/... ./internal/analysis/...
```

</details>

## 致谢

* 运行时、模型提供商抽象、终端界面和会话树设计基于 [Pi-in-Go/PiG](https://github.com/Pi-in-Go/PiG)，遵循 MIT 协议。详见 [LICENSE](LICENSE) 和 [NOTICE](NOTICE)。[上游更新日志](docs/upstream/CHANGELOG.md)和[引用信息](docs/upstream/CITATION.cff)已归档。

* Web 布局和部分组件来自 [DeepSeek Harness](https://github.com/deepseek-ai/deepseek-harness)。来源和许可见[第三方声明](THIRD_PARTY_NOTICES.md)。
