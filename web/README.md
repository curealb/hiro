# hiro Web 开发

界面使用 React、TypeScript、Lexical 和 Vite。`src/harness/` 保留了 [DeepSeek Harness 客户端](https://github.com/deepseek-ai/deepseek-harness/tree/e018ed8b99eca2bef24dcd5299146e4e9ab002c4/packages/client) 的部分组件和样式，来源与许可见 [第三方声明](../THIRD_PARTY_NOTICES.md)。`src/api.ts` 通过同源 HTTP 和 SSE 连接 `internal/webui`，由 Go 端持有 hiro 会话、模型凭据与审批队列。

从仓库根目录运行。修改前端时使用 Node.js 22.12 或更高版本。

```bash
npm --prefix web ci
npm --prefix web run build
GOTOOLCHAIN=local go build -o ./bin/hiro ./cmd/hiro
./bin/hiro web --no-open
```

构建会执行类型检查并更新 `internal/webui/dist/`。此目录通过 `go:embed` 随二进制分发，前端源码、锁文件和构建产物应同步更新。浏览器刷新前需要重新编译并重启 hiro。

## 测试

先执行上面的构建。浏览器测试使用 Playwright，可指定已有 Chromium 路径，也可通过 `node web/node_modules/playwright-core/cli.js install chromium` 安装后省略 `CHROMIUM_BIN`。

```bash
GOTOOLCHAIN=local go test -race ./internal/webui ./internal/codingagent/permissions
GOTOOLCHAIN=local go test ./coding/cli -run '^TestWeb'
CHROMIUM_BIN=/path/to/chromium npm --prefix web test
```

测试在临时目录运行实际的 hiro 二进制，使用内置测试模型和本机流式模拟服务。测试不继承个人模型凭据和会话。可通过 `HIRO_BIN` 指定另一个二进制的绝对路径，通过 `SCREENSHOTS` 指定截图目录。
