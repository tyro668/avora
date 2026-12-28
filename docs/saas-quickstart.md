# SaaS 快速接入：从登录用户到第一次模型调用

这是给 **SaaS 产品开发者** 的后端接入指南，不是用户操作手册。桌面端用户看[使用教程](guide.md)即可。

目标：让已登录的用户在 SaaS 内调用自己电脑上已配置的模型。**租户密钥只在后端，身份由你现有的登录系统决定。** 不需要在业务代码里处理设备通信。

- **已有 SaaS 后端**：优先选择[Go](../sdk/go/README.md)、[Node.js](../sdk/node/README.md)、[Python](../sdk/python/README.md) 或 [Java](../sdk/java/README.md) 的进程内客户端。每次以当前租户和用户创建或获取客户端，不在不同用户间复用带身份的客户端。
- **已有 OpenAI / Anthropic 客户端**：在服务端配置网关地址、密钥和 `X-End-User`。只允许改 Base URL 和 Key、不能设置请求头的通用客户端不能直接接入。请求体里的 `user`、`metadata` 都不是身份。

### 你的产品应该替用户做什么

- 首次授权由应用引导：提供「连接 Avora」入口和完整的配对链接，确认当前登录者与电脑。引导用户核对应用与设备、允许指定模型并完成一次配对；不要要求用户组装链接、填写租户或排查通信协议。产品接入本身不代表任何用户已授权。
- 日常使用时恢复已有绑定和模型选择。后端在当前用户的可用列表中核对保存的选择；有效就直接调用，暂时离线先等连接恢复，不弹出配对流程。只有没有可用的原选择时，才提示检查授权、配置或重新选择。不要静默换到另一台设备。
- 生产部署要持久化绑定与必要的服务端密钥；测试用的内存网关重启后会丢失绑定。把错误翻译成「请启动 Avora」「请检查模型配置」等可操作提示，把原始错误码和诊断交给开发者处理。

## 最短路径：在现有 Python 后端接入 Avora

