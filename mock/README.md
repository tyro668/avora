# mock/：LMBP 的服务端模拟实现

> 网关、存储和设备端已移到 `internal/lmbp/*`，作为正式代码使用。本目录只保留业务服务模拟（`saas/`）、假模型、演示和 `lmbpmock` 命令行。

本目录提供业务服务（SaaS）的模拟实现，配合 `internal/lmbp` 中的参考网关与设备端使用。协议说明见 [docs/lmbp-spec.md](../docs/lmbp-spec.md)。

| 包 | 作用 |
|---|---|
| `saas/` | Mock 业务服务：登录、`/link` 配对页、设备列表、聊天页（转发网关的 SSE 流） |
| `fakemodel/` | 一个假的模型：OpenAI 兼容 `/v1` 与 Ollama 原生 `/api/chat`、`/api/tags`，都支持流式输出 |
| `demo/` | 在单个进程内跑完整端到端演示，同时也是测试 |
| `cmd/lmbpmock/` | 命令行入口：`demo / gateway / saas / connector / fakemodel` |
| `node/` | Node.js 版完整网关（`sdk/node` 的命令行外壳），通过 `lmbp-conformance`，见 [node/README.md](node/README.md) |
| `python/` | Python 版完整网关（`sdk/python` 的命令行外壳，ASGI + uvicorn），同上，见 [python/README.md](python/README.md) |
| `java/` | Java 版模拟网关：只依赖 JDK 21，状态仅在内存（无 `--db`），通过 `lmbp-conformance`，见 [java/README.md](java/README.md) |
| `rust/` | Rust 版模拟网关：标准库线程 + 少量 crate，状态仅在内存（无 `--db`），通过 `lmbp-conformance`，见 [rust/README.md](rust/README.md) |
| `web/` | 各网关共用的模拟 SaaS 聊天页（`/`、`/chat`）：配对、设备、流式对话、图片、停止、用量与耗时，见 [web/README.md](web/README.md) |
| `external/` | 用真实 Go 连接器对任意外部网关做端到端测试（`LMBP_EXTERNAL_GATEWAY`）；`scripts/mock-interop.sh` 一键跑各实现（`go node python java rust` 及 SDK 变体） |

## 一条命令看完整流程

```bash
go run ./mock/cmd/lmbpmock demo
```

演示依次覆盖：配对（链接携带设备公钥指纹 jkt）、握手与能力协商、流式回答、**断线续传**（流式途中两次断开设备 WebSocket，结果逐字一致）、**流控背压**（客户端暂停读取时设备执行器被阻塞）、**tools 往返**、**图片输入**（120 KiB data: URI 走 blob 分块）、**端到端加密**（`/api/chat/e2ee`，网关存储与日志中无明文）、中途取消、上游报错与模型不存在、同租户隔离、静态加密、令牌续期、吊销设备。

## 一键启动模拟服务（脚本）

```bash
scripts/mock-start.sh [go|node|python|java|rust] [端口]   # 默认 go 8080
scripts/mock-stop.sh                             # 停止
```

脚本会编译并在后台启动假模型（`127.0.0.1:11500`，同时提供 Ollama 原生 `/api/chat`、`/api/tags` 和 OpenAI `/v1`）和所选网关（开启聊天页），然后打印：

- 聊天页地址 `http://127.0.0.1:<端口>/chat`，以及登录用的租户（`acme`）、用户（`alice`）和租户 Key；
- `lmbp://pair?...` 配对链接，以及可直接复制运行的 `avora connector` 配对命令（运行后在终端确认，再把打印出的配对码填到聊天页上点“批准”）。

