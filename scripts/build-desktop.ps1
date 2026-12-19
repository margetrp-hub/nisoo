param(
  [string]$OutDir = "dist/nisoo-desktop-windows-amd64",
  [switch]$Installer,
  [switch]$Preview,
  [switch]$CloudOnly,
  [switch]$SkipWebUI,
  [switch]$KeepKernelStage,
  [string]$ReuseKernel = ""
)

$ErrorActionPreference = "Stop"
$RepoRoot = Resolve-Path (Join-Path $PSScriptRoot "..")
if ($Installer -and $Preview) {
  throw 'Specify either -Installer or -Preview, not both.'
}
if ($Installer) {
  if ($CloudOnly -or $PSBoundParameters.ContainsKey('OutDir')) { throw 'Installer requires a dedicated bundled build.' }
  $OutDir = 'dist/installer-stage'
  Get-Command windres,wix.exe -ErrorAction Stop | Out-Null
}
if ($Preview) {
  if ($CloudOnly -or $PSBoundParameters.ContainsKey('OutDir')) { throw 'Preview requires a dedicated bundled build.' }
  $OutDir = 'dist/preview-stage'
  Get-Command windres,wix.exe -ErrorAction Stop | Out-Null
}
if ($CloudOnly -and -not $PSBoundParameters.ContainsKey('OutDir')) {
  $OutDir = "dist/nisoo-desktop-cloud-windows-amd64"
}
$TargetDir = [IO.Path]::GetFullPath((Join-Path $RepoRoot $OutDir))
$dist = Join-Path $RepoRoot 'dist'
if ((Split-Path -Parent $TargetDir) -ne $dist) { throw 'Use a dedicated package directory under dist/.' }
foreach ($path in @($dist, $TargetDir)) {
  if ((Test-Path -LiteralPath $path) -and ((Get-Item -LiteralPath $path).Attributes -band [IO.FileAttributes]::ReparsePoint)) { throw "Linked output path: $path" }
}
$embeddedKernelDir = Join-Path $RepoRoot "desktop\embedded\runtime"
$embeddedKernelTarget = Join-Path $embeddedKernelDir "nisoo-runtime.exe"
$legacyKernelTarget = Join-Path $TargetDir "erdai-agent.exe"
New-Item -ItemType Directory -Force -Path $TargetDir | Out-Null

$VersionFile = Join-Path $RepoRoot "VERSION"
$AppVersion = if (Test-Path -LiteralPath $VersionFile) {
  (Get-Content $VersionFile -Raw).Trim()
} else {
  $PkgJson = Get-Content (Join-Path $RepoRoot "go/webui/package.json") -Raw | ConvertFrom-Json
  if ($PkgJson.version) { $PkgJson.version.Trim() } else { "1.2.3" }
}

$totalSteps = if ($CloudOnly) { 2 } else { 3 }
$stepIdx = 1
$resourceCreated = $false

if ($SkipWebUI) {
  Write-Host "$stepIdx/$totalSteps Reusing existing WebUI production bundle (v$AppVersion)..."
  $embeddedIndex = Join-Path $RepoRoot "desktop\frontend\embedded-ui\index.html"
  if (-not (Test-Path -LiteralPath $embeddedIndex)) {
    throw "Cannot use -SkipWebUI before desktop/frontend/embedded-ui/index.html exists."
  }
} else {
  Write-Host "$stepIdx/$totalSteps Building WebUI production bundle (v$AppVersion)..."
  Push-Location (Join-Path $RepoRoot "go/webui")
  try {
    npm run build:desktop
    if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
  } finally {
    Pop-Location
  }
}
$stepIdx++

if (-not $CloudOnly) {
  New-Item -ItemType Directory -Force -Path $embeddedKernelDir | Out-Null
  if ($ReuseKernel) {
    $resolvedKernel = [IO.Path]::GetFullPath((Join-Path $RepoRoot $ReuseKernel))
    if (-not (Test-Path -LiteralPath $resolvedKernel)) {
      throw "ReuseKernel binary not found: $resolvedKernel"
    }
    Write-Host "$stepIdx/$totalSteps Reusing prebuilt Nisoo local runtime from $ReuseKernel..."
    if ($resolvedKernel -ne [IO.Path]::GetFullPath($embeddedKernelTarget)) {
      Copy-Item -LiteralPath $resolvedKernel -Destination $embeddedKernelTarget -Force
    }
  } else {
    Write-Host "$stepIdx/$totalSteps Building embedded Nisoo local runtime..."
    Push-Location (Join-Path $RepoRoot "go")
    try {
      $env:CGO_ENABLED = "0"
      go build -trimpath -ldflags="-s -w -X main.erdaiRuntimeVersion=$AppVersion" -o $embeddedKernelTarget .
      if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
    } finally { Pop-Location }
  }
  $stepIdx++
}