已有登录系统和 ASGI 应用？只需做三件事：**显示配对链接，确认用户选中的设备，调用用户选中的模型**。服务端 SDK 负责设备连接；这条路径不需要手写用户头、解析模型 ID 或处理设备消息。已经完成接入的后端可以直接跳到[官方客户端示例](#4-使用已有的官方客户端)。

在仓库根目录用 Python 3.10+ 安装 `python -m pip install -e 'sdk/python[server]'`。在后端配置 `AVORA_ORIGIN`（如 `https://ai.example.com`，无路径）和 `TENANT_API_KEY`（随机生成，至少 32 个字符，不交给浏览器）。以下代码放在同一个后端进程，例如 `bridge.py`：

```python
import os
from lmbp_server import LMBPServer, TenantConfig

tenant = "acme"
avora = LMBPServer(
    tenants=[TenantConfig(tenant, os.environ["TENANT_API_KEY"], {"display_name": "Acme"})],
    issuer=os.environ["AVORA_ORIGIN"],
)
app = avora.asgi()  # 已有应用则用 avora.asgi(existing_app)，把返回值作为 ASGI 入口


def pair_link():
    return avora.pairing.link(tenant)


def preview(user_id, code):
    pending = avora.pairing.lookup(tenant, user_id, code)
    if pending is None:
        raise LookupError("配对码无效或已过期")
    return pending.device_name, pending.jkt


def approve(user_id, code, confirmed_fingerprint):
    if not isinstance(confirmed_fingerprint, str) or not confirmed_fingerprint.strip():
        raise ValueError("请先确认设备指纹")
    return avora.pairing.approve(tenant, user_id, code, jkt=confirmed_fingerprint)


async def choices(user_id):
    return await avora.client(tenant, user_id).models()


async def ask(user_id, selected_id, prompt):
    client = avora.client(tenant, user_id)
    if not any(m["id"] == selected_id for m in await client.models()):
        raise LookupError("请等待设备上线或重新选择模型")
    reply = await client.chat.completions.create(
        model=selected_id, messages=[{"role": "user", "content": prompt}]
    )
    return reply["choices"][0]["message"]["content"]
```

将这些函数接到**已有的登录页面和后端处理函数**，它们不是新增的 HTTP 接口。`user_id` 始终从已验证的会话读取（稳定、1–128 个可打印 ASCII 字符，不含首尾空格），不能取自浏览器提交的表单。按以下顺序验收：

1. 在已登录页面提供 `pair_link()` 返回的完整链接供复制。用户粘贴到 Avora，确认后把配对码填回你的页面。
2. 调用 `preview`，以纯文本显示名称和指纹。服务端将这次预览绑定到当前会话；用户确认后，才用刚才的配对码和指纹调用 `approve`。配对失败就停下，不要自动重试。
3. 批准后 `await choices(user_id)` 为空时，提示等待上线或检查模型配置；短暂退避后再查。有模型后，显示 `display_name`（没有则用友好名称，见第 3 节），保存用户选中项的 `id`，调用 `await ask(user_id, selected_id, "你好")`。看到模型回复即接入成功。换一个未配对的登录用户应看不到这些模型。

本机联调让 `AVORA_ORIGIN` 与监听地址一致，例如 `http://127.0.0.1:8000`，用 `uvicorn bridge:app --host 127.0.0.1 --port 8000 --ws websockets` 启动。示例默认单进程内存存储，重启会丢失绑定；上线前配置持久存储、应用鉴权和 CSRF 防护，退出时依次调用 `avora.close()` 和 `avora.store.close()`。要看从路由到调用的完整应用，可参考 [FastAPI 示例](../examples/fastapi/app.py)，不能照搬它的演示身份校验或跳过设备预览。

**首次接入读到这里即可。** 以下是部署、复用已有客户端及异常恢复时的参考。

## 1. 确定网关地址和用户

独立网关建议使用专用子域名。`issuer` 必填，是对外 HTTPS origin，如 `https://ai.example.com`，不能带 `/v1` 等路径，也不能从请求 `Host` 推断。本机开发可用 HTTP 回环地址。嵌入现有应用时，按相应 SDK 挂载路由，检查 `/.well-known/lmbp`、`/.well-known/jwks.json`、`/healthz`、`/lmbp/v1/*`（含 WebSocket 升级）、`/v1/models`、`/v1/chat/completions` 和 `/v1/messages` 是否冲突。部分中间件会接管整个前缀；如已有同名路由，用独立域名。不要把演示认证或管理接口直接暴露给浏览器。

服务端把会话映射到稳定、不含敏感信息的用户 ID（1–128 个可打印 ASCII 字符，避免首尾空格）。必须覆盖外部传入的身份头，不允许用户自行选择租户、密钥或别人的 ID。租户 HTTP 请求使用 `Authorization: Bearer <租户密钥>` 和 `X-End-User`；Anthropic 官方客户端用 `x-api-key` 替代 Bearer。

## 2. 让用户绑定自己的设备

1. 后端生成本租户的配对链接或二维码，在已登录的页面展示。用户在 Avora 粘贴链接，检查服务身份和授权内容。
2. 用户在 SaaS 输入设备展示的配对码。后端查询待审批记录，将设备名称（设备自报）作为纯文本展示，核对设备指纹。用户确认后再提交批准和核对过的 `jkt`；不认识的设备拒绝。不要记录原始配对码。
3. 批准成功先显示**已绑定，等待上线**。用同一身份查询 `GET /lmbp/v1/tenant/devices` 和 `GET /v1/models`。可短暂退避刷新，例如 1、2、4 秒后各查一次，仍不可用就提示检查桌面端或手动刷新，不要反复审批。

| 观测 | 应用行为 |
|---|---|
| 已绑定，设备 `online=false` | 等待连接，不发推理请求 |
| 已上线，目标模型不在 `data` 内 | 提示检查桌面端模型配置；列表为空是合法结果 |
| 用户选择的 `id` 已出现在其列表内 | 可尝试调用；上线状态和剩余容量仍可能变化 |

## 3. 保存选中的调用 ID，而不是拼模型名

`GET /v1/models` 默认返回 OpenAI 列表。优先展示 `display_name`，缺失时可用来源模型名 `lmbp.model_id`，均缺失则使用应用内可区分的名称。设备、方案和模型的显示名按不可信纯文本处理；不要让用户辨认或输入路由 ID。**调用时把 `id` 整串原样传回**。即使有多个 `/`，也不要解析、拼接或把展示名当成调用 ID。裸名只在恰好一台在线设备匹配时可用；多台同名返回 400，不会随机选择。重配或模型变更后重新列出并让用户选择，不自动换设备。

带非空 `anthropic-version` 的列表是 Anthropic 格式，空列表时 `first_id`、`last_id` 为 `null`；它不提供 OpenAI 列表的能力数组。要按能力筛选，用不带该头的列表。`capabilities` 中有 `params` 时，只能使用列明的 `temperature`、`top_p`、`stop`、`max_tokens`。没有 `params` 不表示全部支持，最终由设备校验。

## 4. 使用已有的官方客户端

下面是服务端 Python 示例（安装 `openai` 和 `anthropic`）；`user_id` 取自已验证的会话，`selected_id` 取自用户刚才选择的列表项。两种接口择一使用。OpenAI 的 Base URL 包含 `/v1`，Anthropic 的不含。

```python
import os
from openai import OpenAI
from anthropic import Anthropic


def ask_official(user_id, selected_id, prompt, *, messages_api=False):
    origin = os.environ["AVORA_ORIGIN"]
    auth = dict(api_key=os.environ["TENANT_API_KEY"], default_headers={"X-End-User": user_id},
                max_retries=0)  # 没有幂等键的调用不要自动重跑
    with OpenAI(base_url=origin + "/v1", **auth) as chat:
        selected = next((m for m in chat.models.list().data if m.id == selected_id), None)
        if selected is None:
            raise LookupError("请等待设备上线或重新选择模型")
        messages = [{"role": "user", "content": prompt}]
        if not messages_api:
            return chat.chat.completions.create(model=selected.id, messages=messages)
        caps = getattr(selected, "capabilities", None) or []
        if "params" in caps and "max_tokens" not in caps:
            raise ValueError("此模型不支持 Messages 必需的 max_tokens，请重新选择")
        with Anthropic(base_url=origin, **auth) as client:
            return client.messages.create(model=selected.id, messages=messages, max_tokens=512)
```

先用一条短消息确认接入。HTTP 纯文本体建议不超过 1 MiB，但**编码、签名后的单条任务帧还必须不超过 256 KiB**。按 UTF-8 字节数而非汉字个数估算，编码本身约占原始负载的 4/3，另有 JSON 转义、工具定义、历史消息、签名等开销。约 192 KiB 只是无开销理论上界，不是保证值。参考网关的简单文本样例中 100 KiB 成功、200 KiB 已返回 413；长上下文应先裁剪或摘要。

## 5. 错误、幂等与断流

先判断 HTTP 状态和内容类型，不按报错文案分支。Chat 和模型列表读 `error.code` / `error.param`，Messages 读 `error.lmbp_code` / `error.lmbp_param`；租户管理接口（含 GET events 流开始前）读 `application/problem+json` 的顶层 `code` / `detail`。参数名是可选的。已开始的流中仍可能出现错误事件。

| 状态或错误 | 处理 |
|---|---|
| 400 `BAD_REQUEST` / `CAPABILITY_UNSUPPORTED` | 核对用户头、所选 ID、参数和能力。不要静默移除业务必需的限制 |
| 401 | 服务端核对租户和密钥，不向浏览器下发密钥 |
| 404 `MODEL_NOT_FOUND` / 503 `DEVICE_OFFLINE` | 刷新当前用户的模型列表 / 等待设备重新上线 |
| 413 `PAYLOAD_TOO_LARGE` | 缩小请求，原样重试没有用 |
| 422 `IDEMPOTENCY_KEY_REUSED` | 停止自动重试，核对原接口与原始字节，不自动换新键 |
| 429 | 遵循 `Retry-After`（如有），限制重试次数 |
| 5xx、连接中断、超时、`OUTCOME_UNKNOWN` | 不能只凭状态判断是否已执行。保留返回的 `X-Task-Id`（如有）；有原键时按下文查回结果，无原键时先核实结果，勿自动重跑 |

- 在**第一次 POST** 前，为每次逻辑调用生成独立的 `Idempotency-Key`（1–255 个可打印 ASCII 字符，建议 UUID）。按租户和用户保存原路径、原始 JSON 字节、键、响应 `X-Task-Id` 及已处理的事件游标。敏感内容按最短必要时间受保护地保存，不写普通日志。
- 优先向**相同 POST 路径**发送**相同字节**和**原键**。不要重新序列化、换接口、改 `stream`、增删字段、调整空格或把 `1` 改成 `1.0`。SDK 不能保证序列化稳定时，在 HTTP 层保留原始字节。非流式重试返回完整响应，不使用游标。幂等仅在记录保留期内有效；到期清理后同键可能重新执行。
- 流式请求在重发时附 `Last-Event-ID`，值为已完整处理的最后一组事件 ID（十进制）；只提交处理完成的组。Chat 以 `[DONE]`、Messages 以 `message_stop` 为正常结束；错误事件是失败，未收到终止信号就断开是截断。带键断流的参考宽限期为 30 秒，应尽快重接，不保证超时后任务仍在运行。
- `GET /lmbp/v1/tenant/tasks/{task}/events` **始终返回 Chat SSE**，即使原任务来自 Messages。保留 Anthropic 解析器请重发原 Messages POST。不要把 GET 当成格式无关的续传接口。

## 升级现有应用

这次修订保持 LMBP 2.0，未引入新的认证、接口或设备消息，但收紧了下列行为：

1. 多设备同名时不再取第一台。改为选择列表中的完整 `id`。
2. `response_format=json_object`、`seed`、并行工具控制、启用 `thinking`、`top_k` 等未实现的输出控制不再假成功。Chat 的两个 token 上限必须一致；Messages 的 `max_tokens` 不再被剥离。辅助字段和未知扩展仍可忽略。完整清单见[参数规则 §16.5](lmbp-spec.md#165-忽略与拒绝字段汇总)。
3. 旧版 Messages 保存的可能是转换后请求摘要，新版按原接口和原始字节比对。升级前排空在途请求，保留旧请求的路由和结果，避免同一任务在新旧实例间切换。旧键可能返回 422，先核实执行结果，不要换键盲重试。Chat 的原字节摘要保持不变。

想验证本机接入，见[模拟环境](../mock/README.md)；自动生成客户端请使用 [OpenAPI](../spec/openapi.yaml)；实现网关才需要[完整协议](lmbp-spec.md)。
