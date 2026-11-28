# 本地后端架构

适配层在 `internal/backend/`。`connector` 负责方案持久化、授权、任务准入、并发和审计；后端负责配置校验、模型发现、健康探测、请求映射和执行。connector、命令行和桌面端都不按类型名分支，类型的一切描述都在注册表里。

```text
internal/backend/
  backend.go       Backend 接口、Definition（类型描述）、依赖
  registry.go      注册表：查找、校验、能力、并发、推理强度
  catalog.go       模型级推理强度（ModelCatalog、CheckEffort）
  stop.go          CLI 停止原因归一化与错误分类
  cli.go           CLI 文本映射、健康探测、登录状态
  request.go / emitter.go / errors.go   请求检查、输出分片、LMBP 错误
  builtin/         唯一注册点（顺序即展示顺序）
  httpapi/         HTTP 后端共用的 URL 校验、模型列表、探测
  cliruntime/      CLI 路径、argv、环境白名单、工作目录、进程树
  jsonrpc/         Codex app-server 与 Grok 模型目录共用的 JSON-RPC 帧
  clitest/         所有 CLI 后端共用的一致性测试套件
  codex/ grokbuild/ antigravity/ openai/ anthropic/ ollama/
```

依赖方向：`connector → builtin → 具体后端 → backend`。根包不导入实现；实现之间不互相调用，也不导入 connector。公共运行时只管传输和进程生命周期，不解析厂商事件。

## 类型描述

`Definition` 给出类型名、展示名、命令行名和别名、默认可执行文件、登录命令、是否上云、是否需要 API Key、默认地址、能力、并发上限和允许的推理强度。

- 命令行 `avora scheme add --type` 的类型、别名和帮助文本都取自注册表。
- 原生 `backends` 动作输出这些描述，桌面端据此绘制服务列表和表单；不认识的类型只读显示，不能编辑。
- 原生 `login_status` 动作对 Codex、Grok、Antigravity 返回 `ready` / `required` / `unknown` 和登录命令。凭据始终由官方 CLI 管理。
- 推理强度按类型限制：OpenAI 兼容 `off|low|medium|high`；Anthropic、Ollama 只有默认；Codex `off|none|minimal|low|medium|high|xhigh|max|ultra`（`off` 存为 `none`）；Grok `none … max`；Antigravity `none … ultra`。`default` 存为空值，表示不覆盖。旧 Grok / Antigravity 的 `off` 也按原有含义存为空值，不作为新档位展示。订阅模型实际可选档位仍以模型目录为准。

## CLI 后端

三个 CLI 后端的单方案并发为 1。文本消息带有角色标签，历史工具调用及结果按调用 ID 关联。Codex 还可接收图片，取决于所选模型。Grok Build 和 Antigravity CLI 支持调用客户端提供的工具。三个后端按各自声明的能力校验请求。每个任务使用独立的进程和私有工作区，结束时清理。提示词经私有文件或 stdin 传递，环境变量只传白名单。

进程树：Unix 下 CLI 自成进程组，只在回收前向进程组发信号（避免 PID 复用误杀）；Windows 下挂起启动、加入带 `KILL_ON_JOB_CLOSE` 的 Job Object 再恢复，结束作业即结束整棵树，包括已脱离父进程的孙进程。取消、超时、回调失败、工具调用都会结束整棵树。

停止原因统一归一化（`EndTurn`、`end_turn`、`END-TURN` 等价）：`end_turn` → `stop`，`max_tokens` → `length`，`cancelled` → `CANCELLED`，其余为上游错误。CLI 报告的限流、配额、未登录错误分别映射为可重试的 `PROVIDER_RATE_LIMITED`、`QUOTA_EXHAUSTED` 及 `AUTH_REQUIRED`。

### Codex

