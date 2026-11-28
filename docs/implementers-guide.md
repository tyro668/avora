# LMBP 2.0 实现指南

本指南面向需要用自有语言实现 LMBP **网关**（或设备端）的工程团队，聚焦实现步骤、库选型与跨语言常见陷阱。正式规范以 [`docs/lmbp-spec.md`](lmbp-spec.md) 为准。

## 1. 核心配套资源

| 资源 | 用途 |
|---|---|
| `spec/schemas/*.json` | JSON Schema 2020-12，直接用于帧与载荷校验 |
| `spec/openapi.yaml` / `spec/asyncapi.yaml` | HTTP 与 WebSocket 机器可读契约 |
| `spec/testvectors/{vectors,jose,params}.json` | 固定密钥、确定性签名、JOSE 反例与参数边界向量 |
| `spec/examples/{python,node,rust}` | 已通过全部测试向量（含 `jose.json` 正反例）的最小参考骨架 |
| `cmd/lmbp-conformance` | 网关黑盒一致性测试（共 138 项，按 7 个 profile 统计；`-list` 输出需求表） |
| `spec/validate.sh` | 一键校验全部契约、向量与参考骨架 |

> Go 为参考实现（`internal/lmbp`）；Python / Node.js / Rust 代码片段均提取自已运行通过的骨架；Java 已有现成 SDK [`sdk/java`](../sdk/java/README.md)（JDK 21），下文 Java 片段仅为未编译示意。

## 2. 推荐库选型

| 能力 | Go | Node.js | Python | Rust | Java |
|---|---|---|---|---|---|
| HTTP | `net/http` | Fastify / Express / `node:http` | FastAPI / Starlette | `axum` | Spring Boot / Quarkus |
| WebSocket（需支持子协议 `lmbp`） | `gorilla/websocket`、`coder/websocket` | `ws`（`handleProtocols`） | `websockets` / Starlette | `axum::extract::ws` / `tokio-tungstenite` | Jakarta WS / Spring WS / Netty |
| Ed25519 | `crypto/ed25519` | `node:crypto` | `cryptography` | `ed25519-dalek`（`verify_strict`） | JDK 15+ `Signature("Ed25519")` |
| JWS / JWT（EdDSA） | 手写 / `go-jose` v4 / `jwx` v2 | `jose`（panva）或手写 | `joserfc` / `PyJWT[crypto]` | 手写 / `josekit` / `jsonwebtoken` 9 | Nimbus JOSE+JWT / jose4j |
| JSON Schema 2020-12 | `santhosh-tekuri/jsonschema` v6 | `ajv/dist/2020` | `jsonschema` + `referencing` | `jsonschema` | `networknt/json-schema-validator` |
| SSE | `http.Flusher` | `res.write` + `drain` | `StreamingResponse` | `axum::response::sse::Sse` | `SseEmitter` / WebFlux |
| X25519 + AES-256-GCM（E2EE） | `crypto/ecdh` + `crypto/cipher` | `node:crypto` | `cryptography` | `x25519-dalek` + `aes-gcm` | JDK 11+ `KeyAgreement("X25519")` + `Cipher` |

**避免使用**：`python-jose`（已停维）、任何自动信任 JWT 头中 `alg` 的验证接口、以及容错吞掉非法字符的 base64url 解码器。

## 3. 跨语言高频陷阱

