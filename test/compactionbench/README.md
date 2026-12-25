# Compaction Benchmark Runner

一次启动运行一个任务。每行输入一条 JSON 用户消息，Runner 在同一个
`coding.Session` 中执行完整工具循环，每轮完成后立即输出一行 JSON。
关闭标准输入结束任务。切换压缩策略、窗口或任务时启动新进程。
通过 Harbor 运行公开任务见 [EvoDev-Bench](#evodev-bench)。
需要限制费用时使用[带预算的全量评测](#带预算的全量评测)。单独运行 Go 命令或
`evodev.py --run` 会直接使用模型凭据，**没有人民币总限额**。

## 第一阶段离线验收

在 Linux 上准备 Go 工具链和本地模块缓存、Python 3.11+、可运行用户命名空间的
`bwrap`、Bash 和 curl。以下命令使用临时工作区、模拟模型、Unix 套接字和回环服务。
不需要 Harbor、Docker、远端模型或密钥。

```sh
mkdir -p test/compactionbench/runs
python3 -B test/compactionbench/offline.py --runs 10 > test/compactionbench/runs/phase1.json
```

`offline.py` 要求所选测试全部执行，任何失败或跳过都会使进程非零退出。JSON 列出通过的
顶层测试和每次冷启动样本。单独运行 `go test` 时，无法使用 bwrap 的机器会跳过需要它的测试。
压缩包只选取 Go 微压缩和上下文编辑测试，另由 Session 和 Runner 覆盖笔记命中与摘要回退。
上游 Pi 源码、TypeScript 对照和性能基线测试独立运行。

| 配置 | 会话行为 |
| --- | --- |
| `full-summary` | 基础工具和 PiG 原始全量摘要压缩 |
| `multi-tier` | 基础工具、多层压缩、滚动会话笔记和项目记忆 |
| `full` | 在 `multi-tier` 上注册 subagent、enter_plan_mode、exit_plan_mode，启用 Bash 沙箱、审批和编辑护栏 |

`full` 是专门接线的评测配置。它允许模型自行选择计划和委派。
`full_test.go` 用固定模型响应驱动 Session，检查模型收到的工具、真实文件变化、审批前后状态、
拒绝与取消、旧授权、外部改动、回滚、代理请求、父子权限、后台收尾、用量和跨会话记忆隔离。
`TestFullCompaction` 复用原生和 65,536 窗口的五轮用例。预编排响应只验证机制是否按预期执行。

耗时测试交替运行 `full-summary` 和 `full`。两组使用相同 Flash 请求协议、原生窗口及
`test/evals/pigeval/mockllm.py` 固定应答。进程总耗时包含启动、沙箱预检、一次对话和后台收尾。
`turn_ms` 只覆盖前台轮次。项目记忆提取返回空列表时仍计一次请求。模拟延迟和请求体字节数
无法预测真实模型的解题率或账单。

### 运行边界

- `full` 在首个请求前实际试运行 bwrap，失败直接退出。Harbor 还会在任务容器内预检。
  宿主机支持 bwrap 不保证镜像内已安装或容器允许嵌套命名空间。不会自动修改容器权限。
- 默认 Bash 使用独立网络命名空间。指定 `-proxy-domains` 会启用网络及代理环境变量，
  域名限制仅适用于遵循代理的客户端。文件工具直接运行在 Runner 进程内。
  所有策略都应在无真实凭据的独立任务环境中运行，不能把这些检查视为整机隔离。
- 默认模拟审批人逐次同意需要询问的操作，并批准非空计划。可用
  `-tool-approvals allow_session,deny,cancel,allow_once -plan-approvals reject,approve`
  复现实验。两条脚本分别按询问顺序消费，耗尽后拒绝，父子共享工具审批序列。
  硬拒绝和自动允许不消耗脚本。并发任务的询问顺序可能变化。
- 普通试验不复用记忆。跨会话实验才同时指定 `-project-memory-root` 和固定 `-cwd`。
  每个实验组使用不同的私有目录。项目索引按工作路径隔离，每次新建会话都从空笔记开始。

## 离线试跑

在仓库根目录执行以下命令。内置的 `test-faux` 模型使用固定测试用例，无需 API 密钥。

```sh
PIG_TEST_FAUX=1 GOTOOLCHAIN=local go run ./test/compactionbench \
  -model test-faux/faux-1 -strategy multi-tier -window 65536 <<'EOF'
{"prompt":"Remember this exact code: letters A L P H A digits 7 7 4 9"}
{"prompt":"What was the code I told you to remember?"}
EOF
```

两行输出应具有相同的 `session_id`，第二行的 `text` 为 `ALPHA-7749`。
将 `-strategy` 改成 `full-summary` 可测试原始策略。去掉 `-window` 使用模型原生窗口。
此例验证多轮会话。要验证实际触发压缩，运行下面的测试。

```sh
GOTOOLCHAIN=local go test ./test/compactionbench -run TestCompactionUsesActiveWindowAndStrategy -v
```

测试连续五次读取同一文件，比较原生窗口与 65,536 token 窗口下的会话记录。
在小窗口下，`full-summary` 写入摘要，`multi-tier` 清理两条旧工具结果并保留最近三条。

## 运行参数

| 参数 | 默认值 | 说明 |
| --- | --- | --- |
| `-model` | `deepseek/deepseek-flash` | 使用 PiG 模型目录中的固定模型，真实调用会产生费用 |
| `-strategy` | `full-summary` | `full-summary`、`multi-tier` 或 `full`，后者需要 bwrap |
| `-window` | `0` | 0 使用原生窗口，指定值须大于预留量且不超过原生窗口 |
| `-cwd` | 临时空目录 | 指定已有工作目录时，工具直接修改其中的文件 |
| `-timeout` | `30m` | 每轮执行时限 |
| `-memory-timeout` | `1m` | 任务结束时分别等待后台子代理和记忆任务的时限 |
| `-metrics` | 关闭 | 把本次任务的指标写入一个新 JSON 文件，文件已存在时在首轮前退出 |
| `-snapshot-dir` | 关闭 | 在新目录中保存自动压缩前的原始会话，包含敏感内容 |
| `-replay` | 关闭 | 只回放一个快照，每个变体输出一条 JSON |
| `-gateway-socket` | 关闭 | 通过宿主机 Unix 套接字调用指定的 DeepSeek 费用网关 |
| `-report-usage` | 关闭 | 每次回复附加 `usage`，值为回复时累计入账的用量，供 Harbor 计算增量 |

真实模型通过环境变量读取凭据，默认模型使用 `DEEPSEEK_API_KEY`。
Runner 使用独立的临时配置根目录、内存设置和内置工具，跳过本地扩展和资源发现。
会话历史仅在进程内保留。会话笔记与项目记忆默认在退出时清理。
评测时为每次运行准备独立的容器和工作区。

输入至少一行，每行包含非空的 `prompt` 字符串，行长上限为 8 MiB。
输出字段为 `turn`、`session_id`、`strategy`、`model`、`context_window`、
`thinking_level` 和 `text`。输入无效、模型运行失败或等待超时时，Runner
向标准错误写入原因并以非零状态退出。读取最后一行后仍应检查退出状态。

## 采集单次任务指标

把指标放在任务工作区外。下面的命令会生成一个独立目录，标准输出仍然只包含每轮回复。

```sh
results=$(mktemp -d)
PIG_TEST_FAUX=1 GOTOOLCHAIN=local go run ./test/compactionbench \
  -model test-faux/faux-1 -strategy multi-tier -window 65536 \
  -metrics "$results/metrics.json" <<'EOF'
{"prompt":"What is 20+22?"}
EOF
cat "$results/metrics.json"
```

会话启动后，Runner 在输入结束或运行失败时等待后台任务，随后写出报告。
用 `session_id` 关联回复与指标。报告不写入提示词、回复、工具参数、笔记、摘要和错误原文。

| 字段 | 统计口径 |
| --- | --- |
| `status`、`turns` | 任务和每次有效输入的执行状态，取值为 `ok`、`failed`、`timeout` 或 `cancelled`。每轮耗时包含工具与同步压缩，单位为毫秒 |
| `tool_calls`、`tool_results`、`tool_errors` | 会话记录中的调用和返回数量，以及执行结束事件中的错误次数 |
| `auto_retries`、`summary_retries`、`breaker_skips` | 主请求重试、摘要重试和熔断跳过的次数 |
| `compactions` | 按发生顺序记录触发轮次、原因、方法、状态和耗时。一次 `micro` 对应一批清理，附清理条数及估计节省量。完整压缩附压缩前 token 数和压缩后估计值 |
| `memory_jobs` | 按触发轮次标记 `session_memory` 和 `project_memory` 的结果。状态包括 `updated`、`skipped`、`failed`、`cancelled`，另附跳过原因、笔记字节数或项目文件数 |
| `memory_busy_skips` | 上一个后台任务仍在运行，当前轮未启动新任务的次数 |
| `memory_wait_ms`、`memory_wait_status` | 退出时等待后台任务的耗时与结果。等待超时的报告可能缺少尚未入账的用量 |

`full` 增加 `mechanisms`，记录权限与护栏检查序列（工具名、判定来源、是否阻止）、
计划是否批准、Bash 启动钩子次数、代理拦截数、留存的回滚检查点数和后台任务终态。
单次写入可能同时经过权限和编辑检查。实际副作用由离线测试单独断言。

在 `multi-tier` 和 `full` 下，`method=session_memory` 表示命中会话笔记，`llm_summary` 表示回退到模型摘要。
在 `full-summary` 下，`llm_summary` 是常规摘要。统计成功次数时只选 `status=ok`。
`since_memory_trigger` 估算从上次成功更新的调度点到复用笔记之间新增的消息数和工具调用数。
后台实际读取对话可能晚于调度时间。没有已知调度点或读取期间恰好完成更新时省略此字段。

`usage.total` 取自 PiG 的 `SessionManager.Accounting()`，分项从完整会话记录归类一次。
`main` 为主对话，`summary` 为压缩摘要，`session_memory` 和 `project_memory` 为两类后台调用，
`subagent` 记录子代理用量，`other` 包含工具结果携带的用量、缓存预热等。各项的 `total_tokens` 均为
`input + output + cache_read + cache_write`。费用 `cost_usd` 使用 PiG 记录的供应商费用或模型目录估价。
未记录的用量无法补算。模型返回“无需保存”时，调用仍可能计费。

后台失败不会改变前台成功状态。`test-faux` 默认缺少项目记忆提取的 JSON 应答，
因此离线示例可能同时出现 `status=ok` 和项目记忆 `failed`。用以下测试验证两类写入、跨轮归属和费用分项。

```sh
GOTOOLCHAIN=local go test ./test/compactionbench/... -run 'Test(Memory|UsageAttribution|MetricsFile)'
```

## EvoDev-Bench

采用 [EvoDev-Bench v2](https://github.com/EachSheep/EvoDev-Bench/blob/main/README.md)
的 [Harbor 多轮协议](https://docs.harborframework.com/tasks/multi-step)。
每次试验复用一个 Linux Docker 容器、一个工作区和一个 PiG 进程。
Harbor 根据 `task.toml` 的 `[[steps]]` 顺序调用 `PiG.run` 和 `PiG.resume`，
每轮只向 Runner 发送当前指令，随后运行官方累积测试。每个任务的奖励为各轮奖励均值。
不同重复、策略和窗口分别启动试验，互不共享记忆。

### 准备环境

需要 Go、Python 3.12+、uv、Docker Compose、curl、GNU tar 和 zstd。
以下命令从仓库根目录执行，构建产物、数据和结果保留在仓库外。

```sh
bench=test/compactionbench
work=$(mktemp -d)
echo "$work"
uv venv --python 3.13 "$work/venv"
py="$work/venv/bin/python"
uv pip install --python "$py" -r "$bench/requirements.txt"
GOTOOLCHAIN=local GOOS=linux CGO_ENABLED=0 go build -trimpath -o "$work/runner" "./$bench"
export HARBOR_TELEMETRY=0
bash "$bench/fetch_evodev.sh" "$work/data"
tasks="$work/data/evocodebench_wotraj"
```

下载脚本固定 [Hugging Face 任务包版本](https://huggingface.co/datasets/eachsheep/EvoDev-Bench/tree/5d420f13076df367f857a6416d11e14c73e0d92c/archives)，
校验 SHA-256，仅解压任务包。数据集标注为 CC BY-NC 4.0。已有完整数据集时可直接设置 `tasks`。
Runner 的编译架构须与 Docker 匹配。适配器依赖 Harbor 0.31.0 的 Docker Compose
接口定位主容器，使用 `docker exec -i` 保持双向输入输出。升级 Harbor 时需重跑以下测试。

### 不调用付费模型的验证

```sh
PIG_BENCH_RUNNER="$work/runner" PIG_EVODEV_TASKS="$tasks" \
  "$py" -B -m unittest discover -s "$bench" -p test_harbor.py -v
"$py" "$bench/evodev.py" --tasks-dir "$tasks" --runner "$work/runner" --jobs-dir "$work/jobs"
```

第一个命令用 `test-faux` 跑两次四轮 Docker 测试和一次取消测试，检查会话连续、工具写入、
前一轮评分文件清理、奖励均值、费用和超时退出。第二个命令读取 26 个任务和 227 条指令，默认只打印计划。
两种策略分别使用原生窗口和 65,536 token 窗口，每组 78 次试验，共 312 次试验、2,724 轮。

### 自选模型直接运行（不限额）

真实调用会产生费用。以下命令从宿主机环境变量读取 `DEEPSEEK_API_KEY`，
只向 Runner 进程传递指定密钥。容器内的工具可以访问该进程环境，建议使用评测专用密钥。
任务镜像缺少系统 CA 证书包时，适配器为 Runner 提供 Harbor 依赖的 `certifi` 公共根证书。
配置其他模型时同时设置 `--model provider/model` 和 `--key-env` 对应的环境变量名。

```sh
"$py" "$bench/evodev.py" --tasks-dir "$tasks" --runner "$work/runner" \
  --jobs-dir "$work/single" --task theme_d1_w1_code_build_greenfield_implementation \
  --strategy multi-tier --window 65536 --samples 1 --run
```

全量运行使用以下命令。默认每次只运行一个容器，可用 `--concurrency` 调整。
只测原生窗口时指定 `--window 0`。已存在的同名任务组会在启动前报错。
首次构建要从网络下载工具链。网络较慢时可加 `--build-timeout-multiplier 3`，
仅把容器构建时限扩大到三倍，Agent 和评分器的时限保持原值。

```sh
"$py" "$bench/evodev.py" --tasks-dir "$tasks" --runner "$work/runner" \
  --jobs-dir "$work/jobs" --samples 3 --run
```

单独选择完整配置时传 `--strategy full`。默认运行 `full-summary` 和 `multi-tier`。
每组的输出位于 `<jobs-dir>/<strategy>-<native 或窗口值>/`。

- `<trial>/result.json` 中的 `step_results` 包含逐轮奖励、用量增量和会话标识。
- `<trial>/steps/<最后一轮>/agent/metrics.json` 保存后台记忆收尾后的完整 PiG 报告。
- 异步调用按入账时间计入 Harbor 各轮，最后一轮含收尾增量。记忆任务的触发轮次看 `memory_jobs[].turn`。
  Runner 已将这些费用计入总额，不能与 Harbor 的费用相加。
- 每组完成后检查轮次、评分、会话标识、token 和费用。缺失或不一致时以非零状态退出，
  保留 Harbor 的原始结果供排查。

## 带预算的全量评测

完成上面的 Harbor 安装和 EvoDev 数据准备后，下载
[Harbor SWE-bench Verified](https://hub.harborframework.com/orgs/swe-bench/datasets/swe-bench-verified/latest/readme)
单轮任务。下载器固定数据集内容哈希，保留每个任务的内容引用，下载中断后可以重复执行。
只下载任务定义。首次执行对应的试验时，Docker 会拉取或构建镜像。
`datasets.lock.json` 保存两套数据的版本、EvoDev 压缩包 SHA-256、各 SWE 任务的内容引用和全部
526 个任务的 Harbor 校验值。启动器在创建任何付费任务之前逐项核对内容。

```sh
"$py" "$bench/fetch_swe.py" "$work/control"
swe="$work/control/swe-bench-verified"
"$py" "$bench/campaign.py" --runner "$work/runner" --tasks-dir "$tasks" \
  --swe-dir "$swe" \
  --jobs-dir "$work/full" --budget-cny 20 --replay
```

上面只校验数据和打印规模。运行时设置宿主机 `DEEPSEEK_API_KEY`，在命令末尾加 `--run`。
`--replay` 会保存原始会话和笔记，并在每对任务结束后回放候选组的压缩快照。
传 `--candidate full` 可将默认的 `full-summary` 和 `multi-tier` 配对改为 `full-summary` 和 `full`。
仅保存时用 `--snapshots`。默认两项都关闭。每个输出目录只能启动一次。

| 数据集 | 任务 | 每个任务轮数 | 每个配置重复 | 两策略 × 两窗口试验数 | 总轮数 |
| --- | ---: | ---: | ---: | ---: | ---: |
| EvoDev-Bench | 26 | 合计 227 轮 | 3 | 312 | 2,724 |
| SWE-bench Verified | 500 | 1 | 1 | 2,000 | 2,000 |

每个任务分别使用 65,536 与原生 1,000,000 token 窗口。每一对试验使用相同模型
`deepseek/deepseek-flash`、任务、窗口和重复编号，分别启动独立容器、会话和记忆目录。
按任务轮数从少到多安排 EvoDev，每次先运行缩小窗口的两种策略，再运行原生窗口。
完成三轮重复后独立执行 SWE。小预算下的前几个任务有选择偏差，不能代表全量成绩。
两种策略沿用默认记忆行为。项目记忆写入有成本，试验之间隔离，不估计跨任务积累的长期收益。

### 限额和重跑

- 仅宿主机网关持有真实密钥。容器使用占位凭据和只读挂载的 Unix 套接字。
  网关固定目标 API 和模型，限制单请求最多输出 65,536 token。PiG 若请求更小的额度则保留原值。
- 按 [DeepSeek 公开价格](https://api-docs.deepseek.com/zh-cn/quick_start/pricing/)
  的高峰价计算。默认 Flash 每百万 token 的缓存命中输入、未命中输入和输出分别按 ¥0.04、¥2、¥8 计。
  如需 Pro，用 `--model deepseek/deepseek-v4-pro` 显式指定，单价分别为 ¥0.30、¥9、¥27。
  网关拒绝请求与所选模型不一致的调用。
  运行前核对 `budget.py` 中的单价和模型限制。人民币账本用整数微元记账，按请求向上取整。
  账本是按峰值估算的上界，实际账单还受时段和折扣影响。PiG 的美元估价仅用于策略比较。
- 每次请求先把最坏情况写入 `ledger.jsonl` 并同步到磁盘。按 1,048,576 个未命中输入
  和 65,536 个输出为 Flash 预留 ¥2.621440，Pro 预留 ¥11.206656。已计入费用、在途预留和下一笔预留的总和不得超过限额。
  额度不足时请求排队，包括摘要、重试、后台记忆和回放。耗时包含排队时间。
  每次收到用量才释放差额。若用量缺失则保留整笔并停止。下一笔无法预留时停止，可能有较大余额。
- `--budget-cny 20` 限制本次模型费用，未计本机 Docker 存储和计算开销。
  已结算但因试验失败而退出时，可在新的输出目录使用相同总限额及
  `--carry-from 旧目录`。这会从头排队，并把旧账本累计费用带入新账本。
  只允许从已停止、没有在途请求的 error 状态结转一次。输出配置改变时两批分开报告。

## 固定快照归因

`coding.Session.runAutoCompaction` 通过熔断检查后、执行阈值微压缩或溢出摘要之前，
调用显式启用的 `BeforeAutoCompaction`。快照包含活动分支完整记录、先前的上下文编辑、
触发原因、窗口、模型、会话笔记和重试标记。原始文件权限为 0600。快照可能含源代码、
工具输出和敏感信息，使用受限结果目录，勿提交或公开上传。

`ReplayAutoCompaction` 在独立的临时会话中重建同一分支，直接走生产自动压缩路径，不执行下一轮工具。
每个快照比较 `full-summary`、`multi-tier-without-notes` 和 `multi-tier-frozen-notes`。
后两者只差快照中的会话笔记。会话没有笔记或微压缩已经足够时，两者可能走同一路径。
项目记忆不参与该同步决策，成本在主实验单列。回放衡量压缩方法、上下文大小和增量调用费用，
不会给出后续任务正确率。历史与轮内前缀可能分别消耗一次摘要调用。

以下示例使用本地假模型，无需密钥。

```sh
mkdir -p "$work/fixture"
awk 'BEGIN {for(i=0;i<400;i++) printf "%0109d\n",0}' > "$work/fixture/parity-read-target.txt"
export PIG_TEST_FAUX=1 PIG_TEST_FAUX_SCENARIO=parity-basic
for i in 1 2 3 4 5; do echo '{"prompt":"Run: read parity-read-target.txt"}'; done |
  "$work/runner" -model test-faux/faux-1 -strategy multi-tier -window 65536 \
  -cwd "$work/fixture" -snapshot-dir "$work/snapshots"
"$work/runner" -model test-faux/faux-1 -replay "$work/snapshots/0001.json"
```

## 报告与验证

```sh
"$py" "$bench/report.py" "$work/full"
PIG_BENCH_RUNNER="$work/runner" PIG_EVODEV_TASKS="$tasks" PIG_SWE_TASKS="$swe" \
  "$py" -B -m unittest discover -s "$bench" -v
GOTOOLCHAIN=local go test ./test/compactionbench/...
GOTOOLCHAIN=local go vet ./test/compactionbench/... ./coding
```

- `plan.json` 是全量清单，`status.json` 在每对试验切换时刷新。运行中费用看
  `ledger.jsonl` 最新一行的 `spent` 和 `reserved`，单位为微元。
- `report.py` 可以在运行中执行，也能读取普通 `evodev.py` 作业目录。生成
  `report.md`、`report.json` 和逐试验 `trials.csv`。全量启动器在每对试验结束和退出时刷新报告。
  失败、缺轮、缺指标、会话不一致和核账失败的记录单列，不补零。
- 按数据集、模型、配置窗口、实际窗口和思考等级分组。策略表列出完整试验的均值。
  配对时任务名与内容哈希必须一致。全量作业匹配重复编号，普通 Harbor 作业只比较重复数相等的任务。
  先对每个任务的重复求均值，再按任务等权计算候选组减 `full-summary`。两个候选组分别配对。以任务为单位重采样
  2,000 次计算 95% 区间，随机种子为 42。单一任务不报告区间。
- `note_hit_rate` 是成功完整压缩中的会话笔记命中比例。`post_compaction_reward`
  只计首次成功压缩所在轮结束后的轮次。微压缩清理量、重复完整压缩次数、工具错误和两类记忆用量
  分别报告。压缩事件数与模型请求数可不同。回放结果单独保存为 `*.replay.jsonl`，
  按快照内容哈希检查三种变体是否相互匹配。
- 单独运行 SWE 可使用 `evodev.py --suite swebench-verified --tasks-dir "$swe"`，
  同时传入 `--runner`、`--jobs-dir`。默认每组 500 次单轮试验，评分为独立的二元奖励。

## 全量模型费用估算

以下按 4,724 轮、每轮所有主模型请求累计 token 和 [DeepSeek Flash 单价](https://api-docs.deepseek.com/zh-cn/quick_start/pricing/)估算。
额外预留 20% 给摘要、记忆、重试和回放。数字是规划假设，未用完整真实任务校准。
长推理、工具输出和缓存未命中都可能显著增加费用。

| 每轮未命中输入 | 缓存命中输入 | 每轮输出 | 全部空闲价 | 全部高峰价 |
| ---: | ---: | ---: | ---: | ---: |
| 10,000 | 50,000 | 10,000 | ¥289 | ¥578 |
| 30,000 | 100,000 | 20,000 | ¥635 | ¥1,270 |
| 100,000 | 200,000 | 40,000 | ¥1,497 | ¥2,993 |

按中间一行，高峰价每轮主模型成本为 0.224 元。计入预留后，EvoDev 约 732 元，
SWE 约 538 元。实际组合要按各任务的成功率、重试次数、窗口和分时价格重新估算。
启动器始终按高峰价控制支出，不能根据空闲价预计可完成的数量。
