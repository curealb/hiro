# hiro

`hiro` 是一个用 Go 编写的本地编程 Agent，内置交互式终端（TUI）和 Web 工作台，编译后单个可执行文件即可运行。

它可以读写代码、执行命令、拆分子任务并行推进，也能通过本地全文索引和项目记忆把历次会话的排障记录与工程约定留存下来；同时在执行层面提供计划审批、文件检查点回滚和工作区沙箱，让模型在可控边界内修改代码。

## 核心功能

- **跨会话检索与项目记忆**
  对话历史按分支树保存在本地，支持随时分叉与回溯。启用[历史检索](docs/usage/sessions.md#跨会话历史检索)后，`hiro` 会用 **SQLite FTS5** 为历史消息、工具调用和命令输出建立本地全文索引（支持中文短词），新开对话也能直接找回上次排障跑过的命令和终端输出。持久化会话开启[分层压缩](docs/usage/sessions.md#会话笔记和项目记忆)后，还会在后台自动提取项目的编码约定与使用偏好，供后续新会话直接复用。

- **分层上下文压缩**
  传统单次压缩通常等上下文快满时才临时调用模型做全量总结，既会阻塞当前提问，也容易在概括中丢掉具体文件路径、报错细节和中间结论。`hiro` 的 `multi-tier` 策略把上下文管理拆成了协同工作的几层：
  1. **后台滚动会话笔记**：持久化会话在每轮回复结束后，按上下文增长阈值在后台异步更新结构化笔记（涵盖当前进展、涉及文件与符号、排障纠错和关键结论），并精确绑定笔记在当前分支覆盖到的消息边界。
  2. **空闲微压缩（SDK 可选）**：开启按空闲时间触发的微压缩后，会自动清理早期过时的大段工具输出，在会话树上通过非破坏性的 `context_edit` 收缩发给模型的上下文视图，同时保留原始 JSONL 记录不丢失。
  3. **笔记复用、摘要兜底与失败熔断**：触发自动压缩时，优先复用当前分支的有效笔记并附上读写文件清单，同时完整保留笔记边界之后的近期对话，省去现场等待模型重新总结的开销。若笔记尚未建立、切换分支后覆盖边界失效或仍超出窗口预算，再回退到模型生成摘要；连续 3 次自动压缩失败则自动熔断，避免异常状态下反复请求空耗额度。

- **工具按需加载**
  面对大量内置协作工具与外部 MCP 服务，主代理和子代理都支持通过 `tool_search` [按需检索并加载工具参数](docs/usage/coding-tools.md#工具按需加载)，也可以按工具定义占模型上下文窗口的比例自动切换加载策略，避免每次请求都携带全量 Schema。

- **可控的代码修改与沙箱隔离**
  改动复杂逻辑前可先切到[计划模式](docs/usage/permissions.md#计划审批)，在只读限制下拟定方案，确认后再放开写入和命令执行。内置编辑工具强制「先读后改」并检查文件是否被外部修改，避免误覆盖新代码；每次修改自动保留检查点，可随时[回滚](docs/usage/permissions.md#编辑保护和文件回滚)当前会话的文件改动。在 Linux 和 WSL2 下，Web 端还提供基于 `bubblewrap` 的[工作区沙箱](docs/usage/permissions.md#工作区沙箱)，让 Bash 默认运行在断网且仅工作区可写的隔离环境中。

- **多子代理任务协作**
  面对跨模块的复杂任务，主代理可按角色派发拥有独立上下文的子代理（如只读调研的 `explore`、负责修改的 `general`），并统一管控并发数与嵌套深度。子代理之间可通过带依赖关系的[共享任务板](docs/usage/coding-tools.md#子代理通信与共享任务)按序认领任务，也能通过内部收件箱互发消息、同步进展或唤醒空闲成员继续跟进。

- **终端与内置 Web 工作台**
  前端静态资源已直接嵌入 Go 二进制，运行时不依赖 Node.js。除终端外，启动[内置 Web 服务](docs/usage/web.md)即可在浏览器中管理多个工作区、切换对话分支、审批计划与工具调用，还支持复用本机 Codex 登录凭据、切换 [DeepSeek 系统提示词模板](docs/usage/sessions.md#deepseek-提示词)以及运行定时只读的[自动化任务](docs/usage/web.md#自动化任务)。

## 快速开始

需要 [Go 1.27.5](.go-version)（直接使用仓库内已构建的前端资源，无需安装 Node.js）。在仓库根目录编译：

```sh
go build -o ./bin/ ./cmd/hiro
```

**启动终端界面**

```sh
./bin/hiro
```

Windows PowerShell 运行 `.\bin\hiro.exe`。进入后输入 `/login` 配置账号或 API Key，再用 `/model` 选择模型即可开始对话。

**启动 Web 界面**

```sh
./bin/hiro web --no-open --require-token
```

Windows PowerShell 运行 `.\bin\hiro.exe web --no-open --require-token`。打开终端输出的私密链接（默认监听 `127.0.0.1:3080`，端口被占用时可加 `--port 0`），在「设置 → 账号」完成登录并选择模型。

## 文档导航

### 使用指南

| 文档 | 内容说明 |
| --- | --- |
| [终端与会话设置](docs/usage/sessions.md) | 常用命令、分层压缩、会话笔记与项目记忆、SQLite 跨会话历史检索、DeepSeek 提示词模板 |
| [Web 使用指南](docs/usage/web.md) | 本地与 SSH 远程访问、账号与模型轮换、多工作区与会话分支管理、自动化任务 |
| [编程工具与子代理](docs/usage/coding-tools.md) | 工具开关与按需加载、子代理并发与深度限制、共享任务板与收件箱通信 |
| [权限与计划模式](docs/usage/permissions.md) | 权限档位切换、计划审批流程、先读后改与文件检查点回滚、`bubblewrap` 工作区沙箱 |
| [静态只读分析](docs/usage/analysis.md) | 独立只读会话与离线工具，用于检查二进制文件（ELF/PE）、反编译文本与日志 |

### 架构与开发

- [核心架构](docs/development/architecture.md)：梳理单次请求的完整执行链路、子代理调度流程及各内核模块的源码入口。
- [构建与测试](docs/development/build.md)：跨平台交叉编译、更新内置前端与提示词资源、按模块运行测试与静态检查（前端开发另见 [Web 开发指南](web/README.md)）。
- [Agent 验收规范](docs/development/acceptance.md)：工具调用、权限边界、沙箱隔离与端到端行为的验证标准。

## 致谢与许可

`hiro` 基于 [Pi-in-Go/PiG](https://github.com/Pi-in-Go/PiG) 构建，采用 MIT 协议开源，详见 [LICENSE](LICENSE) 与 [NOTICE](NOTICE)。仓库内保留了上游的[更新日志](docs/upstream/CHANGELOG.md)和[引用信息](docs/upstream/CITATION.cff)。

Web 界面的整体布局与部分组件移植自 [DeepSeek Harness](https://github.com/deepseek-ai/deepseek-harness)，相关来源与许可见[第三方声明](THIRD_PARTY_NOTICES.md)。
