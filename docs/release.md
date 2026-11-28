# 构建与发布

桌面端自动构建与发布由 `.github/workflows/desktop-release.yml` 驱动。

## 触发与发版

| 触发方式 | 行为 |
|---|---|
| 推送 `v*` tag（如 `v2.1.11`、`v2.2.0-beta.1`） | 构建 macOS + Windows 并发布 GitHub Release（含 `-` 自动标为 prerelease） |
| 手动触发（`workflow_dispatch`） | 仅构建并上传 Artifact，可自定义版本号及是否跳过快速测试 |
| PR（涉及 desktop / cmd / internal / 打包文件）或 `ci-*` / `ci/**` 分支 | 仅构建验证，不创建 Release |

推送 tag 发版（版本号自动取 tag 去掉 `v`，同时注入 `--build-name` 与 `AVORA_VERSION`）：

```sh
git tag v2.1.11 && git push origin v2.1.11
```

## LMBP 2.0 升级

LMBP 2.0 不兼容 1.x 且无降级模式：网关（参考网关或各语言 SDK）、服务端集成与桌面端**必须一起升级**。

- 1.x 桌面端连接 2.0 网关：`hello` 的 `v` 非 `2`，返回 `VERSION_UNSUPPORTED` 后断开。
- 2.0 桌面端连接 1.x 网关：元数据 `protocol_versions` 不含 `"2.0"` 或配对链接 `v` 非 `2`，直接拒绝配对与连接。

建议在同一维护窗口内先升级网关与 SDK，再推送新版桌面端。

## 发布产物

| 平台 | 产物 |
|---|---|
| macOS（universal: arm64 + x86_64） | `Avora-<ver>-macos-universal.dmg`、`Avora-<ver>-macos-universal.zip` |
| Windows x64 | `Avora-<ver>-windows-x64-setup.exe`（Inno Setup 用户级安装）、`Avora-<ver>-windows-x64.zip`（便携版） |
| 校验文件 | `SHA256SUMS.txt` |

打包布局：Go 共享库位于 `Avora.app/Contents/Frameworks/libavora.dylib`（Windows 为 `Avora.exe` 同目录 `avora.dll`）；内置 CLI 为 `Contents/MacOS/avora-cli` / `avora-cli.exe`。

## 本地构建

工具链要求：Go ≥ 1.24.6、Flutter 3.47.7（版本号默认读取 `desktop/pubspec.yaml`，可通过参数覆盖）。

```sh
# macOS（需 Xcode；产物输出至 dist/）
PACKAGE=1 BUILD_NAME=2.1.11 ./scripts/build-macos.sh
```

```powershell
# Windows（需 VS 2022 C++ 工作负载、mingw-w64 gcc、Inno Setup 6；产物输出至 dist\）
$env:CGO_ENABLED = '1'
./scripts/build-windows.ps1 -BuildName 2.1.11 -Package
```

调试模式启动：macOS `./scripts/debug-macos.sh`，Windows `.\scripts\debug-windows.ps1`。

## 代码签名与公证（可选 Secrets）

| Secret | 说明 |
|---|---|
| `MACOS_CERT_P12` / `MACOS_CERT_PASSWORD` / `MACOS_SIGN_IDENTITY` | Developer ID Application 证书（base64）、密码与身份名 |
| `APPLE_ID` / `APPLE_TEAM_ID` / `APPLE_APP_PASSWORD` | `notarytool` 公证凭据（需同时配置上述 macOS 签名项） |
| `WINDOWS_CERT_PFX` / `WINDOWS_CERT_PASSWORD` | Windows 代码签名证书（base64）与密码 |

未配置证书时，macOS 自动回退为 ad-hoc 签名，Windows 不签名；配置齐全后自动启用 Hardened Runtime 并完成 `.app` / `.dmg` 公证与 staple。

## 未签名构建的注意事项

- **macOS**：首次打开被 Gatekeeper 拦截时，右键 App →「打开」，或前往「系统设置 → 隐私与安全性」点击「仍要打开」。若提示「已损坏」，在终端执行：
  ```sh
  xattr -dr com.apple.quarantine /Applications/Avora.app
  ```
- **Windows**：触发 SmartScreen 拦截时，点击「更多信息」→「仍要运行」。

## Windows 平台说明

- `internal/durable` 在 Windows 上跳过目录 `fsync`（Windows 目录句柄不支持 `FlushFileBuffers`），文件内容仍在 `os.Rename` 前完成刷盘。
- `spec/testvectors/**` 通过 `.gitattributes` 强制 LF 行尾，避免 Windows 检出导致向量校验失败。
- CI 在 Windows 上会自动跳过依赖 POSIX 可执行权限的测试。
