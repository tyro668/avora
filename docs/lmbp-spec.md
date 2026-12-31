# LMBP（Local Model Bridge Protocol）规范

| 项目 | 内容 |
|---|---|
| 状态与版本 | 正式版（Final），**LMBP 2.0**（2026-10-17 发布，不兼容 1.x，变更见附录 A） |
| 线上标识 | WebSocket 子协议 `lmbp`；信封 `v: 2`；元数据 `protocol_versions: ["2.0"]`、`profiles`（§13）；配对链接 `lmbp://pair?v=2`（HTTP 路径前缀 `/lmbp/v1` 保持不变） |
| 机器可读契约 | [`spec/schemas/`](../spec/schemas)（JSON Schema 2020-12）、[`spec/openapi.yaml`](../spec/openapi.yaml)（OpenAPI 3.1）、[`spec/asyncapi.yaml`](../spec/asyncapi.yaml)（AsyncAPI 3.0） |
| 测试向量与校验 | [`spec/testvectors/`](../spec/testvectors)（`vectors.json`、`jose.json`、`params.json`）；`spec/validate.sh` |
| 一致性测试 | `go run ./cmd/lmbp-conformance`（黑盒测试，共 138 项检查；`-list` 输出 §13.2 需求表） |
| 参考实现与指南 | Go 参考实现 `internal/lmbp`（`gateway` / `client`）；多语言实现指南 [`implementers-guide.md`](implementers-guide.md) |

本文定义 LMBP 的线上协议行为。任何语言实现的网关或设备端，只要满足本文的 **MUST** 要求，即可互相连通。编码、签名与时间格式均以 IETF/W3C 标准为准，不依赖特定语言库行为。

## 1. 约定与术语

