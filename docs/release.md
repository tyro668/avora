# 构建与发布

桌面端自动构建与发布由 `.github/workflows/desktop-release.yml` 驱动。

> 公开发布不等于加入在线更新。参见 [在线更新：签名、推广与验收](online-update.md)。普通构建包含助手但未配置受信源；不绑定长期签名权限。

## 触发与发版

| 触发方式 | 行为 |
|---|---|
| 推送任意新 tag（含 `v2.1.23`、`2.2.0-beta.1`、`build/demo`） | 构建 macOS、Windows 和 CLI，全部验证通过后以原 tag 自动公开发布 GitHub Release。删除 tag 不构建。 |
| 手动触发（`workflow_dispatch`） | 仅构建并上传 Artifact，可自定义版本号及是否跳过快速测试 |
| PR（含 SDK、示例、协议、Go 依赖和打包文件）、`main`、`ci-*` / `ci/**` 分支 | 仅构建验证，不创建 Release |

新 tag 应指向含本工作流的提交。每次单独推送一个 tag（GitHub 一次推送超过 3 个 tag 不产生 tag push 事件）。以下假设 GitHub 远端名为 `github`：

```sh
git tag -a v2.1.23 -m 'Avora 2.1.23'
git push github refs/tags/v2.1.23
```

`[v]x.y.z[-pre]` 标签去掉 `v` 后作为 `BUILD_NAME` 与 `AVORA_VERSION`，含预发布后缀时公开为 prerelease。其他 tag 仍按原名发布，但用 `desktop/Cargo.toml` 版本构建，避免把标签原文传给 shell、安装器或文件路径。手动版本须符合上述格式。版本最多 96 字符，主、次、修订号各不超过 65535。

## LMBP 2.0 升级

LMBP 2.0 不兼容 1.x 且无降级模式：网关（参考网关或各语言 SDK）、服务端集成与桌面端**必须一起升级**。

- 1.x 桌面端连接 2.0 网关：`hello` 的 `v` 非 `2`，返回 `VERSION_UNSUPPORTED` 后断开。
- 2.0 桌面端连接 1.x 网关：元数据 `protocol_versions` 不含 `"2.0"` 或配对链接 `v` 非 `2`，直接拒绝配对与连接。

建议在同一维护窗口内先升级网关与 SDK，再推送新版桌面端。

## 发布产物

| 平台 | 产物 |
|---|---|
| macOS（Apple Silicon `arm64` / Intel `x64`） | `Avora-<ver>-macos-arm64.{dmg,zip}`、`Avora-<ver>-macos-x64.{dmg,zip}` |
| Windows x64 | `Avora-<ver>-windows-x64-setup.exe`（Inno Setup 用户级安装）、`Avora-<ver>-windows-x64.zip`（便携版） |
| 独立 CLI | `avora-cli-<ver>-<os>-<arch>`：Linux、macOS（darwin）为 `.tar.gz`，Windows 为 `.zip`；均有 amd64 和 arm64 |
| 校验文件 | `SHA256SUMS.txt` |

打包布局：Go 共享库位于 `Avora.app/Contents/Frameworks/libavora.dylib`（Windows 为 `Avora.exe` 同目录 `avora.dll`），更新助手位于 `Contents/MacOS/avora-updater` / `avora-updater.exe`。桌面包不再重复内嵌独立 CLI，无界面命令行请直接下载独立 `avora-cli` 发行包。

## 本地构建

工具链要求：Go ≥ 1.27（更新器独立模块，核心模块仍为 1.24.6）、Rust 1.101.0（macOS 需安装 `aarch64-apple-darwin` 与 `x86_64-apple-darwin` 目标；版本号默认读取 `desktop/Cargo.toml`，可通过参数覆盖）。

```sh
# macOS（需 Xcode Command Line Tools；默认构建当前架构，ARCH=all 构建 arm64 与 x64；产物输出至 dist/）
ARCH=all PACKAGE=1 BUILD_NAME=2.2.0 ./scripts/build-macos.sh
```

```powershell
# Windows（需 VS 2022 C++ / Windows SDK、mingw-w64 gcc、Inno Setup 6；产物输出至 dist\）
$env:CGO_ENABLED = '1'
./scripts/build-windows.ps1 -BuildName 2.1.11 -Package
```

调试模式启动：macOS `./scripts/debug-macos.sh`，Windows `.\scripts\debug-windows.ps1`。

## 发布检查与签名

GitHub 构建不读取正式签名凭据，不要求签名环境或人工审批。macOS 使用 ad-hoc 签名，不做 Apple 公证；Windows 不做 Authenticode 签名。本地脚本仍可选择签名和公证。普通 ad-hoc 包不等于受信起始版本；要分发可更新的 macOS 版本，请按[双模式构建与验收](online-update.md#macos-双模式)操作。

`checks`（包含 `scripts/verify-all.sh` 和并发回归）与各平台只读构建并行。手动开关仅控制额外快速测试。所有作业成功后，`checksums` 核对 12 个文件并生成 `SHA256SUMS.txt`。只有 tag push 的 `release` 作业有写权限，仅下载构建产物，复核校验和后发布。请限制能推送标签的人员，下载后先核对校验和；校验和不等同于发布者身份签名。

## 未签名构建的注意事项

- **macOS**：未公证版本可能被系统阻止。请先核对来源与完整性，按系统安全提示处理。不确定来源、提示文件损坏或受管理策略限制时停止安装，不要清除隔离标志。
- **Windows**：触发 SmartScreen 拦截时，点击「更多信息」→「仍要运行」。

## Windows 平台说明

- `internal/durable` 在 Windows 上跳过目录 `fsync`（Windows 目录句柄不支持 `FlushFileBuffers`），文件内容仍在 `os.Rename` 前完成刷盘。
- `spec/testvectors/**` 通过 `.gitattributes` 强制 LF 行尾，避免 Windows 检出导致向量校验失败。
- CI 在 Windows 上会自动跳过依赖 POSIX 可执行权限的测试。
