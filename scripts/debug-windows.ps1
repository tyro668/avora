# 调试入口：先构建 Go 内核 DLL，再以调试模式启动 Flutter UI。
# UI 通过环境变量 AVORA_NATIVE_LIB 加载刚构建的内核（见 desktop/lib/native_api.dart）。
# 额外参数原样传给 flutter run。
$ErrorActionPreference = 'Stop'
$repo = Split-Path -Parent $PSScriptRoot
$out = Join-Path $repo 'build\kernel\debug'
& (Join-Path $PSScriptRoot 'build-kernel.ps1') -OutDir $out
if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
$env:AVORA_NATIVE_LIB = Join-Path $out 'avora.dll'
$version = ((Select-String -Path (Join-Path $repo 'desktop\pubspec.yaml') -Pattern '^version:\s*([^+\s]+)').Matches[0].Groups[1].Value)
Push-Location (Join-Path $repo 'desktop')
try { flutter --no-version-check run -d windows "--dart-define=AVORA_VERSION=$version" @args }
finally { Pop-Location }
