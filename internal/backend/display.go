package backend

import (
	"fmt"

	"github.com/tyro668/avora/internal/i18n"
)

// Display returns a localized copy. Keep the registry, CLI errors, model
// names, provider IDs and adapter configurations language-independent.
func (d Definition) Display(locale string) Definition {
	if i18n.Chinese(locale) {
		switch d.Type {
		case "codex_app_server":
			d.Label = "ChatGPT 订阅"
		case "grok_build":
			d.Label = "Grok Build（CLI）"
		case "openai_compatible":
			d.Name, d.Label = "OpenAI 兼容", "OpenAI 兼容协议"
		case "anthropic_compatible":
			d.Name, d.Label = "Anthropic 兼容", "Anthropic 兼容协议"
		case "ollama_http":
			d.Label = "Ollama 协议（本地模型）"
		}
	}
	return d
}

// LocalHint is rendered when a local subscriber reads the preview. Never
// forward this text to the SaaS, or display an untrusted provider response.
func (status HTTPFailure) LocalHint(locale string) string {
	if status < 100 || status > 599 {
		return ""
	}
	zh, en := "请检查模型服务与请求配置。", "Check your model service and request settings."
	switch status {
	case 401, 403:
		zh, en = "请检查模型服务的凭据和访问权限。", "Check the model service credentials and permissions."
	case 404:
		zh, en = "请检查服务地址、接口路径和模型名称。", "Check the service URL, API path and model name."
	case 413:
		zh, en = "请缩短输入或减小附件。", "Shorten the input or reduce the attachment size."
	case 429:
		zh, en = "请求受限，请稍后重试或检查可用额度。", "Rate limit reached. Try again later or check your quota."
	case 502, 503, 504:
		zh, en = "模型服务暂不可用，请检查服务状态后重试。", "The model service is unavailable. Check its status and try again."
	}
	if i18n.Chinese(locale) {
		return fmt.Sprintf("HTTP %d · %s", status, zh)
	}
	return fmt.Sprintf("HTTP %d · %s", status, en)
}
