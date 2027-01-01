# 构建与测试

在仓库根目录使用[仓库指定的 Go 版本](../../.go-version)构建。Go 会将 Web 静态资源、分析 Skills 和 DeepSeek 提示词嵌入可执行文件。使用仓库已有的前端资源时无需安装 Node.js。

## 构建当前平台

[快速开始](../../README.md#快速开始)中的 `go build -o ./bin/ ./cmd/hiro` 按当前平台自动生成文件名。也可以显式指定输出路径。

**Linux 或 WSL（Bash）**

```bash
GOTOOLCHAIN=local go build -o ./bin/hiro ./cmd/hiro
```

**Windows（PowerShell）**

```powershell
go build -o ./bin/hiro.exe ./cmd/hiro
```

## 在 Linux 或 WSL 下交叉编译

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

## 更新内置资源

修改 Web 前端时，使用仓库指定的 [Node.js 24.22.2](../../.node-version) 更新静态资源。

```bash
npm --prefix web ci
npm --prefix web run build
```

然后按上面的平台命令重新编译并重启 hiro。提交前端修改时，一并提交 [internal/webui/dist/](../../internal/webui/dist/) 的变化，供 Go 通过 `go:embed` 嵌入。Git 会忽略 `bin/` 下的本地程序和 `web/node_modules/`。

只修改[内置 Skills](../../internal/analysis/skills/) 或 [DeepSeek 提示词](../usage/sessions.md#deepseek-提示词)时，直接重新编译 Go 程序即可。

## 运行测试与静态检查

按改动范围选择命令。修改 Web 界面时，按 [Web 开发指南](../../web/README.md)准备依赖和浏览器，再构建前端并运行测试。

有 GNU Make 时，运行 `make help` 查看[日常命令](../../Makefile)和 [SDK 与上游维护命令](../../automation/make/maintenance.mk)。

| 命令 | 作用 |
| --- | --- |
| `make check` | 构建 hiro，运行默认范围的测试和 `go vet` |
| `make test`、`make vet` | 默认覆盖命令入口、分析、Web、更新日志和 purge。可用 `make test PKGS=./internal/analysis/...` 指定范围 |
| `make web-build`、`make web-test` | 前者更新静态资源，后者编译程序并运行浏览器测试。修改前端后按此顺序执行 |
| `make lint`、`make secrets` | 使用 [configs/](../../configs/) 中的规则运行 Go 检查和 Git 历史凭据扫描，后者需要本机安装 Gitleaks |
| `make clean` | 仅移除 `bin/hiro` 和 `bin/hiro.exe`，保留目录中的其他文件 |

验证工具调用、子代理协作、沙箱权限或 Web 状态时，参见 [Agent 验收规范](acceptance.md)。真实模型验收需要单独启用，会消耗模型额度。

### 按模块选择 Go 测试或静态检查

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
