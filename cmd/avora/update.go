package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/tyro668/avora/internal/i18n"
)

var cliVersion, cliBuild, cliCommit string
var standalone string
var updateUnavailable = i18n.Message{ZH: "请使用原安装工具更新；桌面内置命令行请在应用内更新。", EN: "Use the original installer. For a bundled CLI, update from the desktop app."}
var updateBusy = i18n.Message{ZH: "安装正在切换或已有运行实例，请稍后重试。", EN: "Another instance or an installation is in progress. Try again later."}

func runUpdate(args []string) int {
	exe, e := os.Executable()
	name := "avora-updater"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	if e == nil && standalone == "yes" && cliVersion != "" {
		helper := filepath.Join(filepath.Dir(exe), name)
		fi, e := os.Lstat(helper)
		if e == nil && fi.Mode().IsRegular() {
			cmd := exec.Command(helper, args...)
			cmd.Stdin = os.Stdin
			cmd.Stdout = os.Stdout
			cmd.Stderr = os.Stderr
			if err := cmd.Run(); err == nil {
				return 0
			} else if exit, ok := err.(*exec.ExitError); ok {
				return exit.ExitCode()
			}
		}
	}
	if strings.Contains(" "+strings.Join(args, " ")+" ", " --json ") {
		_ = json.NewEncoder(os.Stdout).Encode(map[string]string{"state": "managed_elsewhere", "current": cliVersion})
	} else {
		fmt.Fprintln(os.Stderr, updateUnavailable.Text())
	}
	return 12
}