1. **先验签原始字节，再解析 JSON**：不同语言对 `<`、`>`、中文、浮点数与键顺序的序列化均不一致；`vectors.json` 中的 `task_run` 专门包含中文、emoji 与 `</script>` 用于检测。安全场景应拒绝重复 JSON 键、非整数数字（`1.0`、`NaN`）与孤立 UTF-16 代理项；Go 的 `encoding/json` 默认大小写不敏感匹配字段名，必要时先解为 `map`。
2. **严格无填充 base64url**：编码禁用 `=`；Node / Python / Java 默认解码器过于宽松，解码前须校验 `^[A-Za-z0-9_-]*$` 且 `len % 4 != 1`。
3. **固定 `alg: "EdDSA"` 与受保护头白名单**：头中仅允许 `alg`、`typ`、`kid`，拒绝 `crit` / `b64` / `jwk` 等任意多余字段；RFC 7638 指纹直接按字典序拼接 `{"crv":"Ed25519","kty":"OKP","x":"..."}`（无空白）后求 SHA-256。
4. **时钟偏差与 `jti` 去重**：访问令牌容忍 ±30s、证明 JWT 容忍 ±60s，主机须开启 NTP；`jti` 去重保留 ≥ 3 分钟，多实例部署须存入共享存储（如 Redis `SET NX EX 180`）。
5. **单写者、背压与断连取消**：每条 WS 连接只允许单一写协程/写锁；禁止无限缓冲慢消费者；HTTP 客户端断开（含**非流式**请求）必须立即下发 `task.cancel`（Servlet 容器需靠定时 SSE 注释或容器 Probe 探测断连）。
6. **长度与 HTTP 头**：字符串长度一律按 **Unicode 码点**计数（如 Node 用 `[...s].length`、Java 用 `codePointCount`，切勿用 UTF-16 `.length`）；`X-End-User` 与 `Idempotency-Key` 仅接受可打印 ASCII（`0x20–0x7E`）。
7. **反向代理配置**：Nginx 需透传 `Upgrade` / `Connection` / `Sec-WebSocket-Protocol`、设 `proxy_read_timeout 75s`，并为 SSE 关闭缓冲（`proxy_buffering off` / `X-Accel-Buffering: no`）。

## 4. 最小网关实现清单

1. **建表**：`tenants`、`device_auth`（存 `device_code` 哈希）、`devices`、`tasks`（及幂等与事件表）。
2. **网关身份**：显式配置公网 `issuer`（绝不从请求 `Host` 推导），加载 32 字节 Ed25519 种子，暴露 `GET /.well-known/jwks.json` 与 `GET /.well-known/lmbp[?tenant=]`（含 `signed_metadata`）。
3. **`POST /lmbp/v1/device/authorize`**：校验租户、32 字节公钥、`device_name` 码点长度及禁用控制字符；限流后生成 `device_code`（仅存哈希）与 `user_code`，响应加 `Cache-Control: no-store`。
4. **`POST /lmbp/v1/tenant/devices/approvals`**：鉴权租户 Key 与 `X-End-User`，原子确认配对码（绑定 `jkt` 如提供），按终端用户限流失败次数。
5. **`POST /lmbp/v1/token`**：`device_code` 模式必须**先验证明再判断状态**并一次性消费；`jwt-bearer` 模式校验断言与 `jti` 去重；签发带 `cnf.jkt`、`iss`、`aud` 的 `at+jwt`。
6. **`GET /lmbp/v1/connect`**：拒绝带 `Origin` 请求；要求子协议 `lmbp`（无版本号）；验令牌与 `cnf.jkt` 后升级；15s 内收 `hello`，按 `v == 2` → `hello.json`（不截断越界 `max_concurrency`）→ 证明（`ath` 绑定当前令牌）→ 扩展语义顺序校验；回 `welcome` 并关闭同设备旧会话。
7. **读循环**：按序校验 `task.delta` / `task.done` / `task.error` 并落盘后再发 `task.ack`；处理 `session.token`、`models.update`（非法整帧拒收不断连）、`ping`；未知/迟到帧严格按规范 §8.6 状态表处理；定时发 WS ping 并检查令牌过期宽限（30s）。
8. **`POST /v1/chat/completions`（及 `/v1/messages`）**：鉴权、参数校验、路由、并发准入，签名下发 `{v: 2, type: "task.run", task_id, seq: 1, jws}`，将增量转为 SSE；客户端断连或超时发 `task.cancel`。
9. **吊销**：`POST /lmbp/v1/tenant/devices/{device}/revoke` 置 `revoked` 并立即关闭在线会话，在途任务以 `502 OUTCOME_UNKNOWN` 结束。
10. **验证**：先过 `spec/validate.sh`，再执行 `lmbp-conformance` 直到 138 项全部通过（E6 需配合 `-retention`）。

## 5. 各语言核心代码参考

以下每段覆盖四项核心逻辑：**验证 `hello`**、**签发访问令牌**、**签名 `task.run`**、**输出 SSE 块**。

### Python（已验证：`spec/examples/python/lmbp.py`）

