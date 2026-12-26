# AgentRE-Bench V3 配对测评

这套脚本只处理[固定版本](https://github.com/agentrebench/AgentRE-Bench/tree/5fa549251ed2f20a8934c0d7d976b992a6b87a04)的 20 个匿名 PE 样本。只做防御性静态分类，不运行样本。默认的 hiro CLI 和 Web 行为保持不变。

## 如何比较

- **hiro** 走 [`runner.New` 和 `Session.Prompt`](../../internal/analysis/runner/session.go)，保留分析会话的系统提示和授权检查。
- **PiG SDK** 用本地基线提交 `1af518d5ef` 的 `agent/` Go 源码直接创建 `agent.NewAgent`，不设置 hiro 分析系统提示。[构建脚本](build.sh)通过 Go overlay 替换这一包，基线源码从本地 Git 对象读取。两组共用 hiro 的模型驱动、只读工具、输出限制和同一问题，未比较完整的产品 CLI。
- **hiro + purge** 仅在 `--flash` 时增加。[测评适配器](flash.go)在隔离目录用真实的 `builtin:purge` 钩子加载[固定模板](../../examples/purge/code-re.md)，将返回的 strict 提示用于 hiro 的模型请求。工作目录显示为 `.`。独立分析会话平时不加载这个编程扩展。测评不读取或更改用户的开关。
- 每组都只开放 `file_info`、`binary_info`、`hex_view`、`strings_view`、`read_artifact`。每组每个样本使用一个独立进程，运行一次。同一样本的各组串行，默认两组交替先后，Flash 三组轮换六种顺序。不同样本可并行。
- [默认模型](main.go)使用 GPT-6.3 Astra，通过 Responses 的 `text.format` 提交严格 JSON Schema。出站前逐次核对模型名、`xhigh`、`priority`、工具名和工具定义摘要。Flash 使用 `deepseek-flash`，在用户问题末尾附上相同的 Schema 并设置 `response_format=json_object`。逐次核对模型、思考开启、`high`、工具和系统提示。两种模型的请求参数都无法证明服务端实际调度档位。
- [本地校验](scoring.py)拒绝额外正文、未知或重复字段、类型和长度错误。无证据的标签用空数组，允许未知的字段用 `null` 或 `unknown`。评分器只接收通过校验的模型原文。

## 工具预算与结构化提交

测评程序默认执行以下检查。用 `--flash` 选择 DeepSeek 三组，无需额外版本开关。参见[两轮测评报告](../../docs/development/agentre-protocol.md)。

1. **按题计数**。[执行前钩子](budget.go)按原始响应的顺序为工具预留额度。若已用 22 次，本轮提出 5 次，最多只有前 2 次可以执行。即使第 1 次参数错误也占额。其余调用得到拒绝回执，整题仍按原始 27 次提议判超额。
2. **提前收尾**。每轮告知余额。剩余 8 次以内提醒收尾，剩余 1–4 次请求模型关闭并行。模型可能忽略提示，执行端仍限制每题最多 24 次。用完额度或到第 23 轮时禁用工具，为最终提交和可选修正留出空间。
3. **检查提交**。[轮次结束钩子](control.go)在正常停止时用同一份 Schema 检查答案。若能识别唯一的原始对象，格式有误时可在原会话内请求一次修正。重复键、无法解析的内容、截断、取消、模型报错和预算违规都不会触发修正。修正仍占用 24 轮及原有超时额度。
4. **隔离修正**。修正请求只保留系统设置、工具声明、Schema、校验提示和原候选答案。它不带先前的工具回执、参考答案或分数。收尾和修正均核对 `tool_choice=none`，执行端也拒绝工具。修正结果须通过 [`preserves_fields`](scoring.py) 的保守比对，例如允许把布尔字符串改为布尔值，拒绝新增标签或更改文件类型。无法确认字段一致时记 `changed_fields`，计零。

这里借鉴了 Claude Code 的 `SyntheticOutputTool`、`registerStructuredOutputEnforcement` 和 `QueryEngine` 的提交检查与有限重试。hiro 复用 PiG 的 `FinishTurn` 和工具钩子，不额外增加第六个工具。24 次工具总额度来自本测评规则。

## 离线检查

在 hiro 仓库根目录执行。需要仓库指定的 Go 版本、Git、Bash、tar 和 Python 3.10 以上，无需额外 Python 包。

```bash
GOTOOLCHAIN=local go test -race ./bench/agentre
python3 -IB -m unittest discover -s bench/agentre
```

## 真实配对测评

准备好上述固定版本的本地上游目录。目录内需要 `scorer.py`、`version3/tasks_v3.json` 及清单指向的已有样本和参考答案。脚本在调用模型前校验评分器、清单和整批输入的摘要。hiro 的 Git 历史须含基线提交。请使用新的输出目录。

**以下命令会消耗模型额度。** 默认使用本机 Codex 登录，共 40 个会话。运行 [DeepSeek Flash 三组测评](../../docs/development/agentre-protocol.md)时，先在环境里配置 `DEEPSEEK_API_KEY`，将命令中的 `--jobs 4` 换为 `--jobs 5 --flash`，共 60 个会话。密钥只经环境变量传给测评程序，请使用自己构建的二进制。`--consent` 表示同意把各组的工具选段和对话发送给所选模型。脚本不上传文件附件，样本内容可能出现在选段中，请先确认数据范围。

```bash
# AGENTRE_DIR 指向固定版本的上游根目录
: "${AGENTRE_DIR:?请先设置 AGENTRE_DIR}"
(
  set -eu
  test ! -e agentre-results.jsonl && test ! -L agentre-results.jsonl || exit 1
  tmp=$(mktemp -d)
  trap 'rm -rf -- "$tmp"' EXIT
  bash bench/agentre/build.sh "$tmp/bin"
  python3 -B bench/agentre/run.py --upstream "$AGENTRE_DIR" \
    --hiro "$tmp/bin/hiro" --pig "$tmp/bin/pig" \
    --out "$tmp/results" --jobs 4 --consent
  cat "$tmp"/results/*.json > "$tmp/paired.jsonl"
  # 仅保留脱敏结果，拒绝覆盖既有文件
  (set -C; cat "$tmp/paired.jsonl" > agentre-results.jsonl)
)
```

## 复现旧协议

要复现[上轮 Flash](../../docs/development/agentre-flash.md)或[上轮 GPT](../../docs/development/agentre-comparison.md)，先从仓库根目录创建独立工作树。请在该工作树中重新构建并按对应版本的说明运行。

```bash
git worktree add --detach ../hiro-agentre-legacy ffef142f887e97cd191ff0e4115c413035e60ad3
cd ../hiro-agentre-legacy
```

该提交默认使用旧协议。按此目录内的 `bench/agentre/README.md` 操作，Flash 使用 `--jobs 5 --flash`，GPT 使用 `--jobs 4`。模型会有波动，重建环境不能保证逐题得分相同。

## 如何复算

同一份答案产生两种分数，满分均为 100。每个样本最多 24 轮模型请求，外层进程超时为 420 秒。按模型实际发出的工具调用事后检查 1–24 次预算，失败调用计入。并行批次可能越界，整题按零分处理。超时、缺答、校验失败、样本变更等也按零分处理。每组分母固定为 20。

| 记录字段 | 含义 |
| --- | --- |
| `arm`、`id` | 组别和清单任务 ID，`u` 与 `s` 分别表示保留和去除符号 |
| `model`、`effort`、`template_sha256` | Flash 组的模型和思考档位，只有 purge 组记录模板摘要 |
| `full` | 上游仓库冻结版 `score_sample` 的 `final_score × 100`，保留所有适用项 |
| `triage` | 仅在 `file_type`、`encoded_strings`、`techniques`、`anti_analysis`、`injection_details` 当题适用的字段内归一化原权重，保留范围内的误报惩罚 |
| `fields` | 每个适用项的原始分、两种权重，三者均使用百分制。权重来自参考答案，模型漏答仍计零 |
| `penalty`、`losses` | 截断前罚分与失分类别。`excluded_*` 标记专项未覆盖的项，`spurious_*` 标记不适用字段上的断言 |
| `requests`、`verified`、`tokens` | 模型请求、出站参数核对次数、各轮返回的总 token 用量之和，不能据此推算实际费用 |
| `tools`、`tool_errors`、`toolset` | 工具调用次数、末次请求历史中可见的失败回执数、工具定义 SHA-256 |
| `protocol`、`first_format`、`final_format` | 当前记录用 `protocol="v2"` 标明协议，并记录首次、最终格式诊断。`ok` 表示格式有效，`not_submitted` 表示未收到可校验的提交。是否计分以 `error` 为准 |
| `control` | `requested` 是模型提议数，`admitted` 和 `rejected` 只统计到达执行前钩子的调用。参数无效的调用可能更早失败。`executed` 和 `failed` 记录实际执行回执及其中的错误数，`closed_turns` 和 `repairs` 记录禁用工具的轮数及修正次数 |
| `unchanged`、`seconds`、`error` | 样本字节及目录核验、单次耗时、失败类别（成功为空） |

逐项复算时，将每个字段的 `score × 对应权重 / 100` 求和，减去相应罚分，最低为零。已保存的字段数值有舍入，单项重算可能相差 0.01 分。结果不包含工具原文、模型答案或参考答案。模型进程的标准输出只供评分脚本在内存中读取，请勿重定向记录。
