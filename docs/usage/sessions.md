# 终端与会话设置

按[快速开始](../../README.md#快速开始)编译后，在仓库根目录运行 `./bin/hiro`（Windows 用 `.\bin\hiro.exe`）。处理其他项目时，先进入目标目录，再用 hiro 的绝对路径启动。

首次使用时，用方向键选择头像，按 Enter 确认，再选择是否分享匿名使用数据。按 Esc 可跳过设置。输入 `/login` 登录，再用 `/model` 选择模型。

## 终端命令

| 命令 | 用途 |
| --- | --- |
| `/login`、`/model` | 登录提供商、选择模型 |
| `/settings`、`/hotkeys` | 调整发送和排队偏好、查看当前快捷键 |
| `/plan`、`/plan cancel` | 进入[只读规划](permissions.md#计划审批)，或放弃本次计划审批 |
| `/rewind` | 列出当前会话的[文件检查点](permissions.md#编辑保护和文件回滚) |
| `/compact [摘要要求]` | 立即压缩当前上下文，可为本次摘要补充要求 |
| `/compaction` | 选择压缩策略，支持 `full-summary`（默认）和 `multi-tier` |
| `/purge status` | 查看 [DeepSeek 提示词](#deepseek-提示词)的启用状态和模板路径 |
| `/sprite` | 切换终端角色形象 |
| `/exit` | 退出会话 |

在交互式 CLI 的 `/settings` 搜索 **Send shortcut** 和 **While running**，用 Enter 切换。两项设置保存在用户配置中，和 [Web 输入偏好](web.md#发送与换行) 分开保存。组合键需要终端能区分修饰键。部分旧终端把 Ctrl + Enter 和 Ctrl + J 都编码为换行符，选择 Ctrl + Enter 发送时，两者都会发送。

## 配置目录

用户设置保存在 `<AgentDir>/settings.json`，项目设置位于 `<工作区>/.hiro/settings.json`。`<AgentDir>` 默认为 `~/.hiro/agent`，可用 `PIG_CODING_AGENT_DIR` 指定。使用 `HIRO_HOME`、`PIG_HOME` 或 `XDG_CONFIG_HOME` 时，参见[配置根目录的查找顺序](../../internal/configroot/configroot.go)。

## 会话笔记和项目记忆

默认的 `full-summary` 策略保留近期消息，由模型总结较早的对话。在终端输入 `/compaction multi-tier` 或在 Web 设置中选择「分层压缩」后，持久化会话可以在回合结束后调用模型，在后台维护两类 Markdown 文件。这些请求会产生额外的模型用量。

| 内容 | 用途 | 存储位置 |
| --- | --- | --- |
| 会话笔记 | 记录当前任务进展、关键决策和未完成事项。自动压缩时，优先用笔记替代当前分支中已覆盖的早期消息。笔记不适用时再生成摘要 | `<AgentDir>/session-memory/<会话 ID>.md` |
| 项目记忆 | 提取可复用的项目约定和用户偏好。同一工作目录的新会话通过默认系统提示词加载索引，按需读取主题文件 | `<AgentDir>` 的上级目录下的 `projects/<项目名和路径散列>/memory/`，包含 `MEMORY.md` 和主题文件 |

使用 `--no-session` 启动的临时会话不保存会话日志。即使选择 `multi-tier`，也不会在回合结束后自动生成会话笔记或更新项目记忆。临时会话仍可读取已有的项目记忆，必要时也会调用模型压缩上下文。

## 跨会话历史检索

普通会话的历史检索**默认关闭**。要找回上次排障时执行的命令和工具输出，在原工作目录启动持久化会话，用 `+` 将两个工具追加到默认工具集。

```bash
./bin/hiro --tools +history_search,+history_read
```

也可将 `"+history_search"` 和 `"+history_read"` 追加到设置的 `defaultTools` 列表。临时会话无法使用这两个工具。普通会话和[分析模式](analysis.md)中的 `search_history` 都只查各自的本次对话。

> 上次排查内存泄漏时，哪条命令能稳定复现问题？请核对当时的工具输出，只给出命令和证据，不要重新执行。

1. `history_search` 按字面子串搜索，按时间从新到旧返回片段、`sessionId` 和 `entryId`。
2. `history_read` 用 `sessionId` 和 `entryIds` 回读附近的原文，配对工具调用和返回结果，区分建议过的命令和实际执行过的命令。

只检索与当前会话使用**同一存储目录和工作目录**的持久化会话。每个会话只读当前分支，包括常规压缩前仍可见的记录。已删除或替换的内容不会恢复。

**检索结果可能随下一次请求发送给模型。** 工具会遮盖常见凭据并限制返回长度，但仍可能漏掉敏感信息。请妥善保护原始日志和本地索引。

首次搜索触发后台建库，后续搜索按需增量更新。SQLite FTS5 索引保存在会话存储目录的 `.hiro-history/` 下，支持用「超时」这样的中文短词查找历史记录。索引不可用或尚未同步时，搜索会按需查询 JSONL 原文。删除会话日志不会立即清除索引中的缓存。详见[工具参数、索引维护与离线验证](../../test/historybench/README.md)。

## DeepSeek 提示词

在 Web「设置 → DeepSeek」选择模板并启用「纯净模式」，或在终端依次输入 `/purge deepseek use code-re` 和 `/purge deepseek on`。未指定模板时仍读取 `<AgentDir>/purge/deepseek.md`。

| 会话命令 | 用途 |
| --- | --- |
| `/purge help`、`/purge status` | 查看帮助、启用状态和实际模板路径 |
| `/purge deepseek list` | 列出模板，星号标出当前选择 |
| `/purge deepseek use <名称>` | 按文件名选择模板，省略 `.md` |
| `/purge deepseek source <路径>` | 指定自定义文件 |
| `/purge deepseek on`、`/purge deepseek off` | 启用纯净模式或恢复默认系统提示词 |

模板选择和开关分别保存，全局生效。纯净模式对应配置值 `strict`。开启后，下一次普通 DeepSeek 请求会用去除 YAML 头部后的模板正文和当前工作目录替换默认系统提示词。其他模型和独立分析会话不受影响。

### 添加模板

CLI 和 Web 的普通会话启动时，内置 `/purge` 扩展会在 `<AgentDir>/purge/deepseek/` 补齐缺失的模板，保留已有同名文件。安装模板不改变当前选择或启用状态。Windows 默认目录为 `%USERPROFILE%\.hiro\agent\purge\deepseek\`。仅供本机使用的模板也可以直接放在这个目录下。

要让自定义系统提示词随程序分发，将文件放在 [examples/purge/](../../examples/purge/) 目录下，例如 `compress.md`。[embed.go](../../examples/purge/embed.go) 已用 `//go:embed *.md` 匹配该目录的模板。按[快速开始](../../README.md#快速开始)重新构建。要随 Git 分发，记得把新增的 Markdown 文件纳入版本控制。
