# 无界面模式（Headless CLI）

`avora` 命令行可脱离桌面界面独立运行，与桌面端共享**同一个内核**、数据格式和全部能力（多 SaaS 连接、6 类模型方案、模型授权、撤销、用量与审计），支持 Linux / macOS / Windows（amd64 / arm64）。

- **下载**：在 [Releases](https://github.com/tyro668/avora/releases) 下载 `avora-cli-<版本>-<系统>-<架构>.tar.gz`（Windows 为 `.zip`）。
- **源码构建**：`go build ./cmd/avora`（当前平台）或 `./scripts/build-cli.sh`（一次构建 6 个平台）。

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

### 配置 Grok Build 与 Antigravity CLI

需先在运行 Avora 的同一系统用户下登录官方 CLI（`grok login` 或 `agy`），Avora 不接收这两类方案的 API Key：

```sh
# 查询账号可用模型
grok --no-auto-update models
agy models

# 添加并测试方案（--executable 可省略，默认自动查找 PATH）
avora scheme add --type grok --id grok --models YOUR_GROK_MODEL
avora scheme add --type antigravity --id agy --models YOUR_AGY_MODEL
avora scheme test grok && avora scheme test agy
```

各类型的 `--reasoning-effort` 可选值见 `avora scheme add -h`；CLI 隔离边界见 [本地后端架构](backend-architecture.md#cli-后端)。

## 作为系统服务运行

> 必须以**普通用户身份**运行，客户端命令也需使用同一用户执行（确保访问同一数据目录与控制通道）。

### Linux（systemd 用户服务）

写入 `~/.config/systemd/user/avora.service`：

```ini
[Unit]
Description=Avora (headless)
After=network-online.target

[Service]
ExecStart=/usr/local/bin/avora serve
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
