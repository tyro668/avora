# 发布构建：内核（Go FFI DLL + CLI）与 UI（Rust / CPUI）分别构建，然后整合到同一输出目录。
# 本地与 GitHub Actions（.github/workflows/desktop-release.yml）共用。
#   -BuildName / -BuildNumber  注入 AVORA_VERSION / AVORA_BUILD（默认取 desktop\Cargo.toml）
#   -Package                   额外生成 dist\ 下的便携 .zip 与 Inno Setup 安装包（需要 iscc）
#   环境变量 WINDOWS_CERT_PFX_PATH + WINDOWS_CERT_PASSWORD 存在时用 signtool 签名 exe/dll/安装包
param([string]$BuildName = "", [string]$BuildNumber = "", [switch]$Package)
$ErrorActionPreference = 'Stop'
$repo = Split-Path -Parent $PSScriptRoot

function Invoke-Checked([scriptblock]$Block) { & $Block; if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE } }

function Get-CargoVersion([string]$CargoToml) {
  $match = Select-String -Path $CargoToml -Pattern '^version\s*=\s*"([^"]+)"' | Select-Object -First 1
  if (-not $match) { throw "Could not determine version from $CargoToml" }
  return $match.Matches[0].Groups[1].Value
}

function Invoke-Sign([string[]]$Files) {
  $pfx = $env:WINDOWS_CERT_PFX_PATH
  if (-not $pfx -or -not (Test-Path $pfx)) { return }
  $signtool = Get-ChildItem "${env:ProgramFiles(x86)}\Windows Kits\10\bin\*\x64\signtool.exe" -ErrorAction SilentlyContinue |
    Sort-Object FullName -Descending | Select-Object -First 1
  if (-not $signtool) { throw 'signtool.exe not found' }
  Invoke-Checked { & $signtool.FullName sign /f $pfx /p $env:WINDOWS_CERT_PASSWORD /fd SHA256 /td SHA256 /tr https://timestamp.digicert.com @Files }
}

# 1. 内核：FFI DLL 与 CLI（server/pairing 等设备侧命令）
$cargoToml = Join-Path $repo 'desktop\Cargo.toml'
$version = if ($BuildName) { $BuildName } else { Get-CargoVersion $cargoToml }
if (-not $BuildNumber) { $BuildNumber = '0' }
$commit = git -C $repo rev-parse HEAD 2>$null
if (-not $commit) { $commit = 'local' }
$kernel = Join-Path $repo 'build\kernel\release'
& (Join-Path $PSScriptRoot 'build-kernel.ps1') -OutDir $kernel -Version $version -Build $BuildNumber -Commit $commit
if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
Push-Location $repo
try { Invoke-Checked { go build -trimpath -ldflags "-X main.cliVersion=$version -X main.cliBuild=$BuildNumber -X main.cliCommit=$commit" -o (Join-Path $kernel 'avora.exe') ./cmd/avora } }
finally { Pop-Location }

# 2. UI：Rust (CPUI) 发布构建
$env:AVORA_VERSION = $version
$env:AVORA_BUILD = $BuildNumber
$env:AVORA_COMMIT = $commit
Push-Location (Join-Path $repo 'desktop')
try { Invoke-Checked { cargo build --release --locked --target x86_64-pc-windows-msvc } }
finally { Pop-Location }
$builtExe = Join-Path $repo 'desktop\target\x86_64-pc-windows-msvc\release\avora-desktop.exe'
if (-not (Test-Path $builtExe)) { throw 'Cargo build did not produce avora-desktop.exe' }

# 3. 整合：将 Avora.exe、avora.dll、avora-cli.exe 与 avora-updater.exe 输出到干净目录
$out = Join-Path $repo 'build\desktop\windows\release'
if (Test-Path $out) { Remove-Item -Recurse -Force $out }
New-Item -ItemType Directory -Force -Path $out | Out-Null
Copy-Item -Force $builtExe (Join-Path $out 'Avora.exe')
Copy-Item -Force (Join-Path $kernel 'avora.dll') (Join-Path $out 'avora.dll')
Copy-Item -Force (Join-Path $kernel 'avora.exe') (Join-Path $out 'avora-cli.exe')
# Keep installer, CLI and desktop on the same build. Do not inherit the SDK's CGO settings.
$seed = if ($env:AVORA_UPDATE_SEED -eq 'yes') { 'yes' } else { 'no' }
$previousCGO = $env:CGO_ENABLED
Push-Location (Join-Path $repo 'tools\updater')
try {
  $env:CGO_ENABLED = '0'
  $flags = "-s -w -X main.product=desktop -X main.version=$version -X main.commit=$commit -X main.build=$BuildNumber -X main.official=$seed"
  Invoke-Checked { go build -mod=readonly -trimpath -ldflags $flags -o (Join-Path $out 'avora-updater.exe') . }
} finally { $env:CGO_ENABLED = $previousCGO; Pop-Location }
$signTargets = Get-ChildItem -Path $out -File | Where-Object { $_.Extension -in '.exe', '.dll' } | Select-Object -ExpandProperty FullName
if ($signTargets) { Invoke-Sign $signTargets }
Write-Output "Built $out"
if (-not $Package) { exit 0 }

# 4. 打包：便携 zip + Inno Setup 安装包
if (-not $BuildName) { $BuildName = $version }
$dist = Join-Path $repo 'dist'
New-Item -ItemType Directory -Force -Path $dist | Out-Null
$zip = Join-Path $dist "Avora-$BuildName-windows-x64.zip"
Remove-Item -Force -ErrorAction SilentlyContinue $zip
# Hash the signed bytes, not the unsigned compiler output. This manifest
# identifies the whole tree; it is not an authorization to install it.
function Write-Layout([string]$Distribution) {
  $files = [ordered]@{}
  Get-ChildItem -LiteralPath $out -File -Recurse | ForEach-Object {
    $name = $_.FullName.Substring($out.Length+1).Replace('\','/')
    if ($name -ne 'avora-install.json') {
      $files[$name] = (Get-FileHash -LiteralPath $_.FullName -Algorithm SHA256).Hash.ToLowerInvariant()
    }
  }
  $layout = [ordered]@{schema=1;version=$version;distribution=$Distribution;files=$files}
  $json = ConvertTo-Json -InputObject $layout -Depth 4 -Compress
  [IO.File]::WriteAllText((Join-Path $out 'avora-install.json'), $json, [Text.UTF8Encoding]::new($false))
}
Write-Layout 'portable'
Compress-Archive -Path (Join-Path $out '*') -DestinationPath $zip
Write-Layout 'inno'

$iscc = (Get-Command iscc.exe -ErrorAction SilentlyContinue).Source
if (-not $iscc) { $iscc = "${env:ProgramFiles(x86)}\Inno Setup 6\ISCC.exe" }
if (-not (Test-Path $iscc)) { throw 'Inno Setup (ISCC.exe) not found; install with: choco install innosetup' }
# 版本号去掉预发布后缀（如 1.2.0-beta.1 -> 1.2.0），Windows 文件版本只接受数字
$numeric = ($BuildName -split '[-+]')[0]
Invoke-Checked { & $iscc "/DAppVersion=$BuildName" "/DAppVersionNumeric=$numeric" "/DSourceDir=$out" "/DOutputDir=$dist" (Join-Path $repo 'packaging\windows\Avora.iss') }
$setup = Join-Path $dist "Avora-$BuildName-windows-x64-setup.exe"
Invoke-Sign @($setup)
Write-Output "Packaged $zip"
Write-Output "Packaged $setup"
