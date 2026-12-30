# 调试入口：先构建 Go 内核 DLL，再以调试模式启动 Rust (CPUI) 桌面端。
# UI 通过环境变量 AVORA_NATIVE_LIB 加载刚构建的内核（见 desktop/src/native_api.rs）。
# 额外参数原样传给 cargo run，例如: .\scripts\debug-windows.ps1 --release
$ErrorActionPreference = 'Stop'
$repo = Split-Path -Parent $PSScriptRoot
$out = Join-Path $repo 'build\kernel\debug'
& (Join-Path $PSScriptRoot 'build-kernel.ps1') -OutDir $out
if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
$env:AVORA_NATIVE_LIB = Join-Path $out 'avora.dll'
$match = Select-String -Path (Join-Path $repo 'desktop\Cargo.toml') -Pattern '^version\s*=\s*"([^"]+)"' | Select-Object -First 1
if (-not $match) { throw 'Could not determine version from desktop\Cargo.toml' }
$env:AVORA_VERSION = $match.Matches[0].Groups[1].Value
Push-Location (Join-Path $repo 'desktop')
try { cargo run @args }
finally { Pop-Location }
