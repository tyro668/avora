package main

import (
	"strings"

	"github.com/tyro668/avora/internal/i18n"
)

// These keys are protocol identifiers or audit dimensions. Keep unknown keys
// intact. Only the human-readable tabular output passes through these maps.
var columns = map[string]string{
	"connection": "连接", "status": "状态", "adapter": "方案", "model": "模型",
	"gateway": "网关", "saas": "SaaS", "day": "日期", "hour": "小时",
}
var states = map[string]string{
	"online": "在线", "offline": "离线", "paused": "已暂停", "connecting": "连接中",
	"error": "错误", "revoked": "已撤销", "unknown": "未知", "ready": "就绪",
	"healthy": "正常", "unhealthy": "异常", "pending": "等待中", "consent": "等待授权",
	"approving": "正在批准", "failed": "失败", "denied": "已拒绝", "cancelled": "已取消",
	"idle": "空闲", "ok": "正常", "authenticated": "已认证", "not_required": "无需认证",
}

func columnLabel(key string) string {
	if label, ok := columns[key]; ok {
		return i18n.Message{ZH: label, EN: strings.ToUpper(key)}.Text()
	}
	return strings.ToUpper(key)
}
func stateLabel(key string) string {
	if label, ok := states[key]; ok {
		return i18n.Message{ZH: label, EN: key}.Text()
	}
	return key
}

// Keep the kernel and JSON contract locale-neutral. Localize only recognized
// application errors here, not arbitrary device, model or filesystem output.
var kernelDiagnostics = []i18n.Message{
	{EN: `"avora serve" is not running for this data directory`, ZH: "此数据目录尚未启动 avora serve"},
	{EN: "data directory in use", ZH: "数据目录正被占用"},
	{EN: "scheme name already exists", ZH: "方案名称已存在"},
	{EN: "local kernel not running", ZH: "本机内核未运行"},
	{EN: "some private key files of removed connections could not be deleted yet", ZH: "部分已撤销连接的密钥文件未能删除，将在启动时重试。请检查数据目录权限。"},
	{EN: "reasoning effort ", ZH: "此方案不支持该推理强度，请用 avora scheme add -h 查看 --reasoning-effort 可选值。"},
}

func diagnostic(raw string) string {
	if !i18n.Chinese(i18n.EnvironmentLocale()) {
		return raw
	}
	for _, message := range kernelDiagnostics {
		if strings.HasPrefix(raw, message.EN) {
			return message.Text()
		}
	}
	return stateLabel(raw)
}