Avora 读取 `model/list` 的 `inputModalities`，只为声明 `image` 的模型发布 `vision`。收到上传的图片后，将其写入任务的私有工作区，以 `localImage` 交给 `turn/start`。对话中的编号标记保留每张图的位置和所属消息。Codex app-server 拒绝远程图片 URL，调用方应上传图片内容。

`codex app-server`，关闭 shell、应用、hooks、多代理、远程插件、网页搜索和 MCP；线程只读、不审批。App Server 的请求一律拒绝。模型目录没有给出 `supportedReasoningEfforts` 时，所选强度原样透传；目录给出时只允许其中的值。

### Grok Build

采用 headless 模式：`grok -p` 等价的 `--prompt-file … --output-format streaming-json`，不走 ACP 会话。理由：headless 是官方面向脚本的稳定接口，一次一进程、无审批往返，便于限制工具。ACP（`grok agent stdio`）只用于读取模型目录，且加 `--sandbox read-only`，不发送提示词。

- 临时 `GROK_HOME`，`GROK_AUTH_PATH` 指向官方凭据文件，不读取或复制凭据。禁用自动更新、hooks、记忆和外部配置发现。
- 参数：私有 agent、`--tools read_file --disallowed-tools read_file,search_tool,use_tool`（得到空工具集，且排除 MCP 入口）、`--no-plan --no-subagents --disable-web-search --permission-mode dontAsk --sandbox read-only --max-turns 1 --verbatim`。
- 流必须先出现 `available_commands` 且 `tools` 为空列表，之后的 `text` 与 `end` 才被接受；缺少清单或清单非空都返回 `POLICY_DENIED`。`tool_call`、`tool_call_update`、`plan` 一律中止任务。
- 有客户端工具时，Avora 将工具定义、分角色消息和带调用 ID 的结果写入私有提示文件，用 `--json-schema` 约束本轮回答。只在 CLI 成功退出且终态的 `structuredOutput` 通过校验后返回文字和调用。调用按 LMBP 的 `tool_calls` 交给客户端执行，结果由客户端在下一轮带回。无工具或选择 `none` 时继续逐段返回文本。
- 用量：`prompt = input_tokens + cache_read_input_tokens + cache_creation_input_tokens`。

### Antigravity

「获取模型」、登录状态、方案探测和推理共用同一套配置。每次操作创建独立的 Gemini 配置目录和工作区，结束后清理。目录查询执行 `agy --gemini_dir=<配置目录> models`。该参数必须位于子命令前。方案探测还会核对当前 CLI 的推理参数及选定模型。

`agy --gemini_dir=<配置目录> --agent avora-inference --disable-slash-commands --sandbox --input-format stream-json --output-format stream-json`。私有 agent 只保留 `finish`。`init` 必须选中该 agent 且工作目录正确，之后才允许发送请求。写入一条请求后关闭 stdin。临时文件目录（`TMPDIR`，Windows 为 `TEMP`/`TMP`）指向私有工作区。

客户端提供工具时，Avora 通过 stdin 传入本轮工具定义、分角色消息和带调用 ID 的历史结果，并用 `--json-schema` 指定私有工作区中的响应结构文件。AGY 可在最终结果前发送独立的 `finish` 步骤。Avora 继续等待同一会话的 `result` 与 CLI 正常退出，再从 `result.structured_output` 校验并生成 LMBP 回复和 `tool_calls`。工具由客户端执行，下一轮通过 `tool_call_id` 带回结果。纯文本请求仍按 `agent_response` 增量输出。

隔离的限制：