全部大写的 **MUST**、**MUST NOT**、**REQUIRED**、**SHALL**、**SHALL NOT**、**SHOULD**、**SHOULD NOT**、**RECOMMENDED**、**MAY**、**OPTIONAL** 按 [BCP 14](https://www.rfc-editor.org/info/bcp14)（RFC 2119 / RFC 8174）解释。

| 术语 | 含义 |
|---|---|
| 设备（device / connector） | 运行在用户机器上的程序，持有设备私钥并调用本机模型 |
| 网关（gateway） | 公网服务，负责配对、签发令牌、维护设备 WebSocket 会话、下发任务并暴露 OpenAI / Anthropic 兼容接口 |
| 租户后端（tenant / SaaS） | 业务服务端，持有租户 API Key，代表已登录终端用户调用网关 |
| 终端用户（end user） | 租户内的用户，由租户后端通过 `X-End-User` 标识；一台设备只归属一个终端用户 |
| 任务（task） | 一次模型推理：网关发 `task.run`，设备以 `task.delta` / `task.done` / `task.error` 回报 |
| 帧（frame） | 一条 WebSocket 文本消息，恰好包含一个 JSON 对象 |

## 2. 采用的标准与关键决策

| 领域 | 标准 | 要点 |
|---|---|---|
| 数据与编码 | JSON（RFC 8259 / I-JSON RFC 7493）、无填充 base64url（RFC 4648 §5） | 跨语言确定性解析 |
| 签名与令牌 | Ed25519 / `alg: "EdDSA"`（RFC 8032 / 8037）、JWS 紧凑序列化（RFC 7515）、JWT（RFC 7519 / 9068） | 载荷内嵌，按收到的原始字节验签（不用 JCS / 分离载荷），避免各语言 JSON 序列化差异 |
| 密钥绑定与证明 | `cnf.jkt`（RFC 7800 / 9449）、指纹（RFC 7638）、显式 `typ`（RFC 8725 §3.11） | 令牌离开设备私钥不可用；采用 `lmbp-proof+jwt` 以 `aud` 和 `ath` 绑定 HTTP/WS 上下文 |
| 配对、刷新与发现 | 设备授权（RFC 8628）、JWT Bearer（RFC 7523）、JWKS（RFC 7517）、元数据（RFC 8414） | 设备无需浏览器与长期 refresh token |
| 实时通道与流式 | WebSocket + TLS（RFC 6455，子协议 `lmbp`）、SSE（WHATWG HTML §9.2） | 双向穿透 NAT，兼容官方 OpenAI / Anthropic 客户端 |
| 错误与时间 | OAuth（RFC 6749 §5.2）、Problem Details（RFC 9457）、NumericDate / RFC 3339 UTC | 各接口沿用生态惯例，帧与 JWT 统一整数秒 |

## 3. 角色与交互总览

```text
终端用户浏览器 ── 登录 ──▶ 租户后端（Bearer 租户 Key + X-End-User）
                             │  HTTPS: /lmbp/v1/tenant/*, /v1/*
                             ▼
设备 ── HTTPS: /lmbp/v1/device/authorize, /lmbp/v1/token ──▶ 网关
设备 ══ WSS:   /lmbp/v1/connect（子协议 lmbp）══════════════▶ 网关
```

1. **配对**：设备生成 Ed25519 密钥对，向网关申请 `user_code`；用户在租户页面确认后，设备携证明 JWT 轮询 `/lmbp/v1/token` 取得 `device_id` 与访问令牌。
2. **建连**：设备持访问令牌建立 WSS 连接，首帧发 `hello`（带证明 JWT），网关回复 `welcome`。
3. **执行**：租户调用 `/v1/chat/completions` 或 `/v1/messages`，网关签名下发 `task.run`，设备流式回报结果。
4. **续期**：令牌到期前设备以 `jwt-bearer` 换取新令牌，经 `session.token` 无缝更新会话。

## 4. 编码规则

### 4.1 JSON
- 所有 JSON 文本 MUST 为 UTF-8 编码的 RFC 8259 JSON，SHOULD 符合 I-JSON。
- 发送方 MUST NOT 产生重复成员名，接收方 SHOULD 拒绝重复成员名；接收方 MUST 忽略未知成员（前向兼容）。
- 整数 MUST 位于 `[-(2^53-1), 2^53-1]`；协议中时间戳、序号与计数均为非负整数，MUST NOT 含小数点或指数形式。
- 字符串 MUST 为合法 Unicode，MUST NOT 含孤立代理项。
- **长度单位**：本文所有“字符”上限均按 **Unicode 码点**计数（与 JSON Schema `maxLength` 一致），MUST NOT 改用字节数或 UTF-16 码元数；按字节计的限制均明示“字节”。
- **ASCII 头**：`X-End-User`（1–128）与 `Idempotency-Key`（1–255）MUST 仅含可打印 ASCII（`0x20–0x7E`），否则返回 400，MUST NOT 截断或转码。

### 4.2 base64url
- 使用 RFC 4648 §5 字母表且 **MUST NOT 带 `=` 填充**；接收方 MUST 拒绝填充、空白或非法字符（向量 `padded_base64url`）。

### 4.3 时间
- 帧与 JWT 中 `iat`、`exp`、`token_expires_at` 为整数秒（NumericDate）；HTTP 管理接口的 `*_at` 字段为 UTC 时区的 RFC 3339 字符串（后缀 `Z`）。
- 时钟偏差容忍：访问令牌与断言 ±30 秒，证明 JWT ±60 秒（§5.4）；实现 SHOULD 开启 NTP。

### 4.4 标识符
- `device_id`、`task_id`、`session_id`、`jti`、`nonce`、帧 `id` 为长度 1–128、字符集 `[A-Za-z0-9._~-]` 的不透明字符串，熵值 MUST ≥ 122 比特（或 UUIDv7 / ULID）。`device_id` MUST NOT 包含 `/`。

### 4.5 路由命名
- 协议自定 HTTP 路径每段 MUST 为单个小写单词（`[a-z0-9]+`，禁止 `-` / `_` 复合词），路径参数 MUST 为单词（如 `{task}`、`{device}`），文件名主名 MUST 为单词（如 `jwks.json`）。
- 外部标准例外：`/.well-known/…`（RFC 8615）、`/v1/chat/completions`、`/v1/models`、`/v1/messages` 及上游 Ollama `/api/chat`、`/api/tags`。仓库由 `scripts/route-lint.py` 自动校验。

## 5. 密钥、令牌与证明（JOSE 配置）

### 5.1 密钥
- 设备与网关均使用 Ed25519（RFC 8032）。JSON 公钥为 OKP JWK `{"kty":"OKP","crv":"Ed25519","x":"<32字节base64url>"}`；设备授权请求中裸传 32 字节 base64url。
- **指纹（RFC 7638）**：`base64url(SHA-256('{"crv":"Ed25519","kty":"OKP","x":"' + x + '"}'))`（键字典序、无空白），用作 `cnf.jkt` 与 `kid`。
- 设备私钥 MUST NOT 离开设备，SHOULD 存系统密钥库，至少 MUST 加密存储。
- 网关 MUST 在 `/.well-known/jwks.json` 发布签名公钥；轮换期间 MUST 同时保留新旧公钥至少一个访问令牌 TTL。

### 5.2 JWS 通用规则
所有 JWS 使用紧凑序列化。验证方 MUST 依次校验（向量见 `spec/testvectors/jose.json`）：
1. 恰好三段且均为严格无填充 base64url（§4.2）；
2. 受保护头为 JSON 对象且**仅允许 `alg`、`typ`、`kid`**，出现 `crit`、`b64`、`jwk` 等任意其他字段 MUST 拒绝；
3. `alg` MUST 为 `"EdDSA"`；`typ` MUST 匹配预期值（下表）；
4. 若存在 `kid`，MUST 等于验证公钥的 RFC 7638 指纹；
5. 对 ASCII `protected || "." || payload` 验证 Ed25519 签名（SHOULD 严格验签），通过后再解析载荷为 JSON 对象；
6. 校验必需声明类型：NumericDate（`iat`/`exp`）为 `0..2^53-1` 整数且 `exp ≥ iat`；必需标识符为非空字符串（配对前证明 JWT 的 `iss` 可为空字符串）。

必需声明汇总：证明 JWT `iss`(可空)/`aud`/`iat`/`jti`/`ath`；访问令牌与断言 `iss`/`sub`/`aud`/`iat`/`exp`/`jti`；任务签名 `task_id`/`device_id`/`model`/`nonce`/`iat`/`exp`（每个 `blobs[]` 含非空 `id`/`media_type`、非负整数 `size`、32 字节 base64url `sha256`）；元数据 `issuer`/`tenant`/`audience`/`iat`/`exp`；E2EE 密钥声明 `iss`/`sub`/`iat`/`exp`。

| 用途 | `typ` | 签名方 | `kid` |
|---|---|---|---|
| 访问令牌 | `at+jwt` | 网关 | 网关指纹（REQUIRED） |
| 客户端断言（刷新） | `JWT` | 设备 | 设备指纹（OPTIONAL） |
| 证明 JWT | `lmbp-proof+jwt` | 设备 | 禁止携带 |
| 任务签名 | `lmbp-task+jws` | 网关 | 网关指纹（REQUIRED） |
| 签名元数据（§19.1） | `lmbp-metadata+jwt` | 网关 | 网关指纹（REQUIRED） |
| E2EE 密钥声明（§17.1） | `lmbp-e2ee-key+jwt` | 设备 | 设备指纹（REQUIRED） |

### 5.3 访问令牌（RFC 9068）
声明：`iss`（网关 origin，§18.1）、`sub`（`device_id`）、`aud`（`<iss>/tenants/<tenant>`）、`tenant`、`iat`、`exp`（`exp - iat` SHOULD ≤ 900s，MUST ≤ 3600s）、`jti`、`cnf.jkt`（设备公钥指纹）。网关校验时 MUST 核对上述全部声明、时间窗（±30s）及设备处于 `active` 状态且归属该租户。

### 5.4 证明 JWT（`typ: lmbp-proof+jwt`）
声明：`iss`（`device_id`，配对阶段为 `""`）、`aud`（`lmbp:token` / `lmbp:hello` / `lmbp:session.token`）、`iat`、`jti`、`ath`（`base64url(SHA-256(UTF-8(凭据)))`，分别绑定 `device_code`、当前访问令牌、新访问令牌）。验证方 MUST 校验设备公钥签名、`|now - iat| ≤ 60` 及 `jti` 在 120 秒内未重放（多实例部署亦须全局去重）。

### 5.5 客户端断言（RFC 7523）
设备刷新令牌时提交：`typ: JWT`、`iss = sub = device_id`、`aud = <iss>/lmbp/v1/token`、`exp - iat ≤ 300`、`jti` 在 `exp + 60` 秒内不可重放。

### 5.6 任务签名（`typ: lmbp-task+jws`）
载荷结构见 [`task.run.payload.json`](../spec/schemas/task.run.payload.json)：`task_id`（等于信封 `task_id`）、`iat`/`exp`（SHOULD ≤ 60s，设备拒绝 `now > exp`）、`nonce`（≥ 16 字符，`exp + 60` 秒内防重放）、`device_id`、`model`（不含 `device_id/` 前缀）、`messages`（1–200 条，E2EE 时省略）、可选 `tools`/`tool_choice`/`blobs`/`e2ee`/`max_tokens`/`temperature`/`top_p`/`stop`。

网关签名前 MUST 按 Schema 校验载荷，不满足以 400 `BAD_REQUEST` 拒绝。设备验签失败 MUST 回 `task.error(BAD_SIGNATURE)` 且 MUST NOT 调用模型。

## 6. HTTP 接口

完整契约见 [`spec/openapi.yaml`](../spec/openapi.yaml)。生产环境 MUST 使用 TLS ≥ 1.2（开发回环地址除外）。

**缓存规则**：所有 JSON 响应（含错误与 `/healthz`）MUST 带 `Cache-Control: no-store`；仅 §6.1 公开发现文档 MAY 设 `Cache-Control: public, max-age=300`；SSE 使用 `Cache-Control: no-cache`。

### 6.1 发现文档
- 租户后端 SHOULD 提供 `GET /.well-known/avora`：`{gateway_url, tenant, link_url, protocol: "lmbp"}`（不含任何秘密）。
- 网关 MUST 提供 `GET /.well-known/jwks.json`（`application/jwk-set+json`）与 `GET /.well-known/lmbp[?tenant=<id>]`（§18.2、§19.1）。

### 6.2 设备授权：`POST /lmbp/v1/device/authorize`
- MUST 支持 `application/x-www-form-urlencoded`（MAY 支持 JSON），参数：`tenant`（已注册，否则 400 `invalid_client`）、`public_key`（裸 32 字节 base64url）、`device_name`（≤ 100 码点，拒绝 C0/C1 控制符、零宽及双向控制字符，UI MUST 纯文本展示并标明为设备自报）。
- 限流：按客户端地址每分钟限速（参考 60 次）且每租户并发待确认数上限（参考 1000），超限返 429 `{"error":"slow_down"}` 与 `Retry-After`。
- 返回 `{device_code, user_code, expires_in, interval}`（`interval ≥ 1`；`user_code` 为 `XXXX-XXXX`，字母表 `BCDFGHJKLMNPQRSTVWXZ`，比对忽略大小写与分隔符；网关 SHOULD 仅存 `device_code` 哈希）。`verification_uri` 可选（由发现文档 `link_url` 告知）。

### 6.3 令牌：`POST /lmbp/v1/token`
支持表单编码（MAY 支持 JSON）。成功返回 `{access_token, token_type: "Bearer", expires_in, device_id, gateway_key, issuer?}`；错误按 RFC 6749 §5.2 返回 400 `{"error":"..."}`。

- **`device_code` 授权**：MUST 按序处理：① 未知码 → `invalid_grant`；② 证明无效或 `jti` 重放 → `invalid_grant`（**先验证明再暴露状态**）；③ 已过期/已拒绝/已使用 → `expired_token` / `access_denied` / `invalid_grant`（此时 MUST NOT 写入 `jti`）；④ 未确认时轮询过快返 `slow_down` 并使 `interval += 5s`（同一码第 11 次触发 `slow_down` 时直接置为 `expired_token`），否则返 `authorization_pending`；⑤ 已确认则一次性消费并签发令牌。`jti` 去重表 MUST 按到期淘汰，禁止全表扫描。
- **`jwt-bearer` 授权**：校验 §5.5 断言；设备不存在或已吊销返 `invalid_grant`，设备收到后 MUST 停止重试并提示重新配对。

### 6.4 租户管理接口
认证：`Authorization: Bearer <租户 Key>` + `X-End-User`（1–128 可打印 ASCII）。租户 Key 仅限服务端使用，网关仅存哈希并常数时间比对。错误使用 RFC 9457（`application/problem+json`，含扩展 `code` 及 `type: https://avora.dev/problems/<kebab-code>`）。越权访问他人资源 MUST 返回 404。

| 接口 | 说明 |
|---|---|
| `POST /lmbp/v1/tenant/devices/approvals` `{user_code, jkt?, deny?}` | 原子、一次性确认或拒绝配对码；`jkt` 不符返 409；每终端用户每分钟失败（含查询）达 10 次返 429 `RATE_LIMITED` |
| `GET /lmbp/v1/tenant/devices` | 列出当前用户已确认设备（MUST NOT 含待确认配对），含 `created_at`、`public_key`、`jkt`、`e2ee_key` 及在线时的能力/并发/显示名 |
| `GET /lmbp/v1/tenant/tasks/{task}/events` | 配合 `Last-Event-ID` 读取 **OpenAI Chat 格式**任务流，流前错误为 Problem Details（§14.4） |
| `POST /lmbp/v1/tenant/devices/{device}/revoke` | 吊销设备并立即断会话，在途任务按 §7.5 结束（已下发为 `502 OUTCOME_UNKNOWN`） |

### 6.5 OpenAI 兼容接口
认证同 §6.4，错误格式为 OpenAI 错误对象 `{"error":{"message","type","code","param?"}}`。

- `GET /v1/models`：列出当前用户在线设备模型，`id` 为 `<device_id>/<model>`，可选 `display_name` 与 `lmbp` 详情（§16.1）。
- `POST /v1/chat/completions`：纯文本体 SHOULD ≤ 1 MiB，含附件 ≤ 48 MiB；响应头带 `X-Task-Id`。支持 `stream`（SSE `chat.completion.chunk` + 15s `: keep-alive` + `[DONE]`；出错发 `data: {"error":...}` 且不发 `[DONE]`）、`tools`、多模态、`lmbp_e2ee`、`Idempotency-Key`、`Last-Event-ID`。调用方断开（**含非流式**）MUST 在 2 秒内发 `task.cancel(client_disconnected)`（带幂等键按 §14.4 宽限）。
- 参数校验（共享向量 `spec/testvectors/params.json`，非法值 400 `BAD_REQUEST` 带 `param`，`null` 视同未传）：`model`（非空）、`messages`（1–200 条，`tool` 须带 `tool_call_id` 与 `content`，`tool_calls` 仅限 `assistant`）、`temperature`（0–2）、`top_p`（0–1）、`max_tokens`/`max_completion_tokens`（正整数，同时出现且不相等时拒绝并标出 `max_completion_tokens`）、`stop`（非空串或 1–4 项数组，每项 ≤ 256 码点）、`n`（仅 1）、`stream`（布尔）、`tools`（≤ 128，函数名 `^[A-Za-z0-9_-]{1,64}$`）、`tool_choice`（`none`/`auto`/`required`/指定函数；非 `none` 须有 `tools`）。未列字段处理见 §16.5。

### 6.6 模型路由
- 对调用方，`id` 是不透明调用标识，`display_name` 仅用于展示，`lmbp.model_id` 是来源模型名；不得拼接、拆分或跨用户复用路由。批准不代表上线。重配后旧路由不迁移，重新列出并让用户选择。
- 网关只按第一个 `/` 分割：首段命中本租户本用户的设备 ID（包括已吊销绑定），或为保留的 `dev_` 前缀时按指定设备处理，后续 `/` 原样保留。指定设备无效、已吊销或离线时 MUST NOT 回退。其余字符串按完整裸名匹配（可含 `/`）。自定义设备 ID 不要求 `dev_` 前缀；清理绑定时须保留已发出的自定义前缀，避免退化为裸名。
- 指定 `<device_id>/<model>`：设备不属调用方或不存在 → 404 `MODEL_NOT_FOUND`；设备离线或未完成握手 → 503 `DEVICE_OFFLINE`；设备在线但未声明该模型 → **404 `MODEL_NOT_FOUND`**；并发已满 → 429 `DEVICE_BUSY` + `Retry-After`。
- 裸名：仅恰好一台在线设备声明时可用；多个匹配返回 400 `BAD_REQUEST`，请使用列表原始 `id`，不得按列表顺序选取；有设备但全部离线 → 503 `DEVICE_OFFLINE`；有在线设备但均未声明或无设备 → 404 `MODEL_NOT_FOUND`。

### 6.7 Anthropic Messages 兼容接口
认证同 §6.4 并兼容 `x-api-key` 头（`anthropic-version` 不校验值）。`POST /v1/messages` 将请求校验并翻译后复用 §6.5/§6.6 全链路：

- **必填与限制**：`model` 与正整数 `max_tokens` 必填；`temperature` 限 0–1；`stop_sequences`（1–4 项，每项 ≤ 256 码点）映射为 `stop`；拒绝 `lmbp_e2ee`、非 `custom` 服务端工具及未知内容块；忽略历史 `thinking`/`redacted_thinking` 块；顶层输出控制见 §16.5。
- **块映射**：`system` → 首条 `system` 消息；`image`（base64 / url）→ `image_url`；`tool_use` / `tool_result` → `tool_calls` / `role: "tool"`（`is_error: true` 加 `Error: ` 前缀）；`tool_choice` 的 `any` → `required`。
- **响应与续传**：非流式返回 `message` 对象（`stop_reason`：`stop`→`end_turn`、`length`→`max_tokens`、`tool_calls`→`tool_use`）；流式返回标准 Anthropic 事件流（`message_start` → `content_block_*` → `message_delta` → `message_stop`，保活 `event: ping`，出错 `event: error`），每组事件的最后一条带 `id: <seq>` 供 `Last-Event-ID` 续传。
- **错误与模型列表**：错误为 `{"type":"error","error":{"type","message","lmbp_code","lmbp_param?"}}`；`GET /v1/models` 带 `anthropic-version` 头时返回 Anthropic 模型列表格式。

## 7. WebSocket 通道

完整契约见 [`spec/asyncapi.yaml`](../spec/asyncapi.yaml) 与 [`spec/schemas/envelope.json`](../spec/schemas/envelope.json)。

### 7.1 建立连接
- `GET /lmbp/v1/connect`，头含 `Authorization: Bearer <token>` 与 `Sec-WebSocket-Protocol: lmbp`。
- 升级前 MUST 拒绝带 `Origin` 请求（403）、校验子协议 `lmbp`（缺失或仅含带版本号变体返 400 `VERSION_UNSUPPORTED`）、校验令牌（401）及设备有效性与 `cnf.jkt`（403）。
- 网关 MUST 选择子协议 `lmbp`，并关闭同一设备的旧会话。

### 7.2 帧与信封
- 仅使用 WebSocket 文本帧（每帧一个 JSON 对象；收到二进制帧 SHOULD 以 1003 关闭），单帧 UTF-8 字节数 MUST ≤ `max_frame_bytes`（固定 `262144`，超限以 1009 关闭）。
- 握手后收到 `v ≠ 2` 或非法信封：网关回 `error(BAD_REQUEST)` 并丢弃（不断连），设备直接丢弃。
- 信封字段：`v`（`2`）、`type`（`^[a-z][a-z0-9._]{0,63}$`）、`id`（`hello`/`session.token` 必填且响应原样回传）、`task_id`、`seq`（数据帧必填，每方向每任务从 1 递增，`task.run` 恒为 1）、`data`、`jws`（仅 `task.run` 使用且此时无 `data`）。

### 7.3 消息类型

| `type` | 方向 | 说明 |
|---|---|---|
| `hello` / `welcome` | 设备→网关 / 网关→设备 | 握手与能力、并发上限协商 |
| `task.run` | 网关→设备 | 仅携带 `jws`（`task.run.payload.json`），`seq = 1` |
| `blob.chunk` | 网关→设备 | 二进制附件分块数据帧（§16.3） |
| `task.delta` / `task.done` / `task.error` | 设备→网关 | 任务流式增量与终止数据帧 |
| `task.ack` | 双向 | 数据帧累计确认（属于 Core，§8.6） |
| `task.cancel` | 网关→设备 | 取消任务（`client_disconnected` / `timeout` / `protocol_error` / `unknown_task`） |
| `session.token` | 双向 | 会话内无缝续期令牌 |
| `models.update` | 设备→网关 | 更新模型列表与并发；非法时回 `error(BAD_REQUEST)` 且整帧不生效；提高并发时在同锁内 FIFO 唤醒排队任务 |
| `ping` / `pong` / `error` | 双向 | 应用层可选心跳 / 连接级错误 |

### 7.4 握手
1. 设备建连后 MUST 在 15 秒内发首帧 `hello`，否则断开。
2. 网关严格按序检查（任一失败回同 `id` 的 `error` 并断开）：① `v == 2`（否则 `VERSION_UNSUPPORTED`）；② 符合 `hello.json`（`max_concurrency` 须为 1–16，越界拒绝不截断，`model_names` 1–128 码点，否则 `BAD_REQUEST`）；③ `device_id == token.sub`、证明绑定本次连接令牌且 `jti` 未重放（否则 `UNAUTHENTICATED`）；④ 扩展语义（`flow`/`e2ee_key`，否则 `BAD_REQUEST`）。
3. 网关回复 `welcome`：`capabilities` 取双方交集，`max_concurrency = min(hello.max_concurrency, 网关上限)`，`max_frame_bytes = 262144`。

### 7.5 任务与顺序
- 设备收到 `task.run` 后依次核验签名、`device_id`、`exp`、`nonce`、本机白名单与并发上限，失败回 `task.error` 且不调用模型。
- 设备回报帧 `seq` 从 1 严格递增，终止帧（`task.done` / `task.error`）后不得再发帧；网关遇跳号以 `INTERNAL`（502）结束任务并发 `task.cancel(protocol_error)`。
- 未协商 `resume` 时连接断开：未下发任务返 `DEVICE_OFFLINE`（可重试），已下发任务返 `OUTCOME_UNKNOWN`（不可自动重试）。设备被吊销同样按此结束，MUST NOT 对调用方返回 `UNAUTHENTICATED`。

### 7.6 取消
调用方断连、超时或协议违规时网关发 `task.cancel`，完整交互规则见 §8.6。

### 7.7 心跳与续期
- 网关每 `heartbeat_seconds` 发 WS ping，设备回 pong；60 秒无数据任一方 MAY 断开。
- 设备 SHOULD 在 `max(token_expires_at - 60, 剩余一半)` 时以 `jwt-bearer` 取新令牌并发送 `session.token`（证明 `aud = lmbp:session.token`，`ath` 绑定新令牌）；令牌过期超 30 秒未续期网关 MUST 断开。

## 8. 状态机

- **§8.1 配对（`device_code`）**：`pending → approved → consumed` | `denied` | `expired`。
- **§8.2 设备记录**：`active → revoked`（终态，立即断会话且禁止取新令牌）。
- **§8.3 会话（网关）**：`UPGRADED → (hello 有效) OPEN → CLOSED`（15s 超时或失败直接 `CLOSED`）。
- **§8.4 任务**：网关侧 `RUNNING → SUCCEEDED | CANCELLED | FAILED`；设备侧 `RECEIVED → REJECTED | (EXECUTING → DONE | ERROR | CANCELLED)`。
- **§8.5 设备重连**：`IDLE → TOKEN → CONNECTING → HANDSHAKE → OPEN`；断线指数退避（1s 起翻倍至 30s，加抖动）；遇 `invalid_grant` 进入 `REVOKED` 停止重连。

### 8.6 取消、确认与窗口回收
**确认（`task.ack`）属于 Core**，不依赖 `flow` 或 `resume`。网关先校验设备数据帧信封与正文 Schema，再持久化、交付并确认。

| 行 | 网关状态 | 事件 | 动作 | 下一状态 |
|---|---|---|---|---|
| U1 | 未知 | 收到设备数据帧 | 回 `task.cancel(unknown_task)`，不确认不交付 | 未知 |
| R1 | RUNNING | 本地终止（断连/超时/慢消费者/错误） | 发 `task.cancel(reason)` | DRAINING |
| R2 | RUNNING | 收到按序合法数据帧 | 持久化、交付、确认；若为终止帧则结束并忘记 | RUNNING / 未知 |
| R3 | RUNNING | 收到跳号或非法终止帧 | 任务 `INTERNAL` 失败，发 `task.cancel(protocol_error)`，不确认 | DRAINING |
| D1 | DRAINING | 收到非终止数据帧 | 照常确认（回收窗口），不交付不报错 | DRAINING |
| D2 | DRAINING | 收到终止帧 | 确认并忘记任务 | 未知 |
| D3 | DRAINING | 本地淘汰（参考每设备上限 1024） | — | 未知 |
| F1 | 未知（已结束） | 终止帧后再收到数据帧 | 同 U1 | 未知 |

设备侧：**N1**（执行中收到非 `unknown_task` 取消）SHOULD 中止并回 `task.error(CANCELLED)`；**N2**（已结束/未知）MUST 忽略；**N3**（`unknown_task`）MUST 停止并可丢弃未确认帧；**N4**（收到 `task.ack`）释放 `seq` 及以前未确认帧与窗口，终止帧确认后忘记任务。

## 9. 错误码

`error` / `task.error` 格式 `{code, message, retryable?}`；未知 `code` 默认不可重试除非 `retryable: true`。OAuth 端点沿用 RFC 6749/8628 错误值。

| code | 含义 | 建议 HTTP | 默认可重试 |
|---|---|---|---|
| `UNAUTHENTICATED` | 令牌或证明无效 | 401 | 否 |
| `FORBIDDEN` / `CONSENT_DENIED` | 权限或策略拒绝 / 用户拒绝配对同意 | 403（越权资源 404） | 否 |
| `BAD_REQUEST` / `CAPABILITY_UNSUPPORTED` / `VERSION_UNSUPPORTED` | 格式或参数非法 / 能力不支持 / 协议版本不支持 | 400 | 否 |
| `MODEL_NOT_FOUND` | 在线设备未声明模型或资源不可见 | 404 | 否 |
| `PAYLOAD_TOO_LARGE` / `IDEMPOTENCY_KEY_REUSED` | 请求或附件超限 / 幂等键复用于不同请求体 | 413 / 422 | 否 |
| `DEVICE_BUSY` / `RATE_LIMITED` | 设备并发满 / 触发限流 | 429 | 是 |
| `BAD_SIGNATURE` / `UPSTREAM_ERROR` / `INTERNAL` / `OUTCOME_UNKNOWN` / `E2EE_DECRYPT_FAILED` | 验签失败 / 上游出错 / 内部或协议错误 / 断线结果未知 / 解密失败 | 502（内部 500；解密 400/502） | 否（上游/内部视情况） |
| `DEVICE_OFFLINE` / `TIMEOUT` | 设备离线 / 任务超时 | 503 / 504 | 是 |
| `CANCELLED` / `FLOW_CONTROL` / `SLOW_CONSUMER` | 任务取消 / 超流控窗断连 / SSE 消费者过慢 | — | 否 |

## 10. 超时与限制

API 入参、JWS 载荷与编码帧三阶段均按同一规范值校验（conformance `Z6*` / `Z9`）：

| 项目 | 规范值 | 级别 |
|---|---|---|
| `hello` 超时 / 读空闲超时 / 心跳间隔 | 15s / 60s / 20s | MUST / SHOULD / SHOULD |
| 单帧上限 `max_frame_bytes`（含已签名 `task.run`） | 262144 字节（UTF-8 编码后，双向适用；超限 1009 断连或 413 拒绝） | MUST |
| 单任务累计输出（全部 `task.delta.data` 编码后） | ≤ 64 MiB（67108864 字节，明文/密文同计；超限 `task.cancel(protocol_error)` + 502） | MUST |
| 访问令牌 TTL / 过期宽限 / 证明偏差 / 断言 TTL | ≤ 15m（上限 60m）/ 30s / ±60s / ≤ 300s | SHOULD/MUST |
| `device_code` 有效期 / 初始轮询间隔 | 10m / ≥ 1s（每次 `slow_down` +5s） | SHOULD / MUST |
| `task.run` 有效期 / 任务总时长 / 并发排队 | ≤ 60s / 10m / FIFO ≤ 15s 后 429 | SHOULD |
| `max_concurrency` / 模型数 / `messages` / `tool_calls[].index` | 1–16（越界拒绝不截断）/ ≤ 500 / 1–200 / 0–127 | MUST |
| 字符串长度（码点）与 ASCII 头 | `device_name` ≤ 100、`model_names` 1–128、`stop` ≤ 256；`X-End-User` 1–128、`Idempotency-Key` 1–255 | MUST |
| 限流：设备授权 / 确认失败 | 60 次/分/IP、1000 待确认/租户 / 10 次/分/终端用户 | MUST |
| 续传窗 / 流控默认窗（最小 ≥ `max_frame_bytes`） | 30s / 每任务 1 MiB、每连接 4 MiB（`conn ≥ task`） | SHOULD / MUST |
| 单 blob / 单任务 blob / 内联阈值 / E2EE 有效期 | ≤ 20 MiB / ≤ 32 MiB / 16 KiB / 300s | MUST / SHOULD / MUST |

## 11. 版本与能力协商

- **版本号规则**：本规范为 LMBP 2.0。WebSocket 子协议名固定为 `lmbp`（不含版本号）；主版本仅由信封 `v`（`2`）、元数据 `protocol_versions: ["2.0"]` 与配对链接 `v=2` 表达。不兼容变更 MUST 递增信封的 `v`；次版本仅做兼容扩展。
- **1.x 拒绝**：2.0 实现 MUST NOT 降级。1.x 设备升级后发 `v ≠ 2` 的 `hello` 时，网关回复 `error(VERSION_UNSUPPORTED)` 并断开；设备端遇到非 `lmbp` 子协议、不含 `"2.0"` 的网关或非 `v=2` 的配对链接 MUST 拒绝。
- **兼容扩展**：未知字段 MUST 忽略；网关遇未知 `type` 回 `error(BAD_REQUEST)` 不断连，设备忽略；私有扩展建议以 `x-` / `x.` 开头。
- **能力交集**：`welcome.capabilities` MUST 为 `hello.capabilities` 与网关支持能力的交集，包括 `session.token`、`models.update`、`resume`、`flow`、`tools`、`multimodal`、`e2ee`。

## 12. 安全要求

1. **TLS 传输**：生产 MUST 使用 `https` / `wss` 且设备校验证书。
2. **最小凭据与密钥绑定**：访问令牌短期有效且绑定设备公钥指纹（`cnf.jkt`）。
3. **固定网关公钥**：设备只执行由配对固定公钥（或 TLS 保护的 JWKS）签名的 `task.run`。
4. **防重放**：去重证明 `jti`、断言 `jti`、任务 `nonce`、E2EE `rid` 与一次性 `device_code`；若设备未持久化去重表，MUST 拒绝 `iat` 早于进程启动时间（±2s）的任务。
5. **租户与用户隔离**：查询 MUST 同时过滤 `tenant` 与 `X-End-User`，越权返回 404。
6. **配对防诱导**：禁止匿名查询配对码或向用户列举待确认配对，仅允许通过用户主动输入/打开的配对码确认。
7. **本机策略、静态安全与日志**：设备强制执行本地模型白名单与并发上限；网关 SHOULD 加密存储任务内容并按保留期清理，仅存 `device_code` 与租户 Key 哈希；日志 MUST NOT 输出令牌、密钥、配对码或提示词原文；`/lmbp/v1/connect` 拒绝带 `Origin` 请求。

## 13. 一致性配置与测试

### 13.1 配置（Profile）
网关在元数据 `profiles` 中仅列出全部检查通过的配置（MUST 含 `core`）：

| 配置 | 覆盖范围 | 依赖能力 |
|---|---|---|
| `core` | §4–§10、§18–§19、§8.6、§14.1 | `session.token`、`models.update` |
| `reliable` | §14.2–§14.4 断线续传、§15 流控窗口 | `resume`、`flow` |
| `tools` / `multimodal` / `e2ee` | §16.1 / §16.2–§16.3 / §17 | 同名能力 |
| `openai` / `anthropic` | §6.5、§16.4–§16.5 / §6.7 | — |

### 13.2 需求 ID 与检查
需求 ID 与检查编号永久稳定（`spec/validate.sh` 校验下表与 `lmbp-conformance -list` 完全一致）：

<!-- catalog:begin -->
| 需求 ID | 条款 | 配置 | 要求 | conformance 检查 |
|---|---|---|---|---|
| CORE-01 | §5.2 | core | JWS 严格校验：头只含 alg/typ/kid，alg 为 EdDSA，typ 匹配用途，kid 为公钥指纹，声明类型正确 | Z4a Z4b |
| CORE-02 | §6.1、§18.2 | core | 发现与元数据：JWKS、issuer 同源且来自配置（伪造 Host 不改变 issuer）、protocol_versions 含 2.0、profiles 含 core | S0 D1 M1 M2 M3 M6 M8 M9 |
| CORE-03 | §19.1 | core | 带 ?tenant= 的元数据带网关签名的 SaaS 身份 | M4 M5 M7 |
| CORE-04 | §6.2 | core | 设备授权：表单编码、user_code 格式、no-store、device_name ≤ 100 码点且不含控制与双向格式字符、未注册租户 invalid_client | P1 P2 P3 L1 L4 P9 |
| CORE-05 | §6.3 | core | 令牌端点：先验证明再透露状态，device_code 一次性，无视 slow_down 超过 10 次后 expired_token | P4 P5 T5 P13 |
| CORE-06 | §6.4 | core | 租户确认配对：未知码 404，jkt 不符 409，忽略大小写与分隔符；待确认配对从不列出，确认一次性，失败按终端用户计数 | P6 P7 P8 P10 P11 P12 |
| CORE-07 | §5.3、§18.3 | core | 访问令牌：at+jwt，iss/aud/tenant/sub/cnf.jkt 正确，与 JWKS、元数据一致 | T1 T2 T3 T4 I1 I2 |
| CORE-08 | §5.5 | core | 客户端断言：aud 为本网关令牌端点，jti 防重放 | T6 T7 I3 |
| CORE-09 | §7.1 | core | WebSocket 升级：要求子协议 lmbp（名字不带版本号，带版本号的变体被拒绝），令牌无效 401，选择 lmbp | W1 W2 W4 W8 |
| CORE-10 | §7.4、§11 | core | 1.x 对端被拒：子协议仍为 lmbp，v 为 1 的 hello 回 error VERSION_UNSUPPORTED 后断开 | W9 |
| CORE-11 | §7.4 | core | hello 校验：证明绑定本连接令牌，符合 hello.json，max_concurrency 越界拒绝不截断 | W3 W10 W11 |
| CORE-12 | §7.4、§11 | core | welcome：同 id，能力取交集（任意交集都合法），max_concurrency 在 1 与声明值之间 | W5 W6 W12 X1 |
| CORE-13 | §7.2、§7.3 | core | 帧：只发文本帧，符合 envelope.json，未知 type 不断开，握手后 v≠2 的帧回 BAD_REQUEST | F0 F1 F2 W7 |
| CORE-14 | §7.4 | core | models.update：不符合 models.update.json 时整帧拒绝、不生效；提高 max_concurrency 立即按 FIFO 启动排队请求 | W13 Q1 |
| CORE-15 | §5.6、§7.5 | core | task.run：无 data，JWS 可验证，载荷正确，envelope seq 为 1 | R1 R2 R3 |
| CORE-16 | §7.7 | core | 连接内续期 session.token | K1 |
| CORE-17 | §8.2 | core | 吊销立即断开会话，之后不能取得令牌；进行中的任务以 502 OUTCOME_UNKNOWN 结束 | V1 V2 V3 |
| CORE-18 | §6.6 | core | 在线设备未声明的模型返回 404 MODEL_NOT_FOUND | E1 |
| CORE-19 | §6 | core | JSON 响应带 Cache-Control: no-store | E2 |
| CORE-20 | §10 | core | 限制：messages 1–200 条，帧按 UTF-8 字节计、≤ 262144，单任务输出 ≤ 64 MiB（超出 task.cancel(protocol_error)） | Z6a Z6b Z6c Z6d Z6e Z6f Z6g Z9 |
| CORE-21 | §4.1 | core | X-End-User 为 1–128 个可打印 ASCII 字符 | L2 |
| CORE-22 | §8.6 | core | 确认属于 Core，不依赖 flow：按序数据帧累计确认，跳号让任务失败，本地结束的任务迟到帧照常确认直到终止帧；未知或已结束任务的数据帧回 task.cancel(unknown_task)，不确认 | S1 S2 S3 S4 S5 E7 |
| CORE-23 | §16.1 | core | model_names 只用于展示，未声明模型的条目被忽略 | X-N1 |
| CORE-24 | §8.6 | core | 设备数据帧先校验信封与正文（task.done/task.error 须符合各自 Schema），再接受序号、持久化和确认；非法终止帧让任务失败（task.cancel protocol_error），不确认 | S6 |
| REL-01 | §14、§15 | reliable | 协商 resume 与 flow；协商后确认同样覆盖全部数据帧，网关数据帧（含 blob.chunk）连续编号，续传后跳号仍让任务失败 | X1r X-F1 X-F2 X-F3 |
| REL-02 | §14.2–§14.3 | reliable | 断线续传：重传不重复、不丢失，续传参数有界 | X-R1 X-R2 Z3 |
| REL-03 | §14.4 | reliable | SSE 事件带 id，Last-Event-ID 精确重放 | X-H2 X-H3 |
| REL-04 | §14.4 | reliable | 幂等：同键同体接回，异体 422，按租户和终端用户隔离，排队中的重复请求接回，键为 1–255 个可打印 ASCII | X-H1 X-H4 Z1 Z1b Z7 L3 |
| REL-05 | §14.4 | reliable | 保留期清理已结束任务及其幂等记录 | E6 |
| REL-06 | §15 | reliable | 流量控制：窗口 ≥ max_frame_bytes，并发下不超窗 | Z2 Z6h Z6i |
| TOOLS-01 | §16.1 | tools | tools：协商 tools，每模型能力、签名载荷携带、tool_calls 合并、缺能力 400，index 超出 0–127 让任务失败 | X1t X-T1 X-T2 X-T3 X-T4 X-T5 |
| MM-01 | §16.2–§16.3 | multimodal | 内容片段与 blob：协商 multimodal，缺 vision 400，大 data: URI 走 blob.chunk | X1m X-M1 X-M2 |
| MM-02 | §16.2 | multimodal | 远程图片原样转发，设备不支持时调用方得到 400 CAPABILITY_UNSUPPORTED | E4 |
| E2EE-01 | §17 | e2ee | 端到端加密：协商 e2ee，密钥声明、JWE 原样转发、密封输出 | X1e X-E1 X-E2 X-E3 X-E4 X-E5 |
| OAI-01 | §6.5 | openai | /v1/models 与 SSE 输出 | O1 O2 |
| OAI-02 | §6.5 | openai | 调用方断开（流式与非流式）后向设备发送 task.cancel | C1 E3 |
| OAI-03 | §6.5 | openai | 请求参数校验，共享向量 params.json（长度按码点） | Z8a Z8b Z8c |
| OAI-04 | §16.4 | openai | 声明了 params 的模型：未声明的参数 400 CAPABILITY_UNSUPPORTED | Z8d |
| OAI-05 | §16.5 | openai | 被忽略的字段不写入 task.run | E5 |
| ANT-01 | §6.7 | anthropic | Anthropic Messages 兼容接口 | A1 A2 A3 A4 A5 A6 A7 A8 A9 A10 Z5 E1b |
<!-- catalog:end -->

### 13.3 运行验证
```bash
spec/validate.sh
LMBP_TENANT_KEY=<key> go run ./cmd/lmbp-conformance -gateway https://your-gateway -tenant <tenant> -schemas spec/schemas [-issuer https://public-origin] [-retention 2s]
```

## 14. 断线续传（能力 `resume`）

### 14.1 数据帧与确认（属于 Core）
数据帧（`task.run`、`blob.chunk`、`task.delta`、`task.done`、`task.error`）按任务与方向从 1 连续编号；`task.ack {seq}` 累计确认。重复帧（`seq ≤ 已收`）丢弃，跳号直接失败（§7.5）。

### 14.2 续传握手与 §14.3 任务保留
`welcome` 下发一次性 `resume_token`（≥ 128 比特）与 `resume_window_seconds`。设备在窗口内重连时在 `hello.resume` 报告 `{token, tasks:[{task_id, recv_seq}]}`；网关校验后返回 `welcome.resume` 并轮换新 token，双方先按序重传对方未确认帧再发新帧。窗口内网关保持调用方 SSE（发 keep-alive），超时或未列出的在途任务以 `OUTCOME_UNKNOWN` 结束。

### 14.4 HTTP 侧续传、幂等与持久性保证
- **接入约定**：优先向原流式接口重复 POST（原键、原始字节、同一用户），以保留原事件格式。GET events 返回 Chat SSE，即使原任务为 Messages；只有需要 Chat 格式时才用它。游标为已完成处理的最后一组事件 ID，1–16 位 ASCII 十进制、最大 9007199254740991；缺省、非法或越界按 0 处理，不解析数字前缀。非流式请求不使用游标。
- **SSE 重放**：事件带单调 `id:`（前导 0，随后为设备 `seq`）；携带 `Last-Event-ID: <n>`（同键 POST 或 `GET /lmbp/v1/tenant/tasks/{task}/events`）仅补发 `id > n` 的事件，即使已无增量仍需以终止符（`[DONE]` / `message_stop`）收尾。客户端未读到终止符遇 EOF MUST 视为截断（`IncompleteStreamError`）。
- **幂等与排队**：同一租户与用户内，同一 `Idempotency-Key` 仅可用原接口和逐字节相同的原始 JSON 重接原任务（含排队中任务）。比较校验通过、翻译前的字节（含空白、键序、数字写法、被忽略的字段）；Chat 沿用 `SHA-256(body)`，Messages 为 `SHA-256(ASCII("POST /v1/messages") || 0x0A || body)`。换接口或异体返回 422 `IDEMPOTENCY_KEY_REUSED`；幂等记录与任务行须同事务创建。带键请求在调用方断连后 SHOULD 宽限 30 秒再取消。
- **迁移**：旧网关可能仅保存翻译后 Messages 的摘要，无法无损恢复原请求；先排空在途任务、协调切换，旧键可能返回 422，不得自动换新键重跑。详见[接入指南](saas-quickstart.md)。
- **保留期清理**：定期清理已结束超期任务（生产 ≥ 24h，参考默认 7 天，负值关闭）连同其事件、幂等记录及过期配对；清理后同键重放作为新任务执行。
- **持久化先于确认与单一终态**：先落盘再推送订阅者并发 `task.ack`；所有终止路径（设备终止/超时/取消/慢消费者/错误）经单次原子决策（CAS/锁）竞争胜出后，在同一事务内写入终止事件与任务终态，保证调用方、存储与重启重放一致（损坏或缺失终止事件时重放 `OUTCOME_UNKNOWN`）。

## 15. 流量控制（能力 `flow`）

- **§15.1 窗口**：`hello.flow` / `welcome.flow` 声明 `{task_window, conn_window}`（序列化 WS 文本字节数，MUST ≥ `max_frame_bytes` 且 `conn ≥ task`，默认 1 MiB / 4 MiB）。
- **§15.2–§15.3 收发规则**：接收方在交付后发 `task.ack`（网关取最慢订阅者位置实现端到端背压），超窗发 `error(FLOW_CONTROL)` 并断开；发送方仅在两窗均满足（或窗为空防死锁）时发送，多任务 SHOULD FIFO 分配。
- **§15.4–§15.5 慢消费者与回收**：SSE 长期不读（参考 60s）以 `SLOW_CONSUMER` 结束并取消；本地结束后迟到数据帧按 §8.6 照常确认以回收窗口。

## 16. tools 与多模态（能力 `tools`、`multimodal`）

### 16.1 tools 与模型元数据
- `model_capabilities` 按模型声明 `tools` / `vision` / `audio` / 参数能力；缺能力时返 400 `CAPABILITY_UNSUPPORTED`。
- 可选 `model_names`（1–128 码点）用于展示（`display_name`）；可选 `model_details` 提供 `{scheme_id, scheme_name, model_id}`，网关在 OpenAI `/v1/models` 中以 `lmbp: {model_id, scheme, device}` 返回。未声明模型的条目 MUST 忽略；推理请求始终使用 `id`。
- `task.delta.tool_calls` 沿用 OpenAI 分片格式（`index` 0–127，越界按 §10 失败），非流式按 `index` 合并。

### 16.2–16.3 多模态片段与 blob
- `content` 数组支持 `text`、`image_url`（仅 `https://` 与 `data:`，拒绝 `http://`）、`input_audio`。网关 MUST NOT 下载或改写 `https://` 图片；设备不支持远程图片时 MUST 返回 `CAPABILITY_UNSUPPORTED`，不得静默丢弃。
- 大于 16 KiB 的 `data:` URI / 音频由网关转为 blob：载荷改写为 `lmbp-blob:<id>` 并经 `blob.chunk`（每块 ≤ 96 KiB）按序发送，设备校验全部 `size` 与 `sha256` 一致后才执行。单 blob ≤ 20 MiB，单任务 ≤ 32 MiB（超限 413）。

### 16.4 请求参数能力
模型声明 `params` 标记后，未列出的参数（`temperature` / `top_p` / `stop` / `max_tokens`）由网关直接 400 `CAPABILITY_UNSUPPORTED` 拒绝。`/v1/messages` 必填的 `max_tokens` **不得剥离**，模型明确不支持时同样拒绝；未带 `params` 时由设备检查，不得静默忽略。

参考实现中，OpenAI、Anthropic 和 Ollama 声明全部 4 项参数。Codex、Grok Build ACP 和 Antigravity 声明 `tools params`。这三个后端在确认支持图片输入后还会声明 `vision`。详见 [CLI 后端](backend-architecture.md#cli-后端)。

### 16.5 忽略与拒绝字段汇总
- **拒绝**：§6.5/§6.7 非法取值或 `n ≠ 1`（400）、`/v1/messages` 的 `lmbp_e2ee`/未知块/非 `custom` 工具（400）、缺 `tools`/`vision`/`audio`/参数能力（400 `CAPABILITY_UNSUPPORTED`）、非 `https://`/`data:` 图片（400）、超限载荷或附件（413）。
- **不支持的输出控制**：下列已知字段非 `null` 时，除下述中性值外，网关 MUST 在派发前返回 400 `BAD_REQUEST`，错误中标出 `param` / `lmbp_param`。不得假装已按要求生成。参见 `spec/testvectors/params.json`。
  - Chat：`response_format`、`seed`、`parallel_tool_calls`、`logprobs`、`top_logprobs`、`frequency_penalty`、`presence_penalty`、`logit_bias`、`reasoning_effort`、`prediction`、`modalities`、`audio`。允许中性值 `response_format.type=text`、`logprobs=false`、两项 penalty 为 0、空 `logit_bias` 对象、`modalities=["text"]`。
  - Messages：顶层 `thinking`（`type=disabled` 除外）、`top_k`、`container`、`output_config`、`output_format`、`tool_choice.disable_parallel_tool_use`。历史消息中的思考块仍按 §6.7 处理。
- **忽略（不写入 `task.run`）**：上述中性值、`metadata`、`service_tier`、Chat 的 `user`/`stream_options`/`store` 等辅助字段及未知扩展。不得据此假设网关实现了日志留存、用量事件或上游服务分级。

## 17. 端到端加密（能力 `e2ee`）

目标：提示词与模型输出对网关不可见（网关仅见路由、用量与结束原因）。

- **§17.1–§17.2 密钥声明与信任锚**：设备用身份私钥签发 X25519 公钥声明（`typ: lmbp-e2ee-key+jwt`，≤ 30 天）经 `hello`/`models.update` 上报。租户在配对确认时钉住设备身份公钥指纹 `jkt`（不符 409），并用该 `jkt` 校验证书与密钥声明，防止恶意网关替换公钥。
- **§17.3–§17.4 密封请求**：租户生成唯一 `rid` 与每请求随机 32 字节 `response_key`，以 JWE 紧凑序列化（固定 `alg: "ECDH-ES"`、`enc: "A256GCM"`、`cty: "lmbp-request+json"`，禁 `zip`/`crit`）经 `lmbp_e2ee` 提交（禁止同带明文 `messages`/`tools`）。网关作为 `application/jose` blob 透传；设备解密并校验 `now - iat ≤ 300`、`rid` 去重与密封 `model` 一致，失败回 `E2EE_DECRYPT_FAILED`。
- **§17.5–§17.6 密封输出与威胁模型**：设备以 `response_key` + AES-256-GCM 加密每帧结果（nonce = `0x00000000 ‖ BE64(seq)`，AAD = `"lmbp-e2ee/v1|" + rid + "|" + type + "|" + seq`）；`task.done` 另保留明文 `finish_reason`/`usage` 供计费。租户 MUST 按 `seq` 连续读取直至密封 `task.done`，防网关重排、删改、重放或截断（不防 DoS 或流量元数据观察；设备 SHOULD 定期轮换 X25519 密钥）。

## 18. 网关身份绑定

- **§18.1 `issuer`**：网关对外 https origin（小写、无路径/查询/默认端口，开发回环允许 http），MUST 显式配置，MUST NOT 从请求 `Host` 推导。
- **§18.2 元数据（`GET /.well-known/lmbp`）**：返回 `issuer`、`jwks_uri`（同源）、各端点（同源）、`protocol_versions`（含 `"2.0"`）、`profiles`（含 `"core"`）、`capabilities`、`scopes_supported`；带 `?tenant=` 时附 §19.1 签名身份，未知租户 404。
- **§18.3–§18.4 令牌受众与设备校验**：访问令牌 `iss = <issuer>`、`aud = <issuer>/tenants/<tenant>`；设备断言 `aud = <issuer>/lmbp/v1/token`。设备持久化 `issuer` 与 `audience`，之后每次取令牌 MUST 核对签名、`iss`、`aud`、`tenant`、`sub`、`cnf.jkt`，任一不符立即停止重连。

## 19. 配对同意

- **§19.1 签名元数据**：`GET /.well-known/lmbp?tenant=<id>` 附加 `tenant`、`audience`、`saas`（`name` 必填及 logo/主页/隐私/条款/`pairing_uri`）、`requested_models`、`requested_scopes`、`iat`/`exp`（≤ 24h）及网关签名的 `signed_metadata`（`typ: lmbp-metadata+jwt`）。设备 MUST 仅采信验签后的值并核对各端点同源，且最终令牌响应的 `gateway_key` 须与签名元数据密钥一致。
- **§19.2 作用域**：`lmbp.chat`、`lmbp.tools`、`lmbp.vision`、`lmbp.audio`（用于同意页展示，执行仍以本机策略为准）。
- **§19.3 同意流程**：校验签名元数据后向用户展示 SaaS 身份、网关、请求权限与密钥指纹，须用户显式点「同意」或「拒绝」（超时视同拒绝）；拒绝不发网络请求并返回 `CONSENT_DENIED`；已拒绝的 `user_code` 不可再批准（403 `CONSENT_DENIED`）。交互式应用 MUST NOT 跳过同意页。
- **§19.4 深链接**：`lmbp://pair?v=2&gateway=<origin>&tenant=<id>[&remote=<origin>]`，拒绝非 `v=2` 或重复参数，禁止携带秘密或展示文案。

## 20. 本机审计日志与用量统计（桌面端，非线协议）

每条已完成任务记录元数据（`connection_id`、`gateway`、`tenant`、`saas_name`、`task_id`、`model`、`adapter`、时间、状态、错误码、Token 数、延迟、`e2ee`/`tools`/图片数），**MUST NOT 记录提示词、输出或附件原文**。支持多维聚合，默认保留 90 天定期清理；删除方案或连接 MUST NOT 删除审计记录。参考实现：`internal/audit`（`audit.db`）、CLI `avora usage` / `avora audit`。

## 21. 尚未定义的内容

网关多实例会话路由与共享续传存储、E2EE 多设备密钥透明日志、网关侧计费接口及按 SaaS 配额策略。后续方向见非规范草案 [`lmbp-2-p2-draft.md`](lmbp-2-p2-draft.md)。

---

## 附录 A. 相对 1.0 的变更

2.0 与 1.x 不互通（§11）；E1–E7 为 1.0 勘误并入正文：

| 项 | 1.0 | 2.0 | 条款 |
|---|---|---|---|
| 版本标识 | `v: 1`、`["1.0"]`、`v=1` 链接 | 子协议仍 `lmbp`；`v: 2`、`["2.0"]`、`v=2` 链接；1.x `hello` 回 `VERSION_UNSUPPORTED` 断开 | §7.1、§7.4、§11、§19.4 |
| `task.run` 的 `seq` | 仅协商 `resume`/`flow` 时出现 | 必填且恒为 1 | §7.2 |
| `max_concurrency` / 帧校验 | 越界截断，部分校验 | 按 Schema 整体校验，越界拒绝不截断；握手后 `v ≠ 2` 回 `BAD_REQUEST` 不断连 | §7.2–§7.4、§10 |
| 字符串长度与 ASCII 头 | 各语言不一致 | 统一按 Unicode 码点；`X-End-User`/`Idempotency-Key` 限可打印 ASCII | §4.1、§10 |
| 取消、确认与配置分级 | 分散描述、4 级 | §8.6 状态表 + 7 个 Profile 与稳定需求 ID（§13） | §8.6、§13 |
| E1–E7 勘误 | 详见旧版 | E1 在线无模型 404；E2 JSON `no-store`；E3 非流式断连取消；E4 远程图透传；E5 忽略/拒绝表；E6 保留期清理；E7 迟到帧确认 | §6、§8.6、§14.4、§16 |
