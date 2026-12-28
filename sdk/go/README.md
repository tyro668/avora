# lmbpserver：LMBP 服务端 Go SDK

[首次接入与升级](../../docs/saas-quickstart.md) · 由 SaaS 后端从已认证会话取得用户，不能信任浏览器提供的身份。批准后等待模型上线；按当前用户列表的 `id` 调用。Messages 需要模型支持 `max_tokens`。

让你的 SaaS 后端使用**用户自己电脑上的模型**（经 Avora 桌面端）。业务代码只做两件事：

1. **配对**：给用户展示配对链接 / 二维码，再批准用户在桌面端看到的配对码；
2. **调用模型**：标准的 OpenAI（`/v1/chat/completions`、`/v1/models`）或 Anthropic（`/v1/messages`）请求，可以直接用官方 `openai-go` / `anthropic-sdk-go`，也可以用 SDK 自带的进程内客户端。

WebSocket 会话、JOSE 签名、令牌刷新、seq/ack/续传、信用流控、大图分块、E2EE 透传都封装在 SDK 内部（内嵌参考网关 `internal/lmbp/gateway`，与 `avora server` 同一份代码）。

> **成熟度**：本 SDK 内嵌 **Go 参考网关**（与 `avora server` 同一份代码），是各语言 SDK 的行为基准。Node、Python、Java SDK 是独立重新实现，与它存在真实的行为差异。
> 通过共享 Schema、测试向量和 `lmbp-conformance` 不等于符合规范，只说明在被检查的点上一致；见[各实现与成熟度](../../docs/implementations.md)。

## 安装

```bash
go get github.com/tyro668/avora/sdk/go
```

需要 Go ≥ 1.22（`go.mod` 下限）；为包含标准库安全修复，建议用 Go ≥ 1.24.6。SQLite 存储使用纯 Go 驱动，无需 cgo。

`OpenSQLiteStore(path, key)` 与 `avora server -db` 接收**文件名**，不是 SQLite URI；仅 `:memory:` 表示内存库。`#`、`?`、`%` 按文件名原样处理（受系统文件名限制）。新文件在 Unix 上只允许属主访问。

升级提醒：旧版可能在 `#` 或 `?` 前截断路径，或把 `%61` 等当成转义字符。若原路径尚不存在而旧落点已有文件，启动会停止并提示 `possible legacy SQLite file`，不会自动接管数据库。先停写并核实各实例实际连接的文件，使用 SQLite 备份功能创建一致性备份，核对租户与配对记录，再把确认的备份恢复到指定的独立文件名，验证后重启。若多套配置曾指向同一个文件，先核清数据归属，不要直接复制给各租户或只移动 `.db` 而忽略 WAL。


## 快速开始（net/http）

以下代码放在你的后端包中；`tenantKey` 来自服务端密钥配置，`userID` 来自已验证的登录会话。启动时创建服务，挂载 `srv.Middleware(mux)`，退出时 `srv.Close()`。默认内存仅供开发；部署时配置持久存储。

```go
package integration

import (
    "context"
    "errors"
    lmbpserver "github.com/tyro668/avora/sdk/go"
)

func newGateway(ctx context.Context, tenantKey string) (*lmbpserver.Server, error) {
    return lmbpserver.New(ctx, lmbpserver.Options{
        Issuer: "https://saas.example.com", // 必填，公网 origin，不含路径
        Tenants: []lmbpserver.Tenant{{ID: "acme", APIKey: tenantKey}},
    })
}

func pairing(srv *lmbpserver.Server) (lmbpserver.PairingInfo, error) {
    return srv.Pairing.Create("acme") // Link、QRSVG、QRPNG
}

// 先展示 DeviceName 与 JKT，将预览与当前登录会话绑定。
func preview(ctx context.Context, srv *lmbpserver.Server, userID, code string) (lmbpserver.PendingPairing, error) {
    return srv.Pairing.Lookup(ctx, "acme", userID, code)
}

// 仅在用户确认后传入已核对的指纹。
func approve(ctx context.Context, srv *lmbpserver.Server, userID, code, jkt string) (lmbpserver.ApproveResult, error) {
    if jkt == "" { return lmbpserver.ApproveResult{}, errors.New("请先核对设备指纹") }
    return srv.Pairing.Approve(ctx, "acme", userID, code, jkt)
}

func ask(ctx context.Context, srv *lmbpserver.Server, userID, selectedID, prompt string) (*lmbpserver.Message, error) {
    c, err := srv.Client("acme", userID)
    if err != nil { return nil, err }
    models, err := c.Models(ctx)
    if err != nil { return nil, err }
    for _, m := range models {
        if m.ID == selectedID {
            return c.Messages(ctx, lmbpserver.MessagesRequest{Model: m.ID, MaxTokens: 512,
                Messages: []lmbpserver.AnthropicMessage{{Role: "user", Content: prompt}}})
        }
    }
    return nil, errors.New("模型尚未上线或选择已失效，请刷新模型列表")
}
```

完整示例：[`examples/go-nethttp`](../../examples/go-nethttp/main.go)（独立 Go 模块，演示外部项目引用本 SDK）。

## API

