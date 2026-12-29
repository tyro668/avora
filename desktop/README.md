# desktop：Avora 桌面端（Flutter）

macOS / Windows 配置界面。通过 FFI 加载 Go 内核（`cmd/avora_native`），接口见 [docs/desktop-status-contract.md](../docs/desktop-status-contract.md)。

- 构建：在仓库根目录运行 `./scripts/build-macos.sh` 或 `.\scripts\build-windows.ps1`（会先编译内核）；调试用 `scripts/debug-macos.sh` / `scripts/debug-windows.ps1`。
- 测试：`flutter test`、`flutter analyze`。
- 发布：见 [docs/release.md](../docs/release.md)。

## 界面语言

Avora（安若拉）在启动时读取系统语言，`zh`（含地区或脚本变体）显示简体中文，其余回退到英语。可在启动进程前用 `AVORA_LANG=zh` 或 `AVORA_LANG=en` 覆盖；无效值按系统语言处理。应用驻留托盘时，先退出再重新启动。切换语言不会改写方案名、模型 ID 或连接记录。

- 文案放在 `lib/l10n/app_en.arb` 和 `app_zh.arb`，参数用命名占位符，尽量翻译完整句子。不要用翻译结果做协议标识或持久化字段。
- 在 `desktop/` 执行 `flutter pub get`、`flutter gen-l10n`、`flutter analyze` 和 `flutter test`，不要手改或提交 `lib/l10n/generated/`。`test/i18n_test.dart` 检查键和占位符，`test/screens_test.dart` 覆盖两种语言的关键界面。
- macOS / Windows 托盘通过 `avora/tray` 接收同一套翻译；Go 返回的方案与本机任务提示按请求的 `locale` 渲染，见[本机接口](../docs/desktop-status-contract.md)。
