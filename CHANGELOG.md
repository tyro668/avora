# 更新记录

## 2.1.23

- **桌面端**：将「OpenAI Codex（订阅）」更名为「ChatGPT 订阅」，保留登录方式和已有配置。改进首次授权、重新连接和后台不可用时的提示。
- **SaaS 接入**：新增[接入指南](docs/saas-quickstart.md)，统一模型选择、参数校验和请求重试行为。升级前请先排空在途的 Messages 请求；旧键返回 422 时请核查结果，不要直接换键重发。
- **发布**：任意新标签触发构建。检查、打包和校验通过后自动公开发布 10 个安装包及 CLI 文件和 `SHA256SUMS.txt`，无需正式签名。macOS 包同时支持 Apple 芯片和 Intel；Windows 包支持 x64。

## 2.1.22

安全与稳定性全面审计修复：

- **回归与构建/发布修复**：压缩 CLI 工具 `ResponseSchema()` 为单行紧凑 JSON 并在 Windows `.cmd` 参数转义中覆盖 `=`/`\t`；修复 `build-kernel.sh` 双架构 `lipo -verify_arch` 与 `build-macos.sh` `CGO_ENABLED=0` 兼容性；移除 `desktop-release.yml` 对 tag 恒为 false 的 `github.ref_protected` 条件（改由 `desktop-signing` 环境标签保护与审批承担平台门禁）并补充 Flutter analyze 与扩展 `-race` 检查；修复 Java `StandaloneServer` 分块传输按块行独立预算与按路由请求体上限。
- **Go 协议、网关与设备运行时**：补齐严格 `DecodeJSON`（含 `ContentPart`、`e2ee`、`task.delta/done/error`、`/v1/messages` 等）、`Jti` 长度与缓存上限、`/lmbp/v1/token` 速率限制与请求体读超时、移除 `pairMu` 锁内签名校验、修复 `Retransmit` 后失活会话误激活与 `Gap` 拒绝序号排空底线、补齐 `Purge()` 内存定时器回收；修复 `connector` 回环地址判断、隔离态状态回报与 `live_tasks` 工具参数边界；修复 `codex` / `grokbuild` / `antigravity` / `ollama` / `anthropic` 后端参数、错误脱敏与输出缓冲区上限；修复 `avora` 退出时审计保留协程回收与终端输出转义。
- **多语言 SDK（Java / Node / Python）与示例**：统一修复 `lmbp_e2ee: null` 参数绕过、负数 `Last-Event-ID` 截断、`models.update` 变更前校验 `e2ee_key`、WebSocket 强制 `Bearer ` 前缀与常量时间 `resume_token` 校验、出站队列上限、JTI/失败计数内存上限、Java `HttpRequest` 请求体释放与 `LmbpFilter` 探针线程中断、Node `modelCaps` 空原型防原型链碰撞与 Fastify 路由大小限制、Python ASGI 按路由请求体上限与事务边界；为 `examples/` 演示认证增加回环来源与跨站 POST 保护。
- **桌面端与安装包**：拆分外链与目录打开校验并校验退出码、修复配对轮询重入与过期倒计时、清理编辑器 API Key 缓冲并完善 Codex 登录取消与过期状态保护、增加实时任务轮询失败退避、修复托盘隐藏/退出异常恢复与 macOS Dock 重开窗口、加固 Windows DLL 搜索路径 / 关机消息 / 空指针保护及 Inno Setup `AppMutex` 与签名脚本。

## 2.1.16

- 修复 Codex 订阅方案通过 Sophon 调用 `bash` 时可能出现的 `invalid JSON arguments`。多行脚本、引号和反斜杠按原文传递。

## 2.1.15

- Codex 订阅方案支持调用配对应用提供的工具。Sophon 可以打开工作区中的 Excel 附件，并把读到的数据交回模型继续分析。

## 2.1.14

