# 文档索引

## 用户与部署

| 目标 | 文档 |
|---|---|
| 快速了解项目 | [根 README](../README.md) |
| 桌面端安装与使用 | [使用教程 guide.md](guide.md) |
| 服务器 / 无桌面运行（CLI、systemd / launchd / Windows 任务） | [无界面模式 headless.md](headless.md) |
| 构建、签名与发布安装包 | [构建与发布 release.md](release.md) |

## SaaS 产品开发者：接入与协议

| 目标 | 文档 |
|---|---|
| 首次接入、选模型、重试和升级 | [SaaS 快速接入指南](saas-quickstart.md) |
| 接入官方 SDK | [Go](../sdk/go/README.md) · [Node.js](../sdk/node/README.md) · [Python](../sdk/python/README.md) · [Java](../sdk/java/README.md) |
| 对比各语言实现差异与成熟度 | [实现与成熟度 implementations.md](implementations.md) |
| 本机联调模拟网关与聊天页 | [mock/README.md](../mock/README.md) |
| 阅读 LMBP 2.0 正式协议规范 | [协议规范 lmbp-spec.md](lmbp-spec.md) |
| 用其他语言自建网关或设备端 | [实现指南 implementers-guide.md](implementers-guide.md) · 契约与测试向量 [spec/](../spec) |
| 了解 2.x 后续演进方向（非规范草案） | [P2 草案 lmbp-2-p2-draft.md](lmbp-2-p2-draft.md) |

## 内部架构

| 目标 | 文档 |
|---|---|
| 扩展本地模型后端、查看 CLI 隔离与 Token 限制 | [本地后端架构 backend-architecture.md](backend-architecture.md) |
| 桌面端 UI 与 Go 内核的 FFI 状态与动作契约 | [桌面端内核契约 desktop-status-contract.md](desktop-status-contract.md) |

## 核心术语

- **方案（Scheme / Adapter）**：本机配置的一个模型来源（服务类型 + 连接信息 + 模型）。
- **连接（Connection / Binding）**：本机与某个 SaaS 网关的一次配对关系，拥有独立设备密钥与模型白名单。
- **设备（Device）**：网关视角下的桌面端身份（`device_id`），每个连接对应一个独立设备身份。
