# 本地只读分析

`hiro analysis` 支持 ELF、PE、通用二进制、UTF-8 反编译文本和日志。请将待分析文件放在单独目录中，工具使用相对路径读取普通文件，不跟随符号链接。

普通编程会话的[工作区沙箱](permissions.md#工作区沙箱)允许 Bash 修改项目文件。分析会话只读样本，不提供任意 Shell，报告另存到独立目录。它有自己的消息历史和工具列表，不继承普通会话的编辑工具、MCP、自动加载的技能或项目提示词。

| 使用方式 | 数据范围 |
| --- | --- |
| `analysis --tool` | 只调用一次本机工具，不启动模型，不查询外部服务 |
| CLI 或 Web 分析会话 | 每个新会话首次请求模型前需确认。模型可接收问题、本次对话、所选 Skill 正文、工具片段和分析结果 |
| 可选的外部资源 | 默认关闭。启用后，每次向 MCP 或搜索服务发送查询前，单独确认目的地和参数 |

**原始文件不会自动作为附件上传，但短文本可能完整出现在工具片段中。** 请先移除无关的敏感文件。发送图片预览和模型主动请求加载 Skill 都需要单独确认。

## 在终端中分析

在 Linux 或 WSL 下按[快速开始](../../README.md#快速开始)编译后，可以在仓库根目录查看 hiro 自身的 ELF 架构和节信息，无需模型账号。

```bash
./bin/hiro analysis --tool binary_info --args '{"path":"hiro"}' ./bin
```

分析自己的文件时，将选项放在样本目录前，工具中的文件路径相对于样本目录。以下命令各自独立，按实际情况替换 `./samples` 和文件名。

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

- `--model provider/id` 指定模型。分析 CLI 依次采用模型单独设置、全局设置、供应商默认思考档位，均未指定时使用 `medium`，最终限制在模型支持的档位内。
- `--tools` **替换**本次工具列表，`--tools ""` 禁用全部工具。
- 交互时用 `/tools`、`/skills` 查看列表，用 `/skill builtin:analysis-report 整理已核实的结论` 调用技能，用 `/exit` 结束会话。手动调用技能需要启用 `load_skill`。

## 在网页中分析

1. 在「插件 → 分析」填写服务端的样本目录，点击「开始分析」。会话沿用开始时选定的模型和资源限制。
2. 需要临时调整时，打开「会话配置」，按组或逐项选择工具和 Skills，点击「应用到本次会话」。
3. 输入问题。需要指定 Skill 时，在「手动调用技能」中选择一项再发送。

各标签页共享当前分析会话。结束分析、切换主会话或停止服务会清除分析对话和临时选择。

要为新建的 CLI 和 Web 分析会话**设置全局默认值**，在「设置 → 分析」选择工具和 Skills，调整读取限制、子代理配额和外部服务地址，点击「保存全局默认值」。配置写入用户 `settings.json` 的 `analysis` 字段，项目配置无法覆盖。

如果用户设置文件可解析但分析配置无效，「设置 → 分析」会显示警告和可编辑的默认值，点击保存后才覆盖旧配置。分析请求断线或报错时，页面会重新读取对应会话的状态，不自动重发任务。

## 工具清单

分析模式有 41 项工具，新配置默认开启 22 项。协作、后台任务和外部资源等 19 项按需开启，已有配置保留原选择。已启用的工具何时出现在模型请求中，见[工具按需加载](coding-tools.md#工具按需加载)。

| 用途 | 默认启用 | 按需开启 |
| --- | --- | --- |
| 目录与文本 | `ls`、`directory_tree`、`find`、`read`、`read_many`、`grep`、`search_files`、`log_view` | — |
| 文件与二进制 | `file_info`、`binary_info`、`hex_view`、`strings_view`、`compare_files`、`view_image` | — |
| 受限任务与报告 | `save_report` | `exec_command`、`write_stdin`、`apply_patch` |
| 上下文与技能 | `search_history`、`compact_context`、`cache_result`、`read_artifact`、`update_plan`、`request_user_input`、`load_skill` | — |
| 子代理协作 | — | `spawn_agent`、`wait_agent`、`list_agents`、`send_message`、`read_mailbox`、`followup_task`、`interrupt_agent`、`close_agent` |
| 共享任务 | — | `task_create`、`task_get`、`task_list`、`task_update` |
| 外部资源 | — | `list_mcp_resources`、`list_mcp_resource_templates`、`read_mcp_resource`、`web_search` |

### 读取范围与原生分析器

- 行号从 1 开始，字节偏移从 0 开始。查找使用字面量。`read_many` 一次最多读取 12 个文件。`search_files` 最多检查 256 个文件、共 16 MiB，跳过大于 2 MiB 的文件。`compare_files` 只比较指定区间。

- 内置分析器在 Go 进程内只读访问样本，不执行样本，不发起网络请求。Linux 上可给 `binary_info` 传入 `"native":true`，以固定参数调用 `readelf` 或 `objdump`。

- 原生分析需要 `/usr/bin` 下的 `prlimit`、支持 `--ro-bind-fd` 的 `bwrap` 和对应分析器。子进程断网、只读，隔离不可用时直接报错。内存和文件大小限制针对原生子进程。

### 报告与上下文

**样本和报告分开存放。** `save_report` 在[配置目录](sessions.md#配置目录)下的 `<AgentDir>/analysis/<随机目录>/` 新建 `.md` 或 `.txt` 文件。使用 `read_artifact` 和本次会话返回的产物 ID 可以分段回读。正常关闭时清理自动暂存的片段，保留显式保存的报告。

`cache_result` 需要同时启用 `read_artifact`。单次 `analysis --tool` 调用结束就会关闭会话，不能使用这两个工具。需要分段回读时请在同一分析会话内操作，跨会话保留结果请用 `save_report`。

`search_history` 只查本次分析对话。`compact_context` 用摘要替代模型上下文中的较早轮次，界面保留原记录。`cache_result` 可暂存文本或按调用 ID 保存工具结果。单次和整批输出预算按 UTF-8 字节保守估计。

`apply_patch` 依赖 `save_report`，以本会话报告 ID 和精确匹配的 `@@` 差异块创建修订版。原报告保持不变，样本和自动暂存的片段不可修订。

### 后台任务与子代理

`exec_command` 和 `write_stdin` 配对启用。前者按 `operation` 和 `path` 运行已启用的固定分析器，后者按任务 ID 轮询或用 Ctrl+C 取消。不提供任意 Shell、交互终端或自定义命令行参数。

子代理共用当前模型和并发上限，额外消耗模型额度。[子代理限制](coding-tools.md#子代理限制)单独配置。子代理只能使用已启用的只读样本工具和协作工具，不能联网或写报告。

请在本轮结束前等待任务完成。轮末取消未完成的子代理任务和后台分析任务。已完成的子代理可继续跟进，调整会话工具或技能会清空子代理。

```bash
./bin/hiro analysis --tools spawn_agent,wait_agent,close_agent,search_files,read,save_report ./samples \
  "分别委派两个子代理核对 client 和 server 目录下的日志，等待结果后保存 summary.md"
```

### 只读 MCP 资源与联网搜索

在「设置 → 分析 → 外部服务」添加可信的 Streamable HTTP MCP 服务，或支持 JSON 响应的 SearXNG 搜索端点（通常以 `/search` 结尾）。仅接受 HTTPS 或本机回环 HTTP，URL 中不能含凭据、查询参数或片段。

在「分析工具 → 外部资源」启用对应工具。分析会话只能选择已配置的服务。MCP 仅读取资源列表、模板和文本资源，不运行服务端工具或本地 stdio 命令。

## 分析 Skills

[8 份内置 Skills](../../internal/analysis/skills/) 随 Git 分发，构建时通过 `go:embed` 嵌入 hiro。修改正文后需重新构建。默认启用内置来源，正文按需加载。

| 用途 | 内置 Skill |
| --- | --- |
| 识别结构和比较二进制 | [binary-overview](../../internal/analysis/skills/binary-overview/SKILL.md)、[elf-analysis](../../internal/analysis/skills/elf-analysis/SKILL.md)、[pe-analysis](../../internal/analysis/skills/pe-analysis/SKILL.md)、[binary-comparison](../../internal/analysis/skills/binary-comparison/SKILL.md) |
| 阅读代码、反编译文本和日志 | [code-scout](../../internal/analysis/skills/code-scout/SKILL.md)、[decompiled-reader](../../internal/analysis/skills/decompiled-reader/SKILL.md)、[log-analysis](../../internal/analysis/skills/log-analysis/SKILL.md) |
| 整理证据和结论 | [analysis-report](../../internal/analysis/skills/analysis-report/SKILL.md) |

要引用本机 Skill，先选择来源，再勾选具体条目。hiro 读取来源目录直接子目录中的 `SKILL.md` 说明，按需加载正文，不执行附带脚本。调用时使用 `来源:名称` 区分同名技能，例如 `builtin:log-analysis`。

| 可选来源 | 目录 |
| --- | --- |
| `codex` | `$CODEX_HOME/skills`，默认 `~/.codex/skills` |
| `agents` | `~/.agents/skills` |
| `hiro` | `<AgentDir>/skills` |
| `project` | 当前工作区的 `.agents/skills`，与样本目录独立 |
