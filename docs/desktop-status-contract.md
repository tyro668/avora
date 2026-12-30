# 桌面端内核 ↔ UI 契约（多 SaaS）

Flutter 桌面端通过 FFI（`AVORA_Start(json)` / `AVORA_Call(json)` / `AVORA_Free(ptr)`）调用 Go 内核（`cmd/avora_native`）。所有响应统一为：

- 成功：`{"ok": true, "data": ...}`
- 失败：`{"ok": false, "error": "..."}`

Dart 侧解析实现位于 `desktop/lib/status_contract.dart`（测试：`desktop/test/status_contract_test.dart`）。

## 多连接模型

单台桌面端可同时与多个 SaaS 网关配对。每条配对称为一个 **binding**（本地唯一 `connections[].id`，如 `b_7f3a91`），拥有独立的设备私钥、LMBP WebSocket 会话、模型白名单与并发上限。`device_id` 仅在同一网关内唯一，因此所有连接操作必须通过 `id` 定位。

## `status` 响应结构

```json
{
  "protocol": "lmbp",
  "device_name": "roman-mbp",
  "audit": true,
  "paired": true,
  "running_tasks": 3,
  "max_concurrency": 4,
  "connections_total": 2,
  "connections_online": 1,
  "pairing_state": "idle",
  "pairing_error": "",
  "pair_id": "",
  "connections": [
    {
      "id": "b_7f3a91",
      "saas_name": "Acme Chat",
      "issuer": "https://gw.acme.example",
      "tenant": "acme",
      "device_id": "dev_01HZX8",
      "display_url": "https://chat.acme.example",
      "remote_url": "",
      "server_url": "https://gw.acme.example",
      "state": "online",
      "connected": true,
      "remote_connected": true,
      "gateway_connected": true,
      "discovery": "ok",
      "transport": "wss",
      "e2ee": true,
      "running_tasks": 2,
      "max_concurrency": 2,
      "allow": ["ollama/*", "openai/gpt-4o-mini"],
      "paused": false,
      "last_error": "",
      "paired_at": "2026-10-01T09:12:00Z"
    }
  ]
}
```

> 桌面端只读取 `connections[]`。没有列表时不合成连接，缺少 `allow` 时不推断通配授权。内核输出的顶层镜像字段不作为配对或模型授权的依据。

### 连接状态与告警字段

- **`connections[].state`**：仅由 LMBP 会话状态决定（`discovery` 的 `ok` / `unavailable` / `none` 仅供展示，不影响在线判断）：
  - `online`：会话在线，可承接任务。
  - `connecting`：建连或自动重连中。
  - `disconnected`：用户主动暂停（保留配对）。
  - `revoked`：网关已吊销设备凭据。
  - `error`：本地密钥缺失或绑定损坏（详见 `last_error`，可随时撤销重建）。
  - `unknown`：仅 UI 侧在轮询失败（`stale = true`）时展示。
- **`allow` 规则**：支持 `adapter/model`、`adapter/*`、`*`；空数组表示全部拒绝（新配对默认空，由同意页勾选）。
- **告警与清理字段**：
  - `cleanup_pending[]` / `cleanup_errors[]` / `warning`：已撤销连接未能立即删除的私钥路径（持久化于 `identity.json` 的 `pending_cleanup`，每次启动自动重试）；存在未清理项时顶层展示告警条。
  - `storage_warning` / `adapter_storage_warning`：`identity.json` 或 `adapters.enc` 已校验落盘但目录 `fsync` 失败；若 `adapters.enc` 回读校验失败则回滚旧内容，回滚亦失败时拒绝后续方案变更直至重启。

## FFI 动作一览

