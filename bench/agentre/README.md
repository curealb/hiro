# AgentRE-Bench V3 配对测评

这套脚本只处理[固定版本](https://github.com/agentrebench/AgentRE-Bench/tree/5fa549251ed2f20a8934c0d7d976b992a6b87a04)的 20 个匿名 PE 样本。只做防御性静态分类，不运行样本。默认的 hiro CLI 和 Web 行为保持不变。

## 两组如何比较

- **hiro** 走 [`runner.New` 和 `Session.Prompt`](../../internal/analysis/runner/session.go)，保留分析会话的系统提示和授权检查。
- **PiG SDK** 用本地基线提交 `1af518d5ef` 的 `agent/` Go 源码直接创建 `agent.NewAgent`，不设置 hiro 分析系统提示。[构建脚本](build.sh)通过 Go overlay 替换这一包，基线源码从本地 Git 对象读取。两组共用 hiro 的模型驱动、只读工具、输出限制和同一问题，未比较完整的产品 CLI。
- 两组都只开放 `file_info`、`binary_info`、`hex_view`、`strings_view`、`read_artifact`。独立进程只处理一个匿名样本。每组每个样本一次，同一样本的两次运行串行，按清单序号交替先后。不同样本可并行。
- [模型适配](main.go)逐次核对出站模型名、`xhigh`、`priority`、工具名及完整工具定义摘要，兼容 `input` 中的配置与工具声明。服务端实际调度档位无法从这些请求参数推断。
- [答案契约](scoring.py)通过 Responses 的 `text.format` 提交严格 JSON Schema。本地再次拒绝额外正文、未知或重复字段、类型和长度错误。无证据的标签用空数组，允许未知的字段用 `null` 或 `unknown`。不改写模型答案。

## 离线检查

在 hiro 仓库根目录执行。需要仓库指定的 Go 版本、Git、Bash、tar 和 Python 3.10 以上，无需额外 Python 包。

```bash
GOTOOLCHAIN=local go test ./bench/agentre -run '^TestWireContract$'
python3 -IB -m unittest discover -s bench/agentre
```

## 真实配对测评

准备好上述固定版本的本地上游目录。目录内需要 `scorer.py`、`version3/tasks_v3.json` 及清单指向的已有样本和参考答案。脚本在调用模型前校验评分器、清单和整批输入的摘要。hiro 的 Git 历史须含基线提交。请使用新的输出目录。

**以下命令会消耗模型额度。** 需要本机 Codex 的有效登录。`--consent` 表示同意把本批样本的工具选段和对话发送给模型，覆盖两组共 40 个会话。脚本不上传文件附件，不复制登录凭据。样本内容可能出现在选段中，请先确认数据范围。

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

## 如何复算

同一份答案产生两种分数，满分均为 100。每个样本最多 24 轮模型请求，外层进程超时为 420 秒。按模型实际发出的工具调用事后检查 1–24 次预算，失败调用计入。并行批次可能越界，整题按零分处理。超时、缺答、校验失败、样本变更等也按零分处理。每组分母固定为 20。

| 记录字段 | 含义 |
| --- | --- |
| `arm`、`id` | 组别和清单任务 ID，`u` 与 `s` 分别表示保留和去除符号 |
| `full` | 上游仓库冻结版 `score_sample` 的 `final_score × 100`，保留所有适用项 |
| `triage` | 仅在 `file_type`、`encoded_strings`、`techniques`、`anti_analysis`、`injection_details` 当题适用的字段内归一化原权重，保留范围内的误报惩罚 |
| `fields` | 每个适用项的原始分、两种权重，三者均使用百分制。权重来自参考答案，模型漏答仍计零 |
| `penalty`、`losses` | 截断前罚分与失分类别。`excluded_*` 标记专项未覆盖的项，`spurious_*` 标记不适用字段上的断言 |
| `requests`、`verified`、`tokens` | 模型请求、出站参数核对次数、各轮返回的总 token 用量之和，不能据此推算实际费用 |
| `tools`、`tool_errors`、`toolset` | 工具调用次数、末次请求历史中可见的失败回执数、工具定义 SHA-256 |
| `unchanged`、`seconds`、`error` | 样本字节及目录核验、单次耗时、失败类别（成功为空） |

逐项复算时，将每个字段的 `score × 对应权重 / 100` 求和，减去相应罚分，最低为零。已保存的字段数值有舍入，单项重算可能相差 0.01 分。结果不包含工具原文、模型答案或参考答案。模型进程的标准输出只供评分脚本在内存中读取，请勿重定向记录。