- `--gemini_dir` 指向工作区以外的临时目录，个人 Gemini 配置中的 MCP、hooks、插件、规则和会话记录留在原处。AGY 保留系统用户的主目录和登录环境。
- 登录由 AGY 管理。Linux 桌面保留访问 Secret Service 所需的会话环境。如果官方 CLI 使用文件保存登录，Avora 只将已有的 `antigravity-oauth-token` 链接到临时 Gemini 目录，刷新仍由 CLI 写回原文件。参见 [Antigravity 登录文档](https://antigravity.google/docs/install/?tab=cli)。
- 工具步骤在执行后才报告。私有 agent 不提供工具，`--sandbox` 再限制终端；若仍出现工具步骤，任务立即中止，但已执行的动作无法撤回。

这些限制依赖官方 CLI 的语义，不是操作系统级隔离；CLI 升级后需重新验证。

## 添加后端

1. 在 `internal/backend/<name>/` 实现协议和 `Definition()`，在 `builtin` 注册。
2. CLI 后端实现 `clitest.Wire` 并运行 `clitest.Run`：流式文本、停止原因、用量、取消/超时及进程树清理、回调失败、终态后数据、截断、未知事件、工具调用中止、环境泄漏、工作区删除。协议无法表达的场景在 `NotApplicable` 中写明原因（记录日志，不用 t.Skip，verify-all 视跳过为失败）。
3. 有官方样例时放入 `testdata/` 并注明来源；非真实录制的样本要标明。
4. 运行 `go test ./internal/native -run TestDesktopBackendsFixture` 更新桌面测试夹具（`AVORA_UPDATE_FIXTURES=1`）。

## 验证

```sh
go vet ./...
go test -short ./...
go test -short -race ./internal/backend/... ./internal/connector
cd desktop && flutter analyze && flutter test
```

CLI 测试用测试程序自身充当 CLI，不需要账号、已安装的 CLI 或网络。`grokbuild/testdata`、`antigravity/testdata` 中的样本取自官方文档，并非真实录制；真实验证需在已登录的本机单独进行。

## Token 限制

`Definition.Limits` 声明一种后端真正能执行哪些方案限制。不能执行的限制不提供设置：内核保存或加载时直接报错，桌面端不显示该输入框，而不是保存后静默忽略。

| 后端 | 最大输出 | 上下文窗口 | 依据 |
|---|---|---|---|
| OpenAI 兼容 | `max_tokens` | 执行前估算预检 | 请求字段 |
| Anthropic 兼容 | `max_tokens`（未设置时 Avora 发送 1024，Messages API 必填） | 执行前估算预检 | 请求字段 |
| Ollama | `options.num_predict` | `options.num_ctx` + 执行前估算预检；未设置时从 `/api/show` 的 `<架构>.context_length` 自动检测 | `/api/chat`、`/api/show` |
| Grok Build | 在隔离的 `GROK_HOME/config.toml` 写入 `[model."<模型>"] max_completion_tokens` | 不支持（`context_window` 只用于自动压缩） | Grok Build 用户指南「Configuration」 |
| Codex | 不支持（app-server 与 config.toml 都没有输出上限项） | 不支持（`model_context_window` 只是压缩用的元数据） | Codex 配置参考、`ThreadStartParams` |
| Antigravity | 不支持（headless 无相关参数） | 不支持 | Antigravity CLI headless 参数表 |

**上下文预检。** 没有对应模型的分词器，所以只做估算：ASCII 每 6 字节、其他字符每 2 个算 1 个 token，不计图片和音频。这个估算有意偏低，被它判定超出的请求对常见分词器都必然超出；接近上限的请求仍会交给厂商，由厂商拒绝。超出时返回 `BAD_REQUEST`（不可重试），消息以 `CONTEXT_BUDGET_EXCEEDED` 开头并写明估算值、预留输出、窗口和来源。预留输出取请求 `max_tokens` 和方案最大输出中较小的一个。

**状态。** 每个限制显示为以下之一：`user`（已设置）、`detected`（自动检测成功，附来源）、`vendor_default`（未设置，用厂商默认）、`avora_default`（未设置，Avora 发送固定默认值）、`unknown`（未设置也未检测到，不预检）、`unsupported`（此方案不支持）。`list_adapters` 只给出配置推出的状态；`test_adapter` 还会做自动检测。检测失败时 10 分钟内不重试。
