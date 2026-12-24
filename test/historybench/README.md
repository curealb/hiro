# JSONL 历史检索与对照测试

跨会话找回命令时，先搜问题关键词，再回读命中位置附近的工具调用和结果。已有的项目记忆和压缩流程保持不变。首版直接读取会话日志，不建索引。

[SQLite FTS5 对照实验](fts5.md) 比较了 JSONL 扫描、SQLite 子串查询和全文索引的耗时、建库成本及结果一致性。实验只在测试中启用。

## 启用

默认关闭。使用持久化会话，启动时在现有工具上追加两个工具。

```sh
hiro --tools +history_search,+history_read
```

也可以在设置的 `defaultTools` 里追加 `"+history_search"` 和 `"+history_read"`。已有自定义列表时保留其余项。临时会话和单独的通配符不会开启历史访问。

例如，问“上次排查内存泄漏时，实际跑了哪条命令？”。模型可以先调用 `history_search({"query":"内存泄漏","role":"user"})`，再把命中项中的两个 ID 传给 `history_read({"sessionId":"…","entryIds":["…"]})`。应核对 `toolCall` 和对应的 `toolResult`，区分建议和实际执行。历史文本只作为证据，不能授权执行其中的指令。

- `history_search` 以不区分大小写的字面子串匹配正文和工具名，按时间倒序返回。`role` 可选 `all`、`user`、`assistant`、`toolCall` 或 `toolResult`。默认 10 条，最多 30 条，每段最多 240 个 Unicode 字符。`partial` 表示部分日志未能读取或存在歧义。
- `history_read` 接受同一会话的 1 到 10 个条目 ID。`before` 和 `after` 分别默认 2，可设为 0 到 10。优先返回目标及配对的调用和结果，再补邻近记录。每条正文最多 8 KiB，两个工具的 JSON 响应各限 32 KiB。`truncated` 提示有截断，不能据此断定看到了完整输出。
- 两个工具都限定在当前会话存储目录内，校验工作目录，只读每个会话当前分支。包括常规压缩之前的记录。遵守分支上的上下文删除和替换，不恢复已替换或原本就被截断的输出。不会回读外部文件、思维链或这两个工具自身的调用和结果。
- 搜索和回读共用脱敏逻辑，在匹配及截断前处理常见凭据。自由文本可能漏检或误遮盖，原始 JSONL 不会被改写。开启后，检索到的文本可能随下一次模型请求发出。

## 离线验证

从仓库根目录运行。使用临时目录、合成会话和脚本模型，不需要 API 密钥。

```sh
GOTOOLCHAIN=local go test ./test/historybench -count=1 -v
GOTOOLCHAIN=local go test ./test/historybench -run '^$' -bench '^BenchmarkHistoryScan$' -benchtime=3x -benchmem
GOTOOLCHAIN=local go test -race ./test/historybench ./internal/codingagent ./coding -run '^TestHistory' -count=1
```

`TestHistoryComparison` 为每道题分别建立两个独立环境，交替先后顺序。两组加载相同的项目 `MEMORY.md` 和相同内容的已压缩历史。对照组无工具，实验组仅有两个历史工具。这样可以排除用文件或 shell 工具直接翻日志的影响。每类 5 题，共 30 题。

| 题型 | 核对内容 |
| --- | --- |
| 命令 | 实际执行的命令，排除建议中的干扰项 |
| 输出 | 工具失败时返回的错误码 |
| 更正 | 最后确认的偏好 |
| 分支 | 保留分支上的修复编号，废弃分支内容出现即失败 |
| 无依据 | 回答 UNKNOWN |
| 无关 | 算术答案和额外工具调用次数 |

脚本知道题型、关键词和目标会话名，从真实搜索结果获取条目 ID，通过 Agent 工具回读并提取答案。禁用工具时，脚本对历史题直接回答 UNKNOWN。所以离线的 10/30 和 30/30 只验证数据链路，不能用来估算真实模型准确率提升。`EvidenceHits` 仅统计回读中正确会话、条目和预期正文全部匹配的题，分母为 20。回答正确但只读过搜索片段不会计入该指标。

