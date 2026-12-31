# 无界面模式（Headless CLI）

`avora` 命令行可脱离桌面界面独立运行，与桌面端共享**同一个内核**、数据格式和全部能力（多 SaaS 连接、6 类模型方案、模型授权、撤销、用量与审计），支持 Linux / macOS / Windows（amd64 / arm64）。

- **下载**：在 [Releases](https://github.com/tyro668/avora/releases) 下载 `avora-cli-<版本>-<系统>-<架构>.tar.gz`（Windows 为 `.zip`）。
- **源码构建**：`go build ./cmd/avora`（当前平台）或 `./scripts/build-cli.sh`（一次构建 6 个平台）。

## 用户级安装与在线更新

只适用于同时带 `avora` 与 `avora-updater` 的独立发行包。普通源码构建不启用在线更新，桌面内置 CLI 跟随桌面升级。已有的系统安装、容器、包管理器安装请继续用原工具，不会被接管。请先核对发行来源与完整性，使用普通用户在解压目录执行一次 `./avora update install-user`（Windows：`.\avora.exe update install-user`）。已有入口不会被覆盖。

将 Linux/macOS 的 `~/.local/bin` 或 Windows 的 `%LOCALAPPDATA%\AvoraCLI\bin` 放在 PATH 前面；用 `command -v avora` 或 `where.exe avora` 核对入口。程序与用户配置分开存放。示例：

```sh
avora update status --json       # 本地状态；disk 是受管版本，running 仅在识别运行中用户服务时出现
avora update check --json        # 仅查询可用版本
avora update download            # 验证并缓存，不激活
avora update                     # 显示版本并要求确认
avora update --when-idle --restart-service  # 确认后，等待并允许重启匹配的 Linux 用户服务
```

非交互安装必须同时提供 `--yes --to <完整目标版本>`，涉及用户服务另加 `--restart-service`。`--json` 不代表同意安装。0 表示该命令成功（`downloaded` 不代表已安装）；10 需要确认或已取消，11 正忙，12 不受管或未配置信任源，13 校验失败或撤回，14 网络或存储问题，15 恢复旧版或需要修复。`not_configured` 时不会联网找替代更新源。若 `last` 报告 `repair_required`，先核对本机程序入口和服务状态，保留旧版本并联系管理员，不要覆盖重试。

## 运行机制

- **服务端 + 客户端**：先在前台运行 `avora serve`（Ctrl-C / SIGTERM 退出），其他子命令通过本机控制通道与之通信。
- **数据目录**（可通过 `--data-dir` 覆盖）：
  - Linux：`~/.config/avora`
  - macOS：`~/Library/Application Support/avora`
  - Windows：`%AppData%\avora`
- **单实例互斥**：同一数据目录由 `kernel.lock` 保护，桌面端与 `avora serve` 不可同时共用同一目录。
- **仅本机控制**：Linux / macOS 使用数据目录下的 `control.sock`（兼容目录使用 `.ctl/control.sock`，均为 `0600`），Windows 使用仅限当前用户的命名管道 `\\.\pipe\avora-<目录哈希>`，不监听网络端口。
- **脚本集成**：所有客户端命令均支持 `--json` 输出原始 JSON。

### Linux / macOS 数据目录升级

`serve` 在启动内核前检查数据目录。建议使用当前用户独占的 `0700` 目录；新建时采用此权限。由当前用户持有、指向合格目录的符号链接可以用作 `--data-dir`，启动时解析并固定目标。不要在运行中调整权限或改指链接。

- 兼容当前用户拥有且只有自己可写的旧目录（如 `0755`）。此时顶层已有数据文件和子目录须归当前用户且不对其他用户开放，也不能是链接。服务不改动原有权限，将控制套接字放在私有的 `.ctl/`（`0700`）中。数据仍在原目录，文件名可能被列出；要求隐藏文件名时请使用 `0700`。客户端和服务应同步升级。
- 若目录可被组或其他用户写入、控制路径指向链接、旧数据权限不安全，服务拒绝启动。先停服，完整备份并核实所有者及历史文件权限；共享目录请迁至独立私有目录。不要对共享目录递归修改权限。

交互配对时，阅读授权和选模型不会占用本机控制连接；每一步使用原配对 ID 重新连接。网关的配对有效期和 `--timeout` 仍然有效。

## 命令速查

```text
avora serve [--data-dir DIR] [--quiet]
avora pair <https://SaaS地址 | lmbp://pair?v=2&...> [--allow 方案/模型,...|*] [--yes] [--max-concurrency N]
avora scheme add --type codex|grok|antigravity|openai|anthropic|ollama
                 [--id ID] [--name 名称] [--base-url URL] [--models m1,m2]
                 [--capabilities tools,vision,audio] [--reasoning-effort 档位]
                 [--api-key-env 变量名 | --api-key-stdin]
                 [--codex-bin codex | --executable CLI路径]
avora scheme list | update <id> [同上选项, --enable, --disable] | rm <id> | test <id>
avora status | connections
avora models set <连接ID> <方案/模型,...|*|none>
avora revoke <连接ID>
avora usage [--data-dir DIR | --audit-db FILE] [--group saas,model,adapter,day,hour,status,connection]
avora audit [--data-dir DIR | --audit-db FILE]
```

**注意事项：**
- **密钥安全**：禁止在命令行明文传入 `--api-key`（会被直接拒绝），请使用 `--api-key-env` 或 `--api-key-stdin`。
- **启停与检测**：`--enable=false` 和 `--disable=false` 不执行启停；没有其他修改时返回 `nothing to update`。两项同时为 true 会报错。`scheme test` 只有 `ready` 退出码为 0；加 `--json` 不改变退出码，探测失败时标准输出仍提供健康结果。
- **方案 ID**：省略 `--id` 时跳过现有 ID 和 `audit.db` 中仍有记录的 ID，例如 `ollama`、`ollama-2`。显式重用保留历史的 ID 会报错；请指定其他 ID，并按新 ID 更新授权。此规则不拆分旧版本已经混合的统计。
- **用量与审计**：`--data-dir` 读取该目录中的 `audit.db`，与 `--audit-db` 互斥。`usage --group` 可选择一个或多个维度，例如 `--group adapter,status`。按连接或租户分组时，文本还会显示网关和租户以区分同名项。
- **方案命名**：上限 100 字节；未指定时默认取首个模型名（重名自动加 `_2`、`_3`）。
- **故障隔离**：某个方案配置失效不会影响其他方案加载，`scheme list` 会标示 `unavailable`，可用 `scheme update` 修复或 `scheme rm` 删除。
- **旧版兼容**：`connector` 子命令为早期单连接模式，仅作兼容保留，新部署请统一使用 `serve`。

## 快速示例

```console
$ avora serve &
$ avora scheme add --type ollama --base-url http://127.0.0.1:11434 --models qwen3:8b
$ export OPENAI_KEY=sk-...
$ avora scheme add --type openai --base-url https://api.openai.com/v1 --models gpt-4.1 --api-key-env OPENAI_KEY
$ avora pair https://chat.example.com --allow ollama/qwen3:8b
Confirm on the SaaS side:
  code: FCTH-QHDC
paired: connection b_816403ff4440 (Acme Chat)
$ avora status
```

### 配置 Grok Build ACP 与 Antigravity ACP

需先在运行 Avora 的同一系统用户下登录官方 CLI（`grok login` 或 `agy`），Avora 不接收这两类方案的 API Key：

```sh
# 检查两个客户端的 ACP 支持和 Grok 模型目录
grok agent stdio --help
grok --no-auto-update models
agy acp --help

# 添加并测试方案（--executable 可省略，默认自动查找 PATH）
avora scheme add --type grok --id grok --models YOUR_GROK_MODEL
avora scheme add --type antigravity --id agy --models YOUR_AGY_MODEL
avora scheme test grok && avora scheme test agy
```

Antigravity 的方案类型为 `antigravity_acp`，命令行可使用 `antigravity` 或 `agy`。请使用支持 ACP 会话关闭的官方 `agy`。运行 `agy` 可查看账号可用的模型。已有方案在启动时自动迁移，保留原方案 ID 和配对授权。

各类型的 `--reasoning-effort` 可选值见 `avora scheme add -h`；CLI 隔离边界见 [本地后端架构](backend-architecture.md#cli-后端)。

## 作为系统服务运行

> 必须以**普通用户身份**运行，客户端命令也需使用同一用户执行（确保访问同一数据目录与控制通道）。

### Linux（systemd 用户服务）

使用上面的用户级安装后写入 `~/.config/systemd/user/avora.service`。已有 `/usr/local/bin/avora` 等旧 unit 不会自动修改；需要自行确认无任务后切换。只有这里的默认服务和数据目录允许自动恢复，前台实例、非受管服务和自定义目录需自行安全停机：

```ini
[Unit]
Description=Avora (headless)
After=network-online.target

[Service]
ExecStart=%h/.local/bin/avora serve --quiet
TimeoutStopSec=infinity
SendSIGKILL=no
Restart=on-failure
RestartSec=5

[Install]
WantedBy=default.target
```

启用并保持后台常驻：

```sh
systemctl --user daemon-reload
systemctl --user enable --now avora
loginctl enable-linger "$USER"
journalctl --user -u avora -f
```

### macOS（launchd LaunchAgent）

写入 `~/Library/LaunchAgents/com.avora.serve.plist`：

```xml
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key><string>com.avora.serve</string>
  <key>ProgramArguments</key>
  <array><string>/usr/local/bin/avora</string><string>serve</string></array>
  <key>RunAtLoad</key><true/>
  <key>KeepAlive</key><true/>
  <key>StandardErrorPath</key><string>/tmp/avora.log</string>
</dict>
</plist>
```

加载并启动：

```sh
launchctl bootstrap gui/$(id -u) ~/Library/LaunchAgents/com.avora.serve.plist
launchctl kickstart -k gui/$(id -u)/com.avora.serve
```

### Windows（计划任务）

`avora.exe` 不实现 Windows SCM 服务接口，推荐注册用户登录计划任务（PowerShell）：

```powershell
$a = New-ScheduledTaskAction -Execute "C:\Tools\avora.exe" -Argument "serve"
$t = New-ScheduledTaskTrigger -AtLogOn -User $env:USERNAME
$s = New-ScheduledTaskSettingsSet -RestartCount 3 -RestartInterval (New-TimeSpan -Minutes 1) -ExecutionTimeLimit 0
Register-ScheduledTask -TaskName "Avora" -Action $a -Trigger $t -Settings $s
Start-ScheduledTask -TaskName "Avora"
```

如需未登录时后台运行，可用 NSSM 包装并将服务登录账户设为**目标普通用户**（切勿使用 `LocalSystem`，否则普通用户无法访问命名管道）。