```python
def verify_hello(gw_pub, device_pub_of, frame, access_token, aud="https://gw.example.com/tenants/acme", now=None):
    claims = verify_access_token(gw_pub, access_token, aud, now)
    dev_pub = device_pub_of(claims["sub"])
    if claims.get("cnf", {}).get("jkt") != thumbprint(dev_pub):
        raise LmbpError("token not bound to this device key")
    if frame.get("v") != 2 or frame.get("type") != "hello" or frame["data"].get("device_id") != claims["sub"]:
        raise LmbpError("bad hello")
    verify_proof(dev_pub, frame["data"]["proof"], claims["sub"], "lmbp:hello", access_token, now)
    return claims  # 调用方需对 proof 的 jti 去重

def issue_access_token(gw_key, kid, device_id, tenant, device_pub, ttl=900, now=None, jti=None):
    now = int(time.time()) if now is None else now
    claims = {"iss": issuer, "sub": device_id, "aud": f"{issuer}/tenants/{tenant}", "tenant": tenant,
              "iat": now, "exp": now + ttl, "jti": jti or "jti_" + secrets.token_hex(16),
              "cnf": {"jkt": thumbprint(device_pub)}}
    return sign_jws(gw_key, "at+jwt", json_bytes(claims), kid)

def sign_task_run(gw_key, kid, payload):
    return {"v": 2, "type": "task.run", "task_id": payload["task_id"], "seq": 1,
            "jws": sign_jws(gw_key, "lmbp-task+jws", json_bytes(payload), kid)}

def sse_chunk(task_id, model, created, text=None, finish=None):
    delta = {"content": text} if text is not None else {}
    obj = {"id": "chatcmpl-" + task_id, "object": "chat.completion.chunk", "created": created,
           "model": model, "choices": [{"index": 0, "delta": delta, "finish_reason": finish}]}
    return b"data: " + json_bytes(obj) + b"\n\n"
```

### Node.js（已验证：`spec/examples/node/lmbp.mjs`）

```js
export function verifyHello(gwPub, devicePubOf, frame, accessToken, { aud = 'https://gw.example.com/tenants/acme', now } = {}) {
  const claims = verifyAccessToken(gwPub, accessToken, aud, now);
  const devPub = devicePubOf(claims.sub);
  if (claims.cnf?.jkt !== thumbprint(devPub)) throw new Error('token not bound to device key');
  if (frame.v !== 2 || frame.type !== 'hello' || frame.data?.device_id !== claims.sub) throw new Error('bad hello');
  verifyProof(devPub, frame.data.proof, { iss: claims.sub, aud: 'lmbp:hello', credential: accessToken }, now);
  return claims;
}
export function issueAccessToken(gwKey, kid, { deviceId, tenant, devicePub, ttl = 900, now = Math.floor(Date.now() / 1000), jti }) {
  const claims = { iss: issuer, sub: deviceId, aud: `${issuer}/tenants/${tenant}`, tenant, iat: now, exp: now + ttl,
    jti: jti ?? `jti_${randomBytes(16).toString('hex')}`, cnf: { jkt: thumbprint(devicePub) } };
  return signJws(gwKey, 'at+jwt', jsonBytes(claims), kid);
}
export const signTaskRun = (gwKey, kid, payload) =>
  ({ v: 2, type: 'task.run', task_id: payload.task_id, seq: 1, jws: signJws(gwKey, 'lmbp-task+jws', jsonBytes(payload), kid) });
export async function writeSseChunk(res, { taskId, model, created, text, finish = null }) {
  const obj = { id: `chatcmpl-${taskId}`, object: 'chat.completion.chunk', created, model,
    choices: [{ index: 0, delta: text === undefined ? {} : { content: text }, finish_reason: finish }] };
  if (!res.write(`data: ${JSON.stringify(obj)}\n\n`)) await new Promise((r) => res.once('drain', r));
}
```

### Go（参考实现：`internal/lmbp`、`internal/lmbp/gateway`）

```go
claims, err := lmbp.VerifyJWT(g.pub, tok, lmbp.TypAccessToken, Audience, time.Now())
// 查设备并确认 status == active、claims.Cnf["jkt"] == lmbp.Thumbprint(dev.PublicKey)
pc, err := lmbp.VerifyProof(dev.PublicKey, hello.Proof, dev.ID, lmbp.ProofHello, tok, time.Now())
if err != nil || !g.useJTI(pc.Jti, time.Now().Add(3*time.Minute)) { /* 返回 error UNAUTHENTICATED 并断开 */ }

at := lmbp.SignJWT(signingKey, lmbp.TypAccessToken, kid, lmbp.Claims{
	Iss: Issuer, Sub: d.ID, Aud: Audience, Tenant: d.TenantID,
	Iat: now.Unix(), Exp: now.Add(ttl).Unix(), Jti: lmbp.RandomID("jti_"),
	Cnf: map[string]string{"jkt": lmbp.Thumbprint(d.PublicKey)},
})
jws := lmbp.SignTaskRun(signingKey, kid, lmbp.TaskRun{
	TaskID: id, Iat: now, Exp: now + 60, Nonce: lmbp.RandomID("n_"), DeviceID: dev, Model: m, Messages: msgs,
})
s.send(lmbp.Envelope{V: 2, Type: lmbp.TypeTaskRun, TaskID: id, Seq: 1, JWS: jws})
```