| 动作 | 关键参数 | 说明 |
|---|---|---|
| `pair_start` / `pair_prepare` | `remote_url` 或 `link`（`lmbp://pair?v=2&…`） | 校验网关签名元数据，返回 `{pair_id, consent, available_models}`；拒绝同网关同租户重复配对 |
| `pair_approve` | `pair_id`, `allow[]`, `max_concurrency?` | 提交用户同意与模型白名单，返回 `user_code`；失败时保持 `consent` 状态可直接重试 |
| `pair_deny` / `pair_cancel` / `pair_status` | `pair_id`（默认最近一次） | 拒绝、取消或查询配对进度 |
| `connections_list` | — | 返回 `{connections: [...]}` |
| `connection_disconnect` / `connection_connect` | `connection_id` | 暂停或恢复指定连接，保留设备私钥 |
| `connection_revoke`（旧名 `disconnect`） | `connection_id` | 停止会话并删除私钥；返回 `removed: true`，若私钥清理失败同附 `warning` |
| `connection_policy_set` | `connection_id`, `policy: {allow?, max_concurrency?}` | **增量更新（Patch）**：仅修改传入字段；并发调整通过 `models.update` 实时生效无需重连 |
| `backends` / `login_status` | 仅 `backends` 支持 `locale?` | 获取后端描述表与 CLI 登录状态 |
| `list_adapters` / `create_adapter` / `update_adapter` / `delete_adapter` / `test_adapter` | 方案字段 / `id` | 方案增删改查与连接探测 |
| `live_tasks` | `locale?`, `after_seq?`, `wait_ms?`, `offsets?`, `thought_offsets?`, `raw_offsets?` | 非阻塞长轮询当前运行中与近期结束任务的正文、思考和草稿增量（仅内存，不落盘） |
| `usage_stats` / `audit_list` / `audit_purge` | `filter{gateway, saas_name, tenant, connection_id, ...}`, `group_by` | 审计与用量查询；`group_by: ["connection"]` 按 `gateway + tenant + device_id` 聚合 |

`live_tasks` 的三组偏移量按任务 `key` 分别记录 UTF-8 字节数。`thought_started` 表示任务已收到推理信号，首次出现时即使没有文字也会唤醒长轮询。可见的思考内容通过 `thought_delta` 在本机预览。下一轮用 `thought_next_offset` 更新对应任务的 `thought_offsets`，正文的 `offsets` 单独推进。

`connection_phase` 是本机临时状态。Codex 在启动或检查进程时报告 `connecting`，接受本轮任务后报告 `processing`。复用进程连接失败需重建，或当前轮次明确发出 `willRetry` 时，报告 `retrying`。后续推理、正文、草稿或工具增量会清除该标记。重试时保留已收到的内容。连接状态只唤醒界面，不写入审计、不推进内容偏移量，也不计入首个输出增量。

列表和详情共用以下运行阶段，按表中优先级从上到下判断。完成、取消或出错后直接展示最终状态。

| 运行中任务的条件 | 显示阶段 |
|---|---|
| `connection_phase` 为 `connecting` | 连接中 |
| `connection_phase` 为 `retrying` | 连接重试中 |
| `connection_phase` 为 `processing` | 模型处理中 |
| 已有正文、工具调用或结构化草稿 | 生成中 |
| 已收到推理信号或可见思考内容 | 思考中 |
| 无上述信号且距 `started_at` 已满 3 秒 | 模型处理中 |
| 其余情况 | 等待响应 |

`backends` 和 `live_tasks` 可选传入 `locale`（如 `zh-CN`、`en-US`），分别用于后端展示名称和本机 HTTP 错误提示。省略或传空值时兼容旧客户端，使用简体中文；其他非中文语言回退到英文。该字段只在本机按请求使用，不影响模型名、任务原文、授权或发往 SaaS 的消息。

## 并发与公平调度

- 全局并发上限 `max_concurrency`（默认 `4`）由全部活跃连接共享，单个连接另受 `policy.max_concurrency` 约束。
- **公平份额**：`n` 个活跃连接各自保证 `max(1, global / n)` 个槽位，仅在其他连接仍有空闲配额时可借用。
- 运行中任务以 `(connection_id, task_id)` 为复合键，避免多网关 `task_id` 冲突。

## 持久化、迁移与提交顺序

### `identity.json` v2 与 v1 迁移

