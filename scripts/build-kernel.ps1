# 构建 Go 内核（cmd/avora_native）为 C 共享库 avora.dll，
# 供桌面端 UI 通过 FFI 加载。c-shared 构建需要 C 工具链（如 mingw-w64 gcc）。
# 用法: powershell -File scripts/build-kernel.ps1 [-OutDir <目录>]   默认 build\kernel\
param([string]$OutDir = "", [string]$Version = "", [string]$Build = "", [string]$Commit = "")
$ErrorActionPreference = 'Stop'
$repo = Split-Path -Parent $PSScriptRoot
if ($OutDir -eq "") { $OutDir = Join-Path $repo 'build\kernel' }
New-Item -ItemType Directory -Force -Path $OutDir | Out-Null
Push-Location $repo
try {
  go build -ldflags "-s -w -X main.kernelVersion=$Version -X main.kernelBuild=$Build -X main.kernelCommit=$Commit" -trimpath -buildmode=c-shared -o (Join-Path $OutDir 'avora.dll') ./cmd/avora_native
  if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
}
finally { Pop-Location }
Write-Output "Kernel built: $(Join-Path $OutDir 'avora.dll')"
