# desktop：Avora 桌面端（Rust / CPUI）

基于 Rust 与 [CPUI](https://crates.io/crates/cpui)（纯 CPU 渲染的原生即时模式桌面 UI 框架）实现的 Avora 桌面端，面向 macOS / Windows（及 Linux）提供轻量、低内存占用的原生体验。通过动态 FFI 加载 Go 内核共享库（`cmd/avora_native`），接口契约见 [docs/desktop-status-contract.md](../docs/desktop-status-contract.md)。

## 目录结构

- `src/native_api.rs`：通过 `libloading` 动态加载 `libavora.dylib` / `avora.dll` / `libavora.so`（支持 `AVORA_NATIVE_LIB` 覆盖），安全封装 `AVORA_Start` / `AVORA_Call` / `AVORA_Identity` / `AVORA_Free`。
- `src/i18n.rs` & `assets/l10n/`：原生国际化（简体中文 / 英语），遵循 `AVORA_LANG` 覆盖与系统语言自动识别；单测校验中英键名、占位符一致性且英文文案无 CJK 泄漏。
- `src/status_contract.rs`、`src/backend_catalog.rs`、`src/model_capabilities.rs`、`src/live_tasks.rs`、`src/update.rs`：多 SaaS 连接状态、模型授权策略（含「允许全部模型」与通配保留）、方案命名校验、后端限额与思考档位能力、实时流式任务增量拼接与在线更新编排。
- `src/theme.rs` & `src/ui/`：跟随系统深浅色的设计令牌、主工作区（方案列表 / 方案详情 / 方案编辑含 Codex 订阅 OAuth 登录）、底部状态栏、远端服务连接与 4 步配对向导、近 7 天用量统计、实时任务输出预览、在线更新与系统托盘常驻。
- `build.rs`：编译期跟踪版本号环境变量，并在 Windows 目标上将 `packaging/windows/app_icon.ico`、`Avora.exe.manifest` 与版本资源编译链接进 `Avora.exe`。

## 本地运行与调试

在仓库根目录执行（会先编译最新 Go 内核并设置 `AVORA_NATIVE_LIB`）：

```sh
# macOS
./scripts/debug-macos.sh

# 指定界面语言
AVORA_LANG=en ./scripts/debug-macos.sh
```

Windows PowerShell：

```powershell
.\scripts\debug-windows.ps1
```

## 测试与检查

```sh
cd desktop
cargo fmt --check
cargo clippy --locked --all-targets -- -D warnings
cargo test --locked
```

- 单元测试覆盖 i18n 键/占位符同步、多连接状态契约、配对错误分类、`ModelAccess` 通配切换、方案名 UTF-8 字节截断、实时任务 UTF-8 字节增量拼接与阶段优先级、FFI 契约及基于 `cpui::Offscreen` 的无头界面渲染测试。
- `tests/fixtures/backends.json` 与 `internal/native/backends_test.go` 同步校验所有内置后端描述。
- 当 `build/kernel/debug/libavora.dylib`（或 `avora.dll` / `AVORA_NATIVE_LIB`）存在时，集成测试还会直接通过真实 Go FFI 内核执行启动、后端目录查询与安全停机验证。