### Rust（已验证：`spec/examples/rust/src/lib.rs`）

```rust
pub fn verify_hello(gw: &[u8], device_pub_of: impl Fn(&str) -> Vec<u8>, frame: &Value, token: &str, now: i64) -> Result<Value> {
    let c = verify_access_token(gw, token, &format!("{ISSUER}/tenants/acme"), now)?;
    let sub = c["sub"].as_str().ok_or("sub")?.to_string();
    let dev = device_pub_of(&sub);
    if c["cnf"]["jkt"] != thumbprint(&dev).as_str() { return Err("token not bound to device key".into()); }
    if frame["v"] != 2 || frame["type"] != "hello" || frame["data"]["device_id"] != sub.as_str() { return Err("bad hello".into()); }
    verify_proof(&dev, frame["data"]["proof"].as_str().ok_or("proof")?, &sub, "lmbp:hello", token, now)?;
    Ok(c)
}
pub fn sign_task_run(gw: &SigningKey, kid: &str, payload: &Value) -> Value {
    json!({"v":2,"type":"task.run","task_id":payload["task_id"],"seq":1,"jws":sign_jws(gw, TYP_TASK, payload.to_string().as_bytes(), Some(kid))})
}
```

### Java（示意；生产可直接参考 `sdk/java`）

- 私钥加载：32 字节种子前拼接 PKCS#8 DER 头 `302e020100300506032b657004220420`；公钥拼接 X.509 头 `302a300506032b6570032100`。
- Jackson 开启 `StreamReadFeature.STRICT_DUPLICATE_DETECTION`，严格校验 `alg == "EdDSA"`、`typ` 与无多余头字段。
- Spring WebSocket 在 `HandshakeInterceptor` 校验令牌与 `Origin`，在 `DefaultHandshakeHandler` 调用 `setSupportedProtocols("lmbp")`。

## 6. 扩展协议实现要点（§14–§19）

- **E2EE（`ECDH-ES` + `A256GCM`）**：固定算法并拒绝 `zip` / `ECDH-ES+A*KW`；JWE 的 AAD 是受保护头的 ASCII base64url 字符串；每个请求独立随机 `response_key`（防止 GCM nonce 复用）；先分配 `seq` 再加密，重传发送原密文字节。参考骨架见 `spec/examples/{python,node,rust}` 中的 `ext` 文件。
- **断线续传与流控**：字节窗口按编码后整条 WS 文本消息长度计；重连后必须先重传未确认帧，再发新帧；网关按最慢订阅者位置发送 `task.ack`，避免内存膨胀。
- **tools 增量**：`arguments` 为分片字符串，非流式需按 `index`（0–127）拼接；Ollama 侧为对象需序列化。
- **网关身份绑定与配对同意**：`issuer` 按 §18.1 规范化（去尾 `/`、小写、去默认 `:443`）；设备先校验同源 `/.well-known/lmbp?tenant=` 的 `signed_metadata` 与 JWKS 后才展示同意页；用户同意后再调用授权接口，并持久化 `issuer` 与 `audience` 对后续每个令牌做强校验。

## 7. 设备端最小清单

1. 生成并安全保存 Ed25519 私钥（系统密钥库或加密存储）。
2. 解析 `lmbp://pair?v=2&…` 或 `/.well-known/avora`，校验签名元数据，经用户明确同意后执行 RFC 8628 配对（每次轮询用新证明）。
3. 通过 `jwt-bearer` 换取令牌，建立 WSS（子协议 `lmbp`）并发送 `hello`。
4. 收到 `task.run` 后严格校验 JWS、`task_id`、`device_id`、`exp`、`nonce`、本机白名单与并发上限，按序回报 `seq = 1, 2, ...`。
5. 令牌到期前通过 `session.token` 无缝续期；断线后指数退避重连，收到 `invalid_grant` 立即停止并提示重新配对。

Go 设备端参考实现见 `internal/lmbp/client`。
