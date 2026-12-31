# 本地后端架构

模型适配层位于 `internal/backend/`，职责边界明确：

- **`connector`**：负责方案持久化、模型授权、任务准入、并发控制与审计。
- **`backend`**：负责配置校验、模型发现、健康探测、请求映射与实际执行。
- **单一数据源**：`connector`、CLI 与桌面端均不按类型名写条件分支，所有后端元数据统一由注册表提供。

## 目录结构与依赖方向

```text
internal/backend/
  backend.go      Backend 接口、Definition 描述与依赖注入
  registry.go     注册表：查找、校验、能力、并发与思考强度
  catalog.go      模型级思考强度目录（ModelCatalog / CheckEffort）
  cli.go          CLI 文本映射、健康探测与登录状态检查
  cli_tools.go    CLI 客户端工具协议与结构化输出解析
  stop.go         CLI 停止原因归一化与错误分类
  request.go / emitter.go / errors.go   请求检查、分片输出与 LMBP 错误
  builtin/        唯一注册入口（注册顺序即 UI 展示顺序）
  httpapi/        HTTP 后端共用的 URL 校验、模型列举与探测
  cliruntime/     CLI 路径解析、argv、环境白名单、私有工作区与进程树管理
  jsonrpc/        Codex app-server 与 ACP 共用的 JSON-RPC 帧
  acp/            Grok Build ACP 和 Antigravity 共用的连接、进程复用、会话清理和图片编码
  clitest/        CLI 后端通用一致性测试套件
  codex/ grokbuild/ antigravity/ openai/ anthropic/ ollama/
```

依赖规则：`connector → builtin → 具体后端 → backend`。根包不导入具体实现，实现之间互不调用且不依赖 `connector`；公共运行时只管传输与进程生命周期，不解析厂商事件。

## 类型描述

每个后端通过 `Definition` 声明：类型 ID、展示名、CLI 别名、默认可执行文件、登录命令、是否上云、是否需要 API Key、默认地址、能力集合、并发上限、Token 限制支持情况及允许的思考强度档位。

- CLI 的 `avora scheme add --type` 列表与帮助文案均由注册表动态生成。
- 原生动作 `backends` 向桌面端输出描述表，UI 据此渲染表单；不认识的历史类型只读展示。
- 原生动作 `login_status` 对 Codex / Grok / Antigravity 返回 `ready` / `required` / `unknown` 及登录指引，凭据始终由官方 CLI 自行管理。
- **思考强度**：`default` 存为空值（不覆盖模型默认）。OpenAI 兼容支持 `off|low|medium|high`；Anthropic / Ollama 仅支持默认；Codex 支持 `off|none|minimal|low|medium|high|xhigh|max|ultra`（`off` 规范为 `none`）；Grok 支持 `none` 至 `max`；Antigravity 支持 `none` 至 `ultra`。订阅模型的实际可选档位仍以模型目录为准。
- **存量方案升级**：启动时由 `internal/connector/adapter_migration.go` 在加载前一次性将 Grok Build ACP 和 Antigravity 的历史 `off` 转成默认值（不是 `none`）。新建和修改必须使用当前目录中的值。迁移保留未知字段；写入失败不把可读配置当作损坏文件清空。

## 本机思考状态和预览

桌面端的“实时任务输出”将推理信号与可见文本分开处理。后端只有收到明确的推理事件或文本才调用 `PreviewThought`。如果事件没有可见文本，传入空字符串即可通知界面，不填充任何占位内容。

- OpenAI 兼容接口读取流式响应的 `delta.reasoning_content` 和整包响应的 `message.reasoning_content`。缺失、空值或不支持的格式均不触发推理状态。
- Anthropic 兼容接口识别 `thinking`、`thinking_delta` 和 `redacted_thinking`。隐藏块只提供状态，不读取其数据或签名作为文本。
- Ollama 读取 `message.thinking`，Grok Build ACP 和 Antigravity 识别 ACP 的 `agent_thought_chunk` 事件。Codex 在当前轮次的 `reasoning` 项开始时即可通知界面，随后按可见内容更新预览。

思考内容仅保留在本机的任务预览内存中，每个任务最多保留 256 KiB。它不进入 LMBP 的 `task.delta` 或审计日志。审计的 `ttft_ms` 仍从任务开始计至首段正文或工具调用。

## CLI 后端