- 修复 AGY 模型在 Sophon 对话中报 `unknown Antigravity step type` 的问题。Avora 识别 AGY 的 `finish` 步骤，继续读取最终回复及客户端工具调用，并支持根据工具返回值完成下一轮对话。

## 2.1.13

- 修复已登录 AGY 的用户在 2.1.12 中获取模型和测试连接时遇到 `exit status 1` 的问题。Avora 使用 AGY 的独立配置目录并保留系统登录环境。登录已失效时，模型目录会提示在终端登录。

## 2.1.12

- 修复 Antigravity 方案在启用了全局 MCP 时测试连接和对话报 `POLICY_DENIED` 的问题。Avora 启动的 AGY 使用独立配置目录，个人 MCP 可以继续启用。

## 2.1.11

- Antigravity CLI（`agy`）方案支持调用配对应用提供的工具，可以接收执行结果并继续多步任务。
- 修复配置了全局 MCP 时，Avora 错误拦截 Antigravity 模型目录和登录状态查询的问题。

## 2.1.8

- Grok Build 订阅方案现在可以调用配对应用提供的工具。模型会收到带调用 ID 的结果，可在同一次对话中连续读表、计算并返回结论。需要支持 `--json-schema` 的 Grok CLI。

## 2.1.7

- LMBP 模型目录分别返回方案名、上游模型 ID 和配对设备。客户端可以按需显示这些字段，方案改名后仍可使用原先保存的路由调用模型。

## 2.1.6

- Codex 订阅方案按模型公布图片输入能力。使用支持图片的模型时，可以在已配对的应用中上传截图、多张图片，或继续询问历史工具返回的图片。

## 2.1.5

- 在已有工具调用记录的对话中切换到 Codex、Grok Build 或 Antigravity CLI 后可以继续提问。CLI 方案能按调用 ID 读取先前的工具参数、返回值和错误信息。

## 2.1.4

- Avora 启动时自动迁移旧版 LocalSubProxy 的模型方案、已保存的 API 密钥、设备配对和审计记录。迁移会自动使用本机身份文件或其 v1 备份中的密钥，保留原目录备份。已有模型方案、配对或审计记录的 Avora 配置优先。

协议加固（2026-10-29 协议审查的 P1 / P2 项，Go 内核与参考网关、Node / Python / Java SDK、Java / Rust / Node / Python 模拟网关、mock SaaS 与 mock/web 同步修改）：

- `tool_calls[].index` 上限 127（Schema 与网关一致）；越界时网关发 task.cancel(protocol_error)，调用方得到 502 INTERNAL。
- 每个任务的输出上限 64 MiB（明文和 E2EE 密文增量都计入），超出即取消任务。
- 配对：网关不再列出待配对请求（`pending_pairings` 已移除），只能用设备上显示的配对码批准；`device_name` 拒绝控制字符和 bidi 等可伪装文本的字符，界面上按纯文本显示并标注「设备自报名称」。
- 设备授权：未注册租户返回 `invalid_client`；每个客户端地址每分钟 60 次，每个租户最多 1000 个未完成配对，超出返回 429 `slow_down`（`Retry-After: 60`）；设备收到 10 次 `slow_down` 后继续轮询，配对码作废（`expired_token`）。
- 批准配对码是单次、原子的；错误码按「租户 + 最终用户」每分钟计 10 次，`lookup` 也计入，不再让一个用户锁住整个租户。
- jti 防重放缓存改为按过期时间的最小堆淘汰，不再每次全表扫描。
- Node / Python / Java SDK 必须显式配置 `issuer`，不再从请求 Host 推导；Go 参考网关未配置 issuer 时只接受回环 Host（其他 Host 返回 421）。
- 任务进行中吊销设备：调用方得到 502 `OUTCOME_UNKNOWN`（此前是 401）。
- 连接器在会话内拒绝重放的 task.run（任务 nonce / E2EE rid）。
- 删除方案时保留其审计记录（§20）。
- `lmbp-conformance` 新增 L4、P9–P13、M9、V3、X-T5、Z9 检查，共 138 项。

