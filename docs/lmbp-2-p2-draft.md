# LMBP 2.x 后续演进方向（P2 非规范草案）

> **非规范声明**：本文仅记录已知缺口与候选设计，不构成 LMBP 2.0 的任何要求。正式规范以 [`lmbp-spec.md`](lmbp-spec.md) 为准。

## 1. 网关签名密钥轮换

- **现状**：§5.1 要求轮换期间 JWKS 同时公布新旧公钥，但设备配对时固定了单一网关公钥（§12），未规定接受新公钥的触发与验证机制。
- **候选方案**：新公钥加入 JWKS 后至少保留一个访问令牌 TTL 再启用签名；设备遇到未知 `kid` 时从同源 `jwks_uri` 重新拉取，并要求新公钥附带旧密钥签发的轮换背书（`typ: lmbp-key-rotation+jwt`，载荷 `{iss, new_jwk, iat, exp}`）；元数据新增 `key_rotation_supported`。
- **待决问题**：旧私钥泄露时的紧急撤销路径（无带外信任渠道时无法区分合法轮换与攻击者替换）。

## 2. 同意与作用域强制执行

- **现状**：§19.2 的 `scope` 仅用于同意页展示，令牌尚未携带作用域声明。
- **候选方案**：访问令牌新增 `scope`（用户同意的子集）；网关据此拦截越权请求（如未授 `lmbp.tools` 时返回 `403 FORBIDDEN`），设备继续做本地二次校验；用户撤销作用域时通过 `models.update.scopes` 同步通知网关。

## 3. 严格模式（Strict Mode）

- **现状**：2.0 仍保留部分前向兼容的「忽略」规则（§4.1 未知成员、§16.5 未列出请求字段）。
- **候选方案**：元数据可选声明 `strict: true`（仅用于测试或高安全部署，不作默认）。开启后：未知成员（`x-` 前缀除外）与 §16.5 原先忽略的请求字段统一返回 `400 BAD_REQUEST`，并强制拒绝重复 JSON 键。

## 4. RFC 化与 IANA 注册

| 注册项 | 目标注册表 | 当前值 |
|---|---|---|
| WebSocket 子协议 | IANA WebSocket Subprotocol Name Registry（RFC 6455） | `lmbp` |
| URI Scheme | IANA URI Schemes（RFC 7595） | `lmbp` |
| Well-Known URI | IANA Well-Known URIs（RFC 8615） | `lmbp` |
| JWS `typ` / 媒体类型 | IANA Media Types | `application/lmbp-task+jws` 等（§5.2） |

后续推进路径：先以英文编写 Internet-Draft（xml2rfc v3）作为权威文本，中文作为非规范译本，保留 §13.2 需求 ID 表作为附录。

## 5. 许可与治理

- **许可规划**：规范正文倾向 CC BY 4.0，Schema 与测试向量倾向 CC0，参考实现沿用仓库许可。
- **变更流程**：规范改动通过 PR 提交，须同步更新 Schema、测试向量、conformance 检查及 §13.2 需求表；破坏性变更递增信封主版本 `v`，子协议名保持 `lmbp`（§11）。
- **维护与决策**：新主版本发布后，前一主版本参考实现至少提供 12 个月安全修复；未来存在多个独立实现方时成立评审组，MUST 级变更须经至少两个独立实现通过 conformance。