| 分类 | API |
|---|---|
| 构造 | `New(ctx, Options{Tenants, Issuer, Store, SigningKey, MaxConcurrency, Logger, Retention})`；`ctx` 结束时停止过期任务清理 |
| 挂载 | `Handler()`（挂在根路径）、`Middleware(next)`（协议路径由 SDK 处理，其余交给 `next`）、`Close()` |
| 密钥 | `Keys.KID()`、`Keys.PublicJWK()`、`Keys.JWKS()`；`GenerateSigningKey()`、`GenerateTenantKey()`。未传 `SigningKey` 时，签名种子保存在 Store 中（实现了 `SecretStore` 的存储），首次启动生成 |
| 配对 | `Pairing.Link(tenant)`、`Pairing.Create(tenant) → PairingInfo{Link, QRSVG, QRPNG}`、`Pairing.Lookup(ctx, tenant, user, code) → PendingPairing{DeviceName, JKT, ...}`、`Pairing.Approve(ctx, tenant, user, code, jkt)`、`Pairing.Deny(...)`、`Pairing.ListDevices(ctx, tenant, user) → []DeviceInfo{Online, Models, ...}`、`Pairing.RevokeDevice(ctx, tenant, user, id)` |
| 错误 | `ErrCodeInvalid`、`ErrCodeDenied`、`ErrJKTMismatch`、`ErrDeviceUnknown`、`ErrUnknownTenant`、`ErrRateLimited`（按租户和终端用户每分钟 10 次错误配对码后锁定，`Approve`/`Deny` 与 HTTP 批准接口共用同一计数）；模型调用返回 `*APIError{Status, Code, Message}` |
| 进程内客户端 | `Client(tenant, user)` → `Models`、`ChatCompletion`、`ChatCompletionStream`、`Messages`、`MessagesStream`；流为 `*Stream[T]`：`for s.Next() { s.Current() }; s.Err()`，`Close()` 关闭读取，带幂等键时任务可在宽限期内继续。只有读到终止符（`[DONE]`/`message_stop`）时 `s.Err()` 才为 nil；终止符前的 EOF 或断线返回 `ErrIncompleteStream`（`errors.As` 得到 `*IncompleteStreamError{TaskID, LastEventID, Cause}`），用其游标续传。调用选项 `WithIdempotencyKey(k)`、`WithLastEventID(id)`；`s.LastEventID()` 是续传游标，`s.TaskID()` 是任务 ID，`ResumeChatCompletionStream(ctx, taskID, lastEventID)` 从游标之后接着读 |
| E2EE | `SealE2EERequest(dev DeviceInfo, pinnedJKT, E2EERequest) → *E2EESealed{JWE, RID, ResponseKey}`，放进 `ChatRequest.E2EE`；响应帧 `ChatCompletionChunk.E2EE` / `ChatCompletion.E2EE` 依次交给 `rd := sealed.Reader()` 的 `rd.Next(frame)` 解密（要求 seq 连续递增、`task.done` 之后不再有帧），结束时检查 `rd.Finish()`（缺少密封 `task.done` 即视为截断），再用 `DecodeE2EEDelta` 解析 `task.delta`；续传用 `sealed.ReaderAfter(rd.Last())`。`sealed.Open` 只校验单帧，无法发现重排、重复、丢帧或截断。`pinnedJKT` 是配对时记录的设备指纹（`ApproveResult.JKT`），`DeviceInfo.PublicKey` / `E2EEKey` 来自 `ListDevices` |
| 传输层 | `Transport()`：进程内 `http.RoundTripper`，可交给任意 HTTP 客户端（包括官方 SDK 的 `option.WithHTTPClient`） |
| 存储 | `NewMemoryStore()`、`OpenSQLiteStore(path, key32)`（key 非空时 AES-256-GCM 加密提示词、输出与密钥）；自定义存储实现 `Store`（可选 `SecretStore`），只需公开类型 `StoreTenant`、`DeviceAuth`、`Device`、`Idempotency`、`Task`、`Event`、`ErrNotFound`、`ErrExists`（示例：[`examples/customstore`](examples/customstore)） |
| 协议类型 | `ChatMessage`、`Content`、`Text()`、`Tool`、`ToolCall`、`Usage`、`JWK`、`TenantProfile` 等（别名，外部模块无需引用 `internal/`） |

`Approve` 的 `jkt` 参数可选：传入 `Lookup` 返回的设备密钥指纹，可防止配对码被换成其他设备。

## 在后端复用官方客户端

从已验证会话传入当前用户。示例关闭自动重试，避免无幂等键的请求重复执行。需要重试时，遵循[错误与续传约定](../../docs/saas-quickstart.md#5-错误幂等与断流)。

```go
// oaiopt 和 antopt 分别是对应版本 OpenAI 和 Anthropic SDK 的 option 包别名。
oai := openai.NewClient(oaiopt.WithBaseURL("https://saas.example.com/v1/"), oaiopt.WithAPIKey(tenantKey),
    oaiopt.WithHeader("X-End-User", userID), oaiopt.WithMaxRetries(0))
claude := anthropic.NewClient(antopt.WithBaseURL("https://saas.example.com/"), antopt.WithAPIKey(tenantKey),
    antopt.WithHeader("X-End-User", userID), antopt.WithMaxRetries(0))
// 同进程时：option.WithHTTPClient(&http.Client{Transport: srv.Transport()})
```

从 `Models` 获取 `id`，不要拆分。Messages 续传用 `MessagesStream` 重发原键与原请求，附 `WithLastEventID`；`ResumeChatCompletionStream` 返回 Chat 格式。

## 测试

```bash
go test ./sdk/go                         # 真实桌面连接器配对 + memory/sqlite + 中间件 + 进程内客户端
scripts/mock-interop.sh sdk-go sdk-go-sqlite   # lmbp-conformance + 连接器端到端 + 官方 openai/anthropic 客户端
```

## 限制

- 存储是单实例的：多副本部署需要共享会话路由（同一用户的设备 WebSocket 与请求须落到同一实例）。
- `/v1/messages` 不支持 E2EE（`lmbp_e2ee`），需要端到端加密时用 `/v1/chat/completions`。
- Anthropic 模型列表的 `display_name` 缺省回退到 `id`，`created_at` 为占位值。
