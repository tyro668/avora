# 各语言实现与成熟度

协议规范见 [lmbp-spec.md](lmbp-spec.md)。下表说明各语言实现与 Go 参考实现的定位和已知差异：

| 语言 | 位置 | 定位与已知差异 |
|---|---|---|
| **Go** | `internal/lmbp`、`avora server`、`sdk/go` | **参考实现**（规范行为以它为准）。`sdk/go` 与 `avora server` 共享同一份 `internal/lmbp/gateway`。 |
| **Node.js** | `sdk/node`（外壳：`mock/node`） | **独立实现**。`Store` 为同步接口、无 `context`；JWKS 返回 `application/json`（Go 为 `application/jwk-set+json`）；超时与 HTTP/WS 栈细节与 Go 不同。 |
| **Python** | `sdk/python`（外壳：`mock/python`） | **独立实现**（纯 ASGI，自建 HTTP/SSE 渲染）。`Store` 为同步 Protocol；WebSocket 依赖 uvicorn / `websockets`；时间配置单位为秒。 |
| **Java** | `sdk/java`（`lmbp-core` + `lmbp-spring-boot-starter`，示例 `examples/spring-boot-demo`）；`mock/java` | **独立实现**（JDK 21、Spring Boot 3.5，引擎从 `mock/java` 抽取重构）。`Store` 同步且由单锁串行调用；Servlet 容器仅在写失败时感知断连，故 SSE 默认每秒保活，非流式断连探测在 Tomcat 上由 `TomcatDisconnectProbe`（Valve）实现；`JdbcStore` 仅验证过单实例 SQLite。`mock/java` 仅供联调，不面向生产。 |
| **Rust** | `mock/rust`、`spec/examples/rust` | **仅模拟网关与协议骨架，不是生产 SDK**。`mock/rust` 仅内存存储、手写最小 HTTP/WS，已通过 conformance 与端到端联调；`spec/examples/rust` 为 JOSE / E2EE / 流控参考骨架。 |

> **一致性测试边界说明**：通过 JSON Schema、测试向量（含 `spec/testvectors/jose.json` 反例）和 `lmbp-conformance`，仅代表在已检测的黑盒检查点上与参考实现一致，**不等同于完全符合规范**（如存储故障恢复、极端并发竞态与资源上限仍可能存在差异）。全量回归见 [`scripts/verify-all.sh`](../scripts/verify-all.sh)（14 步，任意失败或跳过均判失败）。

## 跨实现统一行为（LMBP 2.0）

以下关键行为已在 Go、`sdk/node`、`sdk/python`、`sdk/java` 中保持一致并由 conformance 覆盖：

| 行为 | 规范条款 |
|---|---|
| 在线设备未声明模型返回 `404 MODEL_NOT_FOUND`；设备离线返回 `503 DEVICE_OFFLINE` | §6.6（E1） |
| JSON 响应统一 `Cache-Control: no-store`；JWKS 与 `/.well-known/lmbp` 为 `public, max-age=300` | §6（E2） |
| 流式与非流式请求的调用方断开均在 2 秒内发送 `task.cancel(client_disconnected)`（Java 非 Tomcat 容器除外） | §6.5（E3） |
| 子协议固定 `lmbp`，信封 `v: 2`，`protocol_versions: ["2.0"]`；1.x `hello` 返回 `VERSION_UNSUPPORTED` 后断开 | §7.1、§7.4、§11 |
| `hello` / `models.update` 严格按 Schema 校验，`max_concurrency` 越界直接拒绝不截断 | §7.4 |
| 字符串长度一律按 Unicode 码点计；`X-End-User` 与 `Idempotency-Key` 仅允许可打印 ASCII | §4.1 |
| 未知任务、已结束任务与本地终止后迟到帧的处理状态表 | §8.6 |
| 保留期清理（默认 7 天，负值关闭）：按配置清理已结束任务、事件、幂等记录与过期配对（Go `Options.Retention` / Node 毫秒 / Python 秒 / Java `retentionMillis`） | §14.4（E6） |

## 常用验证命令

```sh
# 1. 启动 Go 参考网关（可选配租户身份，格式见 mock/tenant-profiles.example.json）
avora server -issuer https://<网关公网地址> [-tenant-profiles profiles.json]

# 2. 启动仅 Core 配置的参考网关（profiles: ["core", "openai"]）
avora server -core-only -issuer https://<网关公网地址>

# 3. 黑盒一致性测试（共 138 项，按元数据 profiles 分组；加 -list 查看需求表）
LMBP_TENANT_KEY=<租户Key> go run ./cmd/lmbp-conformance \
  -gateway <url> -tenant <id> [-retention 2s]

# 4. 校验全部 Schema、OpenAPI/AsyncAPI、测试向量与各语言示例骨架
spec/validate.sh
```

> E6（保留期清理）仅在网关以短保留期启动（如 `--retention-seconds 2`）且传入 `-retention` 时执行；`scripts/mock-interop.sh` 默认已按 2 秒保留期启用 E6。

### 发布工作流的管理前提

`desktop-release.yml` 仅允许 `v*` 标签的 push 事件进入 `desktop-signing` 环境触发签名与发布，手动构建、分支及 PR 仅使用无秘密的 `desktop-unsigned` 环境做无正式签名的构建。管理员必须在 GitHub 为 `v*` 开启受限标签规则，并在 `desktop-signing` 环境配置仅允许 `v*` 标签部署与人工审批（工作流不依赖对 tag ruleset 不生效的 `github.ref_protected`），所有证书及公证凭据只放在该环境，不放在组织或仓库层；`desktop-unsigned` 不放秘密。没有平台保护时不得把工作流本身当作唯一信任边界。受保护版本缺少证书会失败，不回退为无签名发布。可用 PyYAML 运行 `python3 scripts/test-release-policy.py` 验证版本解析和基本门禁，这不代替真实 Actions、签名和公证验收。

### 集成边界

* `examples/` 和 `mock/` 只用于本机联调。不要把演示密钥、演示登录、来自客户端的用户名或审批请求直接用于生产授权。生产集成应当在服务端从已验证的身份获取租户和用户，并在审批前核对绑定信息。不要对公网开放样例端口。
* `Last-Event-ID` 仅是 SSE 续传游标。非流式幂等重放始终返回完整响应，不受此请求头影响。接入时请将 `Idempotency-Key` 与原接口、原始请求体字节、租户和用户绑定。见[接入与升级说明](saas-quickstart.md)。
* Go 网关的内存与 SQLite 存储实现了 `store.AtomicApprover`。自定义存储应实现该接口，确保同一事务内校验待审批状态并注册设备；在多进程间共享存储时不能依赖进程内互斥锁。