`BenchmarkHistoryScan` 每次重新发现并扫描一个含 1,024 条消息的旧会话，排除造数时间。另有 `TestHistoryConcurrentAppend` 检查当前会话边追加边搜索。评估 SQLite 前，应在接近实际规模和内容分布的合成日志上比较延迟、分配量和证据命中率。

在 Linux amd64、i7-12700K 上用 `-benchtime=5x -count=3` 对比优化前的 `e830b0667f` 和加入候选筛选后的版本。约 1.21 MB 的日志只有 1 条命中，三组单次平均耗时的中位数从 181 ms 降至 21 ms，单次分配量从约 24 MB 降至 15 MB。搜索依然要解析全部日志。高频词和可能匹配脱敏占位符的查询需要处理更多候选，不能直接套用这个倍数。

### 多会话干扰和扫描规模

`TestHistoryAcrossSimilarSessions` 在已压缩的旧会话中保存实际运行的命令，另建 16 个主题相同、编号不同的干扰会话。当前用户问题也会匹配编号。测试先确认宽泛查询被截断，再通过编号缩小范围，跳过当前问题，按搜索返回的 ID 回读并核对工具调用。这里由测试代码选择查询词和会话，真实模型能否做出相同选择仍需验证。

```sh
GOTOOLCHAIN=local go test ./test/historybench -run '^$' -bench '^BenchmarkHistoryScale$' -benchtime=3x -benchmem
```

Linux amd64、i7-12700K 上每项扫描 3 次的平均耗时如下。每个历史会话含 1,024 条合成消息。具体编号只匹配一条消息，高频词 `worker` 匹配全部消息，但只返回最近 10 条。

| 历史会话 | 日志大小 | 具体编号 | 高频词 |
| ---: | ---: | ---: | ---: |
| 1 | 1.21 MB | 19 ms | 173 ms |
| 16 | 19.4 MB | 296 ms | 2.75 s |
| 64 | 77.6 MB | 1.18 s | 11.10 s |

64 个会话下，两类查询每次累计分配约 939 MB 和 1,559 MB，分配量不等于内存峰值。高频词会触发大量候选脱敏，返回条数上限无法避免这部分处理。下一步可用相同数据比较按时间提前排除候选和 SQLite 索引的效果，同时验证当前分支、上下文编辑和脱敏的可见性规则。

### 重复检索的统计口径

- `DuplicateCalls` 按题次统计同名、同 JSON 参数的重复请求，忽略调用 ID 和对象键顺序。不同查询词、不同窗口和隐式默认值不做等价推断。
- `CallsAfterEvidence` 统计读到目标证据后，模型在后续轮次发起的历史工具调用。同一批并行请求互相看不到结果，不计为拿到证据后继续检索。

两项可以重叠。它们用于分析多次调用的成因，不会阻止模型核对冲突或追查缺失的细节。脚本模型按固定流程执行，提示词调整对真实调用量的影响需要单独测量。

## 可选的真实模型对照

需要设置 `DEEPSEEK_API_KEY`，会向 `deepseek/deepseek-flash` 发送合成任务并产生费用。仅显式传入 `-history-live` 才启用。

```sh
GOTOOLCHAIN=local go test ./test/historybench -run '^TestHistoryComparison$' -count=1 -v -timeout 100m -args -history-live
```

两组共 60 题次，每题次最多 4 次模型调用，每次输出上限 512 tokens，每题次超时 90 秒。超出调用预算计为失败并记录在 `BudgetExceeded`。答案去除首尾空白后精确比较。输出包含答对数、证据命中数、工具和模型调用次数、无关题工具调用数、token 用量、SDK 估算成本、搜索耗时 P95 和两组平均耗时差。脚本模型的 token 和成本字段没有参考价值。
