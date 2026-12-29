package demo

import "github.com/tyro668/avora/internal/i18n"

// Only localize the narration. Sample messages and model answers are fixtures
// used for exact stream, replay and multibyte length checks.
type narration struct {
	started   string
	pairCode  string
	approval  string
	paired    string
	handshake string
	models    string
	stream    string
	resume    string
	flow      string
	calls     string
	image     string
	encrypted string
	plaintext string
	storage   string
	cancel    string
	failed    string
	isolation string
	renewed   string
	atRest    string
	revoked   string
}

func narrationFor(locale string) narration {
	if i18n.Chinese(locale) {
		return narration{
			started:   "① 启动：假本机模型 %s，网关 %s（SQLite+加密），Mock SaaS(acme) %s",
			pairCode:  "② 桌面连接器显示配对码 %s（打开 %s 输入）",
			approval:  "③ alice 在已登录页面输入配对码（链接携带设备公钥指纹 jkt=%s…，SaaS 记录为 E2EE 信任锚）→ %v",
			paired:    "④ 设备换到短期令牌，身份已保存（私钥只在本机）：device_id=%s",
			handshake: "⑤ WebSocket(lmbp) 握手完成：hello 带设备签名 proof、X25519 密钥声明、flow 窗口；协商能力 resume/flow/tools/multimodal/e2ee，并发 4",
			models:    "⑥ alice 可见模型：%s",
			stream:    "⑦ 流式对话：",
			resume:    "⑦a 断线续传：流式输出途中设备 WebSocket 断开 %d 次 → 重连并 resume %d 次；收到 %d 字，与预期逐字一致（无丢失/无重复）：%v",
			flow:      "⑦b 流控背压：客户端暂停读取 → 网关停止 task.ack → 设备发送窗口(1 MiB)耗尽，执行器在第 %d/%d 个分片处阻塞；恢复读取后共收到 %d 个分片",
			calls:     "⑦c tools 往返：模型流式返回 tool_call %s（finish_reason=tool_calls）→ 回传 tool 消息 → %q",
			image:     "⑦d 图片输入：120 KiB data: URI 被网关移入 blob（task.run 签入 size+sha256，随后 2 个 ≤96 KiB 的 blob.chunk）→ 设备重组后交给模型：%q",
			encrypted: "⑦e 端到端加密：SaaS 用已钉住 jkt 校验设备 X25519 密钥声明 → JWE(ECDH-ES+X25519, A256GCM) 封装请求；设备解密执行并逐帧 AES-GCM 封装输出",
			plaintext: "    SaaS 解密得到：%q",
			storage:   "    网关存储（解密静态加密后）与日志中出现明文？存储=%v 日志=%v；网关仅转发密文帧：%v（任务 %s，%d 个事件）",
			cancel:    "⑧ 取消：收到 %d 个分片后浏览器断开 → 网关下发 task.cancel，任务 %s 状态=%s",
			failed:    "⑨ 错误：本机模型崩溃 → %s；不存在的模型 → %s",
			isolation: "⑩ 隔离：同租户的 bob 看到 %d 个模型，尝试吊销 alice 的设备 → HTTP %d",
			renewed:   "⑪ 会话内令牌续期（令牌有效期设为 3 秒演示）：已续期 %d 次，设备仍在线（可见模型 %d 个）",
			atRest:    "⑫ 静态加密：数据库文件中能否找到明文提示词？%v",
			revoked:   "⑬ alice 吊销设备 → 状态 revoked、会话被关闭、设备离线：%v",
		}
	}
	return narration{
		started:   "① Started the local model mock at %s, gateway at %s (encrypted SQLite) and Mock SaaS (acme) at %s",
		pairCode:  "② The desktop shows pairing code %s. Enter it at %s",
		approval:  "③ Alice enters the code after sign-in. The SaaS records the device key fingerprint in the link (jkt=%s…) for E2EE: %v",
		paired:    "④ The device has a short-lived token and saved identity. The private key stays local. device_id=%s",
		handshake: "⑤ Connected via WebSocket (lmbp). The signed hello includes the X25519 key statement and flow window. Negotiated resume/flow/tools/multimodal/e2ee; concurrency: 4",
		models:    "⑥ Models visible to Alice: %s",
		stream:    "⑦ Streamed conversation: ",
		resume:    "⑦a Resume: %d WebSocket drops, %d resumptions, %d characters received. Exact match: %v",
		flow:      "⑦b Backpressure: the client paused, the gateway withheld task.ack and the 1 MiB send window filled. Blocked at chunk %d/%d; received %d after resuming",
		calls:     "⑦c Tools: streamed tool_call %s (finish_reason=tool_calls), sent tool result, received %q",
		image:     "⑦d Image: the gateway converted the 120 KiB data URI to a blob (signed size and SHA-256, two chunks of at most 96 KiB). The device reassembled it for the model: %q",
		encrypted: "⑦e E2EE: the SaaS verified the device X25519 key statement against the pinned jkt and wrapped the request in JWE (ECDH-ES+X25519, A256GCM). The device decrypted it and encrypted each output frame with AES-GCM",
		plaintext: "    Decrypted by SaaS: %q",
		storage:   "    Plaintext in gateway storage (after at-rest decryption): %v. In logs: %v. Only ciphertext forwarded: %v (task %s, %d events)",
		cancel:    "⑧ Cancellation: browser disconnected after %d chunks. The gateway sent task.cancel. Task %s status: %s",
		failed:    "⑨ Errors: local model crash → %s; missing model → %s",
		isolation: "⑩ Isolation: Bob in the same tenant sees %d models. Attempt to revoke Alice's device: HTTP %d",
		renewed:   "⑪ In-session renewal (3-second test token): %d renewals. Device still online, %d models visible",
		atRest:    "⑫ Encryption at rest: plaintext prompt found in database file? %v",
		revoked:   "⑬ Alice revoked the device. Revoked status, session closed and offline: %v",
	}
}