开发用的密钥（`LMBP_TENANT_KEY_ACME`、`LMBP_SIGNING_SEED`、`AVORA_DATA_KEY`）只在第一次运行时生成，保存在 `.mock/env`（权限 600，已加入 `.gitignore`）。之后重启会沿用这些密钥，已配对的连接器可以继续使用。租户档案、日志（`.mock/logs/`）和 pid 文件也都放在 `.mock/`。删除 `.mock/` 即可从头开始；也可以用 `LMBP_MOCK_DIR` 指定别的目录。假模型的端口和模型分别用 `LMBP_MOCK_MODEL_PORT`、`LMBP_MOCK_MODELS` 修改。脚本兼容 macOS 自带的 bash 3.2 和 BSD 工具，也可在 Linux 上运行。需要的工具：`go`、`curl`、`openssl`；node 网关还需要 `node`/`npm`，python 网关还需要 `python3`，java 网关需要 JDK 21+（`java`/`javac`/`jar`），rust 网关需要 `cargo`。java/rust 网关的状态只在内存里，重启后需要重新配对（签名密钥仍沿用 `.mock/env`）。

## 分进程运行（可接真实的 LM Studio 或 Ollama）

```bash
go build -o bin/lmbpmock ./mock/cmd/lmbpmock
export LMBP_TENANT_KEY_ACME=$(openssl rand -hex 24)   # 租户 API Key，网关与 SaaS 使用同一个
export LMBP_TENANT_KEY=$LMBP_TENANT_KEY_ACME
export LMBP_DATA_KEY=$(openssl rand -hex 32)          # 可选：开启提示词和输出的静态加密
export LMBP_SIGNING_SEED=$(openssl rand -hex 32)      # 网关签名私钥的种子；不设置的话，网关重启后设备需要重新配对

bin/lmbpmock fakemodel &                               # 用真实 LM Studio 时可跳过这一步
bin/lmbpmock gateway -db gateway.db -tenants acme:LMBP_TENANT_KEY_ACME &
bin/lmbpmock saas -tenant acme -users alice:alice-pw,bob:bob-pw &
bin/lmbpmock connector -saas http://127.0.0.1:3000 -model-url http://127.0.0.1:11500 -models qwen3-8b -caps tools,vision
```

连接器启动后会打印配对码。用浏览器打开 http://127.0.0.1:3000 ，以 `alice / alice-pw` 登录，在“连接新设备”页面输入配对码。之后首页会显示设备在线，可以直接流式对话，点“停止”即可取消当前任务。端到端加密对话走 `POST /api/chat/e2ee`（SaaS 用配对时钉住的 jkt 校验设备 X25519 密钥声明后封装 JWE）。

- 接 LM Studio：`-model-url http://127.0.0.1:1234 -models <模型名>`
- 接 Ollama：`-model-url http://127.0.0.1:11434 -models llama3.2`（使用 Ollama 自带的 `/v1` 接口）

## 正式部署前须知

- 网关和 SaaS 前面需要加 HTTPS 反向代理；`/lmbp/v1/connect` 要允许 WebSocket 升级，SSE 路径要关闭缓冲。
- mock SaaS 的用户名和密码直接写在命令行参数里，仅供演示。
- 会话保存在网关进程的内存中，部署多个网关实例时需要做粘性路由。

## 界面语言

- 各网关共享的 `/chat` 按浏览器语言显示中文或英文，词条在 `web/chat.js`。Go 模拟业务页（`saas/`）按请求的 `Accept-Language` 选择，未提供该头时沿用中文。两种网页均可用 `?lang=zh` 或 `?lang=en` 指定语言，例如 `/chat?lang=en`。用户输入、设备名称与模型回复不翻译。
- 从仓库根目录运行 `CHAT_LOCALE=en-US bash scripts/chat-ui-e2e.sh go` 可验英文网页；改为 `zh-CN` 验中文。单元测试用 `node --test mock/web/test/*.test.mjs`。
- `lmbpmock demo` 的解说与 `lmbpmock connector` 的配对提示按 `AVORA_LANG`、`LC_ALL`、`LC_MESSAGES`、`LANG` 的顺序取第一个非空值（中文显示简体中文，其他语言显示英文，全部为空时沿用中文）。可用 `AVORA_LANG=zh` 或 `AVORA_LANG=en` 指定。演示所用的中文消息是多字节传输测试数据，原样保留。
- `go run ./cmd/lmbp-conformance -list -list-lang en` 输出英文验收表。省略 `-list-lang` 仍输出与规范 §13.2 一致的中文表，检查 ID 不变。