Write-Host "$stepIdx/$totalSteps Building Wails v2 desktop shell (nisoo-desktop.exe)..."
Push-Location (Join-Path $RepoRoot "desktop")
try {
  $env:CGO_ENABLED = "0"
  $desktopBuildTags = if ($CloudOnly) { "desktop,production" } else { "desktop,production,bundled_kernel" }
  go test -tags $desktopBuildTags -run '^TestStandalone(RemoteUI|Runtime)$' -count=1 .
  if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
  $flags = "-H=windowsgui -s -w -X main.desktopClientVersion=$AppVersion"
  if ($Preview) {
    $flags += ' -X main.desktopChannel=preview'
  }
  $resource = Join-Path $RepoRoot 'desktop/app_icon_windows_amd64.syso'
  $hasWindres = $null -ne (Get-Command windres -ErrorAction SilentlyContinue)
  if ($hasWindres -or $Installer -or $Preview) {
    if (Test-Path -LiteralPath $resource) { throw "Existing desktop resource: $resource" }
    $resourceCreated = $true
    '1 ICON "assets/nisoo.ico"' | windres -J rc -O coff -o $resource
    if ($LASTEXITCODE -ne 0) { throw 'Failed to embed Nisoo desktop icon' }
  }
  go build -tags $desktopBuildTags -trimpath "-ldflags=$flags" -o (Join-Path $TargetDir "nisoo-desktop.exe") .
  if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
} finally {
  if ($resourceCreated -and (Test-Path -LiteralPath $resource)) { Remove-Item -LiteralPath $resource }
  if (-not $CloudOnly -and -not $KeepKernelStage -and (Test-Path -LiteralPath $embeddedKernelTarget)) { Remove-Item -LiteralPath $embeddedKernelTarget -Force }
  Pop-Location
}

if ($Installer -or $Preview) {
  $msiSubDir = if ($Preview) { 'preview' } else { 'installer' }
  $wxsFile = if ($Preview) { 'scripts/preview.wxs' } else { 'scripts/installer.wxs' }
  $msiName = if ($Preview) { "Nisoo-Preview-$AppVersion-win-x64.msi" } else { "Nisoo-$AppVersion-win-x64.msi" }
  $msiDir = Join-Path $dist $msiSubDir
  $setup = Join-Path $msiDir $msiName
  foreach ($path in @($msiDir, $setup)) {
    if ((Test-Path -LiteralPath $path) -and ((Get-Item -LiteralPath $path).Attributes -band [IO.FileAttributes]::ReparsePoint)) { throw "Linked output: $path" }
  }
  New-Item -ItemType Directory -Force -Path $msiDir | Out-Null
  Push-Location $RepoRoot
  try {
    wix.exe build $wxsFile -d "AppVersion=$AppVersion" -arch x64 -intermediateFolder "$OutDir/wix" -pdbtype none -o $setup
    if ($LASTEXITCODE -ne 0) { throw 'MSI installer build failed' }
  } finally { Pop-Location }
  Get-FileHash -LiteralPath $setup | Format-List
  return
}
if (Test-Path -LiteralPath $legacyKernelTarget -PathType Leaf) { Remove-Item -LiteralPath $legacyKernelTarget -Force }
if (-not $CloudOnly) {
  Copy-Item (Join-Path $RepoRoot "runtime.lite.env.example") (Join-Path $TargetDir "runtime.lite.env.example") -Force
}

$modeSummary = if ($CloudOnly) {
@"
============================================================
Nisoo v$AppVersion 纯云端轻壳版 · 快速上手指南
============================================================

一、怎么启动（纯云端单文件版）
1. 本包已内嵌界面，单独复制 nisoo-desktop.exe 即可使用。升级前请从系统托盘完全退出旧客户端。
2. 双击 nisoo-desktop.exe 启动后，若首次尚未配置云端地址，可直接在启动引导卡填入：
   - 24h 云端 Nisoo 服务地址（例如 https://erdai.example.com 或 http://IP:6282）
   - 管理员密钥（Windows 上采用系统 DPAPI 加密保护后存盘，不以明文落盘）
   点击「直连云端进入」即可热切换并打开 Nisoo 伴侣。
"@
} else {
@"
============================================================
Nisoo v$AppVersion 桌面伴侣版 · 3 步快速上手指南
============================================================

一、怎么启动
1. 本地运行时已内嵌在 nisoo-desktop.exe 内，不需要额外的 exe 文件。
2. 直接双击 nisoo-desktop.exe 即可运行（数据存在本机）。
3. 若只想直连 24h 云端核心而不启动本地内核，可在设置中切换为「云端模式」。
"@
}

$readmePath = Join-Path $TargetDir "使用说明.txt"
$readmeContent = @"
$modeSummary

二、窗口与托盘
点击关闭按钮时默认询问「隐藏到托盘」或「退出程序」，可勾选记住选择或在设置中随时更改。
单击通知区图标或重新双击 nisoo-desktop.exe 即可恢复窗口。
Alt + Space 呼出快聊，Alt + Shift + S 截屏提问。

三、云端连接
连接已有服务后复用服务器上的角色、会话与记忆。修改前请先测试连接。
新装默认数据保存在 %LOCALAPPDATA%\Nisoo（若本机已存在旧版 %LOCALAPPDATA%\ErDai 数据目录将自动兼容保留），升级时请勿删除数据目录。
"@
$legacyGarbledName = [System.Text.Encoding]::GetEncoding(936).GetString([System.Text.Encoding]::UTF8.GetBytes("使用说明.txt"))
Remove-Item -Force -ErrorAction SilentlyContinue (Join-Path $TargetDir $legacyGarbledName)
[System.IO.File]::WriteAllText($readmePath, $readmeContent, (New-Object System.Text.UTF8Encoding($true)))

Write-Host "Desktop bundle ready at: $TargetDir"