`identity.json` v2 保存 `data_key`、`journal_key` 与 `bindings[]`（每个绑定指向独立 `bindings/<id>/device_key.enc`）。首次从 v1 升级时自动备份 `identity.json.v1.bak` 与 `device_key.enc.v1.bak`，逐字节校验迁移密钥后写入 v2，并默认保留 `allow: ["*"]`；撤销该迁移绑定时会一并清理 v1 密钥备份。

若迁移绑定对应的密钥文件缺失（`ENOENT`），该连接以 `state: "error"` 保留展示而不阻塞启动；若遇权限或 I/O 错误则中止迁移等待下次重试。

### 先落盘后生效（`durable.Write`）

所有状态变更均先原子写盘，再应用到内存内核：

- **未提交**（重命名前失败）：原文件完好，不应用内存变更，清理新建密钥文件。
- **已提交但目录 `fsync` 失败**：回读确认已生效后设置 `storage_warning`。
- **状态不确定**（回读异常）：不做破坏性删除；后续任何变更前先从磁盘 `reconcile` 对齐内存状态，防止覆盖已落盘变更。

典型动作顺序：
- **配对**：写私钥 → 写 `identity.json` → 启动连接（启动失败则回滚删除绑定）。
- **撤销**：停止接新任务（有运行任务时拒绝）→ 从 `identity.json` 移除绑定并记入 `pending_cleanup` → 停会话待任务结束 → 删密钥文件 → 清除 `pending_cleanup`。
- **暂停 / 策略变更**：写 `identity.json` → 应用到运行时（应用失败则写回旧状态）。
- **任务清理**：远端吊销或内核停止时取消在途任务；瞬时断线保留任务待续传。`models.update` 在单锁下串行发送，防止旧并发覆盖新值。

## 线程模型与方案命名

- **非阻塞轮询**：`status` 与 `list_adapters` 在后台 Isolate 轮询，不阻塞 UI 线程；`test_adapter`、模型探测与 `pair_approve` 网络请求均在内核全局锁外执行。
- **方案名唯一性**：去除首尾空白后大小写不敏感判重，冲突返回 `scheme name already exists`；留空时默认取首个模型名（重名自动加 `_2`、`_3`）。名称仅用于展示（设备通过 `model_names` 通告给网关），`allow` 与推理请求始终使用 `adapter/model` ID。
- **审计标记**：即使任务在执行前已解密，端到端加密任务的审计记录仍标记 `e2ee: true`。

### 审计清理与旧库处理

* `audit_purge` 必须给出正整数 `days`（1–36500）。与 `audit_list` 共用 `filter` 条件，拒绝 `limit`、未知字段、空选择器、重复字段和冲突的连接条件。截止时间和显式时间范围取交集。无对象条件（即便只提供时间范围）必须显式传 `confirm_all:true`；不提供通过 0 天一键清空的接口。90 天自动保留策略不变。
* CLI 示例：`avora audit --saas acme --purge-older-than 720h --json` 返回 `{"removed":N}`。按年龄跨全部对象清理须 `--confirm-all`。`--since` 仅在清理命令明确指定时生效，不能与 `--limit` 一起清理；清理年龄至少 1 秒。先用相同筛选查看数据，备份后再操作。
* 升级前如果目录含 `#`、`?` 或 `%`，旧 SQLite URI 可能指向截断或解码后的其他文件。先停服、只读核实实际库位置，保留原库、WAL、SHM 的一致性备份并核对来源。升级后始终按字面路径打开 `audit.db`；不自动导入、改名或删除归属不明的旧文件。只将经确认只属于本目录的备份恢复到空目录；混用的库须先人工按来源分离。

### 本地密钥清理与迁移备份

`pending_cleanup` 只可指定已撤销的 `bindings/b_…` 子目录、`device_key.enc` 和 `device_key.enc.v1.bak`；目录不能含符号链接，非法条目保留并报告错误。不要将其他文件放到应用的绑定目录。撤销本地绑定不会自动处理系统备份，也不会删除旧版 LocalSubProxy 迁移留下的 `.backup-…` 整目录。管理员应在迁移验收后按本地策略加密归档或清理历史副本；怀疑旧密钥仍有效时，应在 SaaS 端撤销设备，而不是只删本地文件。
