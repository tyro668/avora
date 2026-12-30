package main

import (
	"bufio"
	"fmt"
	"os"
	"strings"

	"github.com/tyro668/avora/internal/i18n"
)

var messages = map[string]i18n.Message{
	"usage":                 {ZH: "用法：avora update [check|download|status|install-user] [--json] [--when-idle] [--restart-service] [--yes --to 版本]", EN: "Usage: avora update [check|download|status|install-user] [--json] [--when-idle] [--restart-service] [--yes --to VERSION]"},
	"available":             {ZH: "发现新版本", EN: "Update available"},
	"up_to_date":            {ZH: "当前没有可用更新", EN: "No update available"},
	"status":                {ZH: "本机版本与最近更新状态", EN: "Local version and last update status"},
	"installed":             {ZH: "已创建用户安装。请将用户安装的 bin 目录加入 PATH。", EN: "User installation created. Ensure the user bin directory is on PATH."},
	"downloaded":            {ZH: "已下载并验证，尚未安装", EN: "Downloaded and verified, not installed"},
	"updated":               {ZH: "更新完成，新版自检通过", EN: "Updated; local health check passed"},
	"not_configured":        {ZH: "此构建未配置受信更新源，不会安装。", EN: "No trusted update channel configured for this build. Nothing installed."},
	"managed_elsewhere":     {ZH: "请使用原安装工具更新；受管用户安装需要独立 CLI 和更新助手。", EN: "Use the original installer. A managed user install needs the standalone CLI and its updater."},
	"untrusted":             {ZH: "更新源或文件未通过验证，已阻止安装。", EN: "Update metadata or files failed verification. Installation blocked."},
	"revoked":               {ZH: "更新已撤回或目标发生变化，请重新检查。", EN: "The update was withdrawn or changed. Check again."},
	"busy":                  {ZH: "有任务、结果确认或其他实例尚未结束，已延期。", EN: "Work, delivery, or another instance is pending. Update deferred."},
	"confirmation_required": {ZH: "需要确认版本和服务范围。非交互安装请指定 --yes --to 版本；重启服务还需 --restart-service。", EN: "Confirm target and scope. Non-interactive installation requires --yes --to VERSION; restarting a service also requires --restart-service."},
	"cancelled":             {ZH: "已取消更新", EN: "Update cancelled"},
	"offline":               {ZH: "暂时无法连接更新源", EN: "Update source unreachable"},
	"io_error":              {ZH: "无法暂存更新，请检查权限和可用空间。", EN: "Cannot stage update; check permissions and free space."},
	"repair_required":       {ZH: "安装状态不确定，请检查当前版本及服务状态后修复。", EN: "Installation state uncertain; check version and service before repairing."},
	"recovered":             {ZH: "新版自检失败，已恢复原版本。", EN: "New version failed verification. Previous version restored."},
	"confirm":               {ZH: "确认安装以上版本？[y/N] ", EN: "Install this version? [y/N] "},
	"service":               {ZH: "确认安装并在任务结束后重启 avora.service？[y/N] ", EN: "Install and restart avora.service after work finishes? [y/N] "},
}

func label(s string) string {
	if v, ok := messages[s]; ok {
		return v.Text()
	}
	return messages["repair_required"].Text()
}
func authorize(o options, c *candidate) string {
	if o.to != "" && o.to != c.Version {
		return string(revoked)
	}
	if o.yes && o.to == c.Version {
		return ""
	}
	st, e := os.Stdin.Stat()
	if o.machine || o.yes || e != nil || st.Mode()&os.ModeCharDevice == 0 {
		return "confirmation_required"
	}
	describe(c)
	prompt := "confirm"
	if o.service {
		prompt = "service"
	}
	fmt.Print(label(prompt))
	answer, e := bufio.NewReader(os.Stdin).ReadString('\n')
	if e != nil || !strings.EqualFold(strings.TrimSpace(answer), "y") {
		return "cancelled"
	}
	return ""
}