## 2.1.3

- 模型适配层统一到 `internal/backend/`，新增 Grok Build 和 Antigravity CLI；后端注册表统一提供命令行和桌面端的服务配置，共用 CLI 进程树清理和协议测试。
- 订阅模型的思考强度按模型能力展示，增加「默认」，Antigravity 档位与模型变体联动；保留 Codex 的 `max` / `ultra` 和旧配置兼容，恢复分段选择样式并精简表单说明。
- 修复新建方案提前使用默认模型名的问题：名称初始为空，手动填写或首次选定模型后确定，之后切换模型不再自动改名。
- 修复 Antigravity 手动测试通过后被后台探测误判为不可用的问题：统一使用 15 秒探测超时，并在方案详情显示不可用原因。
- 「可用模型」和配对确认页顶部新增「允许全部模型」开关：打开后保存为 `*`，列表锁定并全部勾选，以后新增的方案和模型自动开放；关闭后恢复之前的逐个勾选。配对确认页按钮改为「拒绝 / 允许」。
- 修复：Windows 托盘右键菜单显示乱码（「é…ç½®」「é€€å‡º」）。Windows 原生代码现在按 UTF-8 编译（MSVC `/utf-8`），菜单显示「配置」「退出」。
- 移除改名过渡期的全部兼容代码：旧数据目录自动迁移、旧环境变量与旧调试变量回退、旧命令转发、旧 SaaS 发现路径、安装包清理旧安装目录和旧快捷方式。Avora 尚未正式发布，不需要这些过渡。

## 2.1.2

- 修复：网关的 task.ack 可能乱序发出。客户端取消后，设备迟到帧的确认（如 2）偶尔晚于终止帧的确认（3）写出，设备看到的确认倒退，像是对终止帧之后的帧做了确认（v2.1.1 macOS 打包时一致性检查 S3 因此失败）。现在每个任务的确认按序串行写出，低于已发确认的不再发送。
- 修复：设备发来非法帧（非法终止帧、非法增量、序号跳号）或网关落盘失败时，网关先发 task.cancel 再判定结果；设备对取消的回复（task.error CANCELLED）偶尔先到，任务就被记成设备取消而不是 INTERNAL。现在先判定结果再通知设备停止。

## 2.1.1

- 产品名只用 Avora：窗口标题、托盘提示、macOS 显示名、Windows 安装包名称与快捷方式、界面文字、文档、架构图和截图都改为 Avora。
- GitHub Release 标题为「Avora <版本>」。

## 2.1.0

- 应用定名 Avora。协议名不变：LMBP、`lmbp` 子协议、`/lmbp/v1`、`/.well-known/lmbp`、`lmbp-conformance`、SDK 包名 `lmbp-server`。
- 命令 `avora`；Go 模块 `github.com/tyro668/avora`；Java 包 / Maven groupId `dev.avora`；应用标识 `dev.avora.desktop`；数据目录 `<配置目录>/avora`；环境变量 `AVORA_*`；SaaS 发现文档 `/.well-known/avora`；Schema `$id` / 错误类型 `https://avora.dev/...`；安装包 `Avora-<版本>-...`。
- 参考网关环境变量 `LMBP_SIGNING_SEED`、`LMBP_DATA_KEY`、`LMBP_TENANT_KEY_*`（`avora server -tenants` 默认 `default:LMBP_TENANT_KEY_DEFAULT`）；内核 C 导出 `AVORA_Start` / `AVORA_Call` / `AVORA_Free`；调试变量 `AVORA_NATIVE_LIB`；测试变量 `AVORA_ACCEPT_MOCK_DIR`、`AVORA_ACCEPT_PORT`；mock 命令 `lmbpmock`。
- Windows 窗口标题显示「Avora」（此前为空，任务栏和 Alt-Tab 不显示名称）。
- 内核动态库（`libavora.dylib`、`avora.dll`）改为 `-trimpath` 构建，产物中不再带构建机的源码路径。