Codex、Grok Build ACP、Antigravity 三个 CLI 后端共用以下执行约束：

- **并发与隔离**：单方案并发上限均为 `1`。每个任务使用独立的临时工作区，结束后清理。提示词经私有文件或 stdin 传入，环境变量按白名单传递。这三个后端可在同一方案内复用空闲进程，每次任务新建会话。
- **消息与工具**：三个后端都支持调用配对应用提供的工具，并按 `tool_call_id` 关联历史结果。Codex 按模型目录提供内联图片输入，Grok Build ACP 和 Antigravity 按 ACP 初始化时声明的能力提供内联图片输入。
- **进程树清理**：Unix 下子进程自成进程组，回收前向整个进程组发信号（防止 PID 复用误杀）；Windows 下挂起启动后加入带 `KILL_ON_JOB_CLOSE` 的 Job Object。取消、超时、回调失败或检测到非法工具调用时都会终止整棵进程树。
- **停止原因与错误映射**：`end_turn` → `stop`，`max_tokens` → `length`，`cancelled` → `CANCELLED`，其余归为上游错误；限流、配额耗尽、未登录分别映射为 `PROVIDER_RATE_LIMITED`、`QUOTA_EXHAUSTED`、`AUTH_REQUIRED`。

### Codex

- Avora 与 Codex App Server 通过 stdio 通信。推理线程指定进程内的 `avora_openai_http` 提供方，使用 CLI 管理的 ChatGPT 登录和固定的 `https://chatgpt.com/backend-api/codex` 地址，通过 HTTPS 流式获取 Responses，关闭该提供方的 WebSocket 升级。不会写入用户的 Codex 配置，也不会修改网关和设备之间的 LMBP 连接。
- 每个方案最多保留一个空闲 App Server，空闲两分钟后回收。每次任务重新核对账户类型和模型目录，在独立目录创建新的临时线程，成功结束后用 `thread/unsubscribe` 取消订阅。仅复用确认取消订阅的进程，忽略其他线程和轮次的延迟事件。方案变更、登录切换、退出登录及内核关闭时释放对应进程。
- 若复用进程的只读检查因通信故障失败，可重新启动一次。Avora 不重发 `thread/start` 或 `turn/start`。取消、执行失败和取消订阅失败时丢弃进程。清理失败不影响已经返回的结果。
- 客户端提供工具时，Avora 使用 `turn/start.outputSchema` 约束最终回复。Codex 返回参数的键和值，脚本作为普通字符串传输。Avora 在整轮成功后还原参数对象、校验调用，再交给配对应用执行。
- 通过 `codex app-server` 执行，禁用 shell、应用、hooks、多代理、远程插件、网页搜索与 MCP，线程只读且不审批；来自 App Server 的反向请求一律拒绝。
- 读取 `model/list` 的 `inputModalities`，仅为声明 `image` 的模型对外发布 `vision`。收到的图片写入私有工作区并以 `localImage` 传给 `turn/start`（拒绝远程图片 URL）。

### Grok Build ACP

- 冷启动时先让官方 `grok agent stdio` 独立完成认证和登录刷新。该进程只进行握手和认证，随后退出。只有带 `--sandbox read-only` 的 ACP 进程可创建会话和接收提示词。登录检查、模型发现和推理均使用 ACP。保留方案类型 `grok_build`，原有方案和 `grok login` 登录方式不变。
- 使用独立 `GROK_HOME` 和私有代理定义，由官方进程通过 `GROK_AUTH_PATH` 访问已有登录。每个会话使用新目录，禁用记忆、外部集成和子代理。发送内容前必须收到当前会话的空工具清单。拒绝本机工具、权限请求和计划。
- 通过 `session/new` 获取模型及可用思考强度，通过 `session/set_config_option` 选择模型和强度并确认回执。仅在协商支持图片时发送内联图片。通过 `session/prompt` 流式接收文本，客户端工具使用 `_meta.outputSchema`，仅校验成功的终态 `_meta.structuredOutput` 可产生调用。
- 只有成功关闭会话后才能复用进程，空闲两分钟后回收。旧进程在创建会话时断开可重建一次，已发送的提示词不重放。

### Antigravity ACP

