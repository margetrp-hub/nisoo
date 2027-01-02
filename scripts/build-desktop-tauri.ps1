param(
  [string]$OutDir = "dist/nisoo-desktop-windows-amd64",
  [switch]$Installer,
  [switch]$SkipWebUI,
  [switch]$SkipChecks
)

$ErrorActionPreference = "Stop"
$RepoRoot = Resolve-Path (Join-Path $PSScriptRoot "..")
$TargetDir = [IO.Path]::GetFullPath((Join-Path $RepoRoot $OutDir))
$DistDir = Join-Path $RepoRoot "dist"
if ((Split-Path -Parent $TargetDir) -ne $DistDir) {
  throw "Use a dedicated package directory under dist/."
}
New-Item -ItemType Directory -Force -Path $TargetDir | Out-Null

# Ensure shared G:\DevTools Rust/MinGW/WiX/Tauri CLI are discoverable
if (-not $env:RUSTUP_HOME -and (Test-Path "G:\DevTools\rustup")) { $env:RUSTUP_HOME = "G:\DevTools\rustup" }
if (-not $env:CARGO_HOME -and (Test-Path "G:\DevTools\cargo")) { $env:CARGO_HOME = "G:\DevTools\cargo" }
foreach ($toolBin in @("G:\DevTools\cargo\bin", "G:\DevTools\mingw64\bin", "G:\DevTools\wix", "G:\DevTools\tauri-cli\node_modules\.bin")) {
  if ((Test-Path $toolBin) -and ($env:PATH -notlike "*$toolBin*")) {
    $env:PATH = "$toolBin;$env:PATH"
  }
}

$VersionFile = Join-Path $RepoRoot "VERSION"
$AppVersion = (Get-Content $VersionFile -Raw).Trim()

# Detect active Rust host target triple for Tauri externalBin naming
$hostTripleLine = (rustc -vV | Select-String '^host:\s*(.+)$').Matches[0].Groups[1].Value.Trim()
if (-not $hostTripleLine) {
  throw "Unable to detect Rust host target triple via rustc -vV"
}
$ext = if ($hostTripleLine -like "*windows*") { ".exe" } else { "" }
$TauriRoot = Join-Path $RepoRoot "desktop-tauri\src-tauri"
$BinariesDir = Join-Path $TauriRoot "binaries"
New-Item -ItemType Directory -Force -Path $BinariesDir | Out-Null
$SidecarBin = Join-Path $BinariesDir ("nisoo-runtime-" + $hostTripleLine + $ext)

if (-not $SkipWebUI) {
  Write-Host "1/4 Building WebUI production bundle (v$AppVersion)..."
  Push-Location (Join-Path $RepoRoot "go\webui")
  try {
    npm run build
    if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
  } finally {
    Pop-Location
  }
} else {
  Write-Host "1/4 Reusing existing go/webui/dist bundle (v$AppVersion)..."
}

Write-Host "2/4 Building pure-Go Core sidecar ($SidecarBin)..."
Push-Location (Join-Path $RepoRoot "go")
try {
  $prevCGO = $env:CGO_ENABLED
  $env:CGO_ENABLED = "0"
  go build -trimpath -ldflags="-s -w -X main.nisooRuntimeVersion=$AppVersion" -o $SidecarBin .
  $code = $LASTEXITCODE
  $env:CGO_ENABLED = $prevCGO
  if ($code -ne 0) { exit $code }
} finally {
  Pop-Location
}

Write-Host "3/4 Checking & building Rust + Tauri 2 desktop shell ($hostTripleLine)..."
Push-Location $TauriRoot
try {
  if (-not $SkipChecks) {
    cargo fmt --check
    if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
    cargo clippy --all-targets -- -D warnings
    if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
    cargo test
    if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
  }
  if ($Installer) {
    $tauriCmd = Get-Command tauri -ErrorAction SilentlyContinue
    if (-not $tauriCmd) {
      throw "tauri CLI not found in PATH or G:\DevTools\tauri-cli\node_modules\.bin"
    }
    & $tauriCmd.Source build --bundles nsis
    if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
  } else {
    cargo build --release
    if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
  }
} finally {
  Pop-Location
}

Write-Host "4/4 Assembling portable desktop bundle ($TargetDir)..."
$ReleaseExe = Join-Path $TauriRoot ("target\release\nisoo-desktop" + $ext)
if (-not (Test-Path $ReleaseExe)) {
  throw "Tauri release executable not found: $ReleaseExe"
}
Copy-Item $ReleaseExe (Join-Path $TargetDir ("nisoo-desktop" + $ext)) -Force
Copy-Item $SidecarBin (Join-Path $TargetDir ("nisoo-runtime" + $ext)) -Force
$WebView2Dll = Join-Path $TauriRoot "target\release\WebView2Loader.dll"
if (Test-Path $WebView2Dll) {
  Copy-Item $WebView2Dll (Join-Path $TargetDir "WebView2Loader.dll") -Force
}
Copy-Item (Join-Path $RepoRoot "runtime.lite.env.example") (Join-Path $TargetDir "runtime.lite.env.example") -Force

$readmeContent = @"
============================================================
Nisoo v$AppVersion 桌面端（Rust + Tauri 2）快速上手
============================================================

一、怎么启动
1. 直接双击 nisoo-desktop.exe 即可运行（与同目录 nisoo-runtime.exe 配套使用）。
2. 默认本地数据保存在 %LOCALAPPDATA%\Nisoo（完全兼容既有数据与密钥）。
3. 可在「设置 → 跨端」接入云端中枢或其他设备，实现三端无感共享同一个大脑。

二、快捷键与托盘
- Alt + Space：呼出/隐藏迷你快聊窗
- Alt + Shift + S：全局截屏直问
- 单击系统托盘图标可快速恢复主窗口
"@
[System.IO.File]::WriteAllText((Join-Path $TargetDir "使用说明.txt"), $readmeContent, (New-Object System.Text.UTF8Encoding($true)))

if ($Installer) {
  $nsisDir = Join-Path $TauriRoot "target\release\bundle\nsis"
  $nsisExe = Get-ChildItem -Path $nsisDir -Filter "*.exe" -ErrorAction SilentlyContinue | Sort-Object LastWriteTime -Descending | Select-Object -First 1
  if ($nsisExe) {
    $outInstDir = Join-Path $DistDir "installer"
    New-Item -ItemType Directory -Force -Path $outInstDir | Out-Null
    $dstInst = Join-Path $outInstDir "Nisoo-$AppVersion-win-x64-setup.exe"
    Copy-Item $nsisExe.FullName $dstInst -Force
    Write-Host "Tauri 2 NSIS Installer ready: $dstInst"
    Get-FileHash -Algorithm SHA256 -Path $dstInst | Format-List
  }
}

Write-Host "Tauri 2 Desktop bundle ready at: $TargetDir"
