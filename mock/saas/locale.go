package saas

import (
	"embed"
	"html/template"
	"net/http"

	"golang.org/x/text/language"
)

//go:embed page.html page.css chat.js
var viewFiles embed.FS

// Parse the template once per language. Never translate device names, model IDs,
// gateway responses or user input; html/template escapes them in context.
type presentation struct {
	page                                    *template.Template
	loginError, gatewayError, approvalError string
}

var phrases = map[string]struct{ zh, en string }{
	"lang":           {"zh-CN", "en"},
	"loginError":     {"用户名或密码错误", "Incorrect username or password"},
	"gatewayError":   {"网关不可达", "Cannot reach the gateway"},
	"chat":           {"本机模型对话", "Local model chat"},
	"signIn":         {"登录 Mock SaaS", "Sign in to Mock SaaS"},
	"username":       {"用户名", "Username"},
	"password":       {"密码", "Password"},
	"login":          {"登录", "Sign in"},
	"authorize":      {"设备授权", "Device authorization"},
	"user":           {"当前用户：", "Signed in as: "},
	"back":           {"返回对话", "Back to chat"},
	"link":           {"连接本机设备", "Connect your device"},
	"codeIntro":      {"在桌面连接器上会显示一个 8 位配对码（如 ", "Avora displays an 8-character pairing code (e.g. "},
	"codeHelp":       {"），请在这里输入并确认。", "). Enter it below and confirm."},
	"approved":       {"已连接设备", "Device connected"},
	"denied":         {"已拒绝设备", "Device denied"},
	"name":           {"（设备自报名称：", " (self-reported device name: "},
	"id":             {"，设备 ID：", ", device ID: "},
	"tenant":         {"（租户 ", " (tenant: "},
	"endParen":       {"）", ")"},
	"allow":          {"确认连接", "Confirm connection"},
	"deny":           {"拒绝", "Deny"},
	"pair":           {"连接新设备", "Connect a device"},
	"logout":         {"退出", "Sign out"},
	"devices":        {"我的设备", "My devices"},
	"loading":        {"加载中…", "Loading…"},
	"paste":          {"桌面连接器里填写服务地址 ", "In Avora, enter the service URL "},
	"start":          {" 即可开始配对。", " to start pairing."},
	"model":          {"模型", "Model"},
	"clear":          {"清空对话", "Clear chat"},
	"placeholder":    {"输入消息，Enter 发送，Shift+Enter 换行", "Enter to send, Shift+Enter for a new line"},
	"example":        {"你好，请介绍一下你自己", "Hello, please introduce yourself."},
	"send":           {"发送", "Send"},
	"stop":           {"停止", "Stop"},
	"me":             {"我", "Me"},
	"assistant":      {"AI 助手", "AI assistant"},
	"unnamed":        {"未命名设备", "Unnamed device"},
	"label":          {"设备自报名称（由设备提供，仅供参考）", "Self-reported device name (unverified)"},
	"empty":          {"还没有设备", "No devices yet"},
	"approvalError":  {"设备授权失败。请检查配对码或重新发起配对。", "Device authorization failed. Check the code or start pairing again."},
	"offline":        {"设备离线，请检查设备连接后重试。", "Device offline. Check the device connection and try again."},
	"sessionExpired": {"登录已失效，请重新登录。", "Session expired. Sign in again."},
	"interrupted":    {"回复中断，请重试。", "Reply interrupted. Try again."},
	"requestFailed":  {"请求失败，请重试。", "Request failed. Try again."},
	"notAllowed":     {"无权访问该设备或模型。", "Access to this device or model was denied."},
	"busy":           {"请求过多，请稍后重试。", "Too many requests. Try again later."},
}

func localized(chinese bool) presentation {
	text := func(key string) string {
		msg, ok := phrases[key]
		if !ok {
			panic("missing translation: " + key)
		}
		if chinese {
			return msg.zh
		}
		return msg.en
	}
	return presentation{
		page:          template.Must(template.New("").Funcs(template.FuncMap{"t": text}).ParseFS(viewFiles, "page.html", "page.css", "chat.js")),
		loginError:    text("loginError"),
		gatewayError:  text("gatewayError"),
		approvalError: text("approvalError"),
	}
}

var (
	zhUI = localized(true)
	enUI = localized(false)
)

// Only propagate a valid, explicit choice. Automatic language selection
// should keep following the browser on subsequent requests.
func languageOverride(r *http.Request) string {
	if v := r.URL.Query().Get("lang"); v == "en" || v == "zh" {
		return v
	}
	return ""
}

func localizedPath(path, lang string) string {
	if lang != "" {
		return path + "?lang=" + lang
	}
	return path
}

func forRequest(r *http.Request) presentation {
	if lang := languageOverride(r); lang != "" {
		if lang == "zh" {
			return zhUI
		}
		return enUI
	}
	header := r.Header.Get("Accept-Language")
	if header == "" {
		return zhUI // legacy clients
	}
	tags, _, _ := language.ParseAcceptLanguage(header)
	for _, tag := range tags {
		base, _ := tag.Base()
		switch base.String() {
		case "zh":
			return zhUI
		case "en":
			return enUI
		}
	}
	return enUI
}