- 启动时由 `internal/connector/adapter_migration.go` 将旧类型 `antigravity_cli` 一次性迁移到 `antigravity_acp`。原方案 ID、配对授权、模型和可执行文件路径保持不变。
- 使用 `agy --gemini_dir=<临时目录> acp --stdio --agent avora-inference --sandbox --disable-telemetry`。初始化时检查 ACP v1、服务端标识和关闭会话的能力。模型目录、登录与健康检查均使用独立的短期会话，不提交提示词。
- 同一方案最多保留一个空闲进程，两分钟后回收。每次任务用新的工作目录调用 `session/new`，从响应读取可用模型与思考强度变体。需要切换模型时先调用 `session/set_model`。仅当复用进程在新建会话时断开，才重新启动一次。已提交的 `session/prompt` 不重发。
- 仅处理当前会话的输出。正文通过 `agent_message_chunk` 流式传递，思考预览仅限本机。图片使用 ACP 内联内容块，不取远端 URL。终态读取 `stopReason` 与 `usage`。任务取消时发送 `session/cancel`，无响应时结束进程树。只有成功关闭会话且清理工作区后才复用进程。
- 客户端提供工具时，Avora 按 `messageId` 拼接同一条消息的正文，仅在收到成功终态后处理最后一条消息。此前的草稿也计入整轮输出上限。客户端允许自动选择工具时，模型可用独立一行 `AVORA_TEXT` 标明纯正文，随后原样输出 SVG、代码或其他内容。正文中的工具示例只作文本展示。
- 工具调用须以单个完整 JSON 对象返回，允许最外层的一对 JSON 代码围栏。Avora 校验回复结构、工具名、调用要求与严格参数后，再交给配对应用执行。指定工具或要求必须调用工具时，纯正文不满足请求。不拼接不同消息，不从说明文字中提取调用，不执行残缺的提议。
- 代理只保留 `finish`，不加载个人 MCP、插件或规则。`finish` 可能先于正文到达。Avora 仅跟踪当前会话中无参数的 `finish` 及同一 `toolCallId` 的更新，仍等待 `session/prompt` 返回终态。Avora 不声明文件或终端权限，拒绝反向请求和其他本机工具调用。凭据由 AGY 管理，文件登录仅链接已有的 `antigravity-oauth-token`。隔离依赖官方实现，升级后应重新验证。

## Token 限制

`Definition.Limits` 声明后端真正可执行的限制项；不支持的项不提供配置（桌面端隐藏，内核拒收），避免静默忽略：

| 后端 | 最大输出 | 上下文窗口 | 实现方式 |
|---|---|---|---|
| OpenAI 兼容 | `max_tokens` | 执行前估算预检 | 请求字段 |
| Anthropic 兼容 | `max_tokens`（未配时默认发 `1024`） | 执行前估算预检 | 请求字段 |
| Ollama | `options.num_predict` | `options.num_ctx` + 预检（未配时自动探测 `/api/show`） | `/api/chat`、`/api/show` |
| Grok Build ACP | 临时 `config.toml` 中 `max_completion_tokens` | 不支持 | 隔离配置文件 |
| Codex / Antigravity | 不支持 | 不支持 | CLI 无对应控制参数 |

- **上下文预检**：采用保守低估算法（ASCII 每 6 字节、非 ASCII 每 2 字符计 1 token，不计图音），加上 `min(请求 max_tokens, 方案最大输出)` 预留量；超限返回不可重试的 `BAD_REQUEST`（`CONTEXT_BUDGET_EXCEEDED`）。
- **状态枚举**：`user` / `detected` / `vendor_default` / `avora_default` / `unknown` / `unsupported`。`list_adapters` 仅返回静态配置状态，`test_adapter` 触发自动探测（失败后 10 分钟内不重试）。

## 扩展新后端与验证

1. 在 `internal/backend/<name>/` 实现 `Backend` 与 `Definition()`，并在 `builtin/` 注册。
2. 若为 CLI 后端，实现 `clitest.Wire` 并接入 `clitest.Run` 套件（不支持的场景写入 `NotApplicable`，禁止 `t.Skip`）。
3. 更新桌面夹具：`AVORA_UPDATE_FIXTURES=1 go test ./internal/native -run TestDesktopBackendsFixture`。

本地验证命令（CLI 测试由测试程序自身模拟，无需账号或网络）：

```sh
go vet ./...
go test -short ./...
go test -short -race ./internal/backend/... ./internal/connector
cd desktop && cargo clippy --locked --all-targets -- -D warnings && cargo test --locked
```
