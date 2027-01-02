param(
  [string]$OutDir = "dist/nisoo-android",
  [switch]$Release
)

$ErrorActionPreference = "Stop"
$RepoRoot = Resolve-Path (Join-Path $PSScriptRoot "..")
$MobileDir = Join-Path $RepoRoot "mobile"
$TargetDir = Join-Path $RepoRoot $OutDir
New-Item -ItemType Directory -Force -Path $TargetDir | Out-Null

Write-Host "1/5 Building shared React UI bundle (go/webui/dist)..."
Push-Location (Join-Path $RepoRoot "go/webui")
try {
  npm run build
  if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
} finally {
  Pop-Location
}

Write-Host "2/5 Preparing Capacitor Android shell & syncing shared UI..."
Push-Location $MobileDir
try {
  if ($Release -or -not (Test-Path (Join-Path $MobileDir "node_modules"))) {
    npm ci --no-audit --no-fund
    if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
  }
  if (-not (Test-Path (Join-Path $MobileDir "android"))) {
    npx cap add android
    if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
  }
  npx cap sync android
  if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
  if ($Release) {
    python verify-release.py --generated
    if ($LASTEXITCODE -ne 0) { throw "Generated Release policy verification failed" }
  }
} finally {
  Pop-Location
}

Write-Host "3/5 Cross-compiling embedded pure-Go Android ARM64 Brain Core (libnisoo_core.so)..."
$JniArm64Dir = Join-Path $MobileDir "android/app/src/main/jniLibs/arm64-v8a"
New-Item -ItemType Directory -Force -Path $JniArm64Dir | Out-Null
$CoreOut = Join-Path $JniArm64Dir "libnisoo_core.so"
Push-Location (Join-Path $RepoRoot "go")
try {
  $prevGOOS = $env:GOOS; $prevGOARCH = $env:GOARCH; $prevCGO = $env:CGO_ENABLED
  $env:CGO_ENABLED = "0"
  $env:GOOS = "linux"
  $env:GOARCH = "arm64"
  go build -trimpath -ldflags="-s -w" -o $CoreOut .
  $buildCode = $LASTEXITCODE
  $env:GOOS = $prevGOOS; $env:GOARCH = $prevGOARCH; $env:CGO_ENABLED = $prevCGO
  if ($buildCode -ne 0) { throw "Failed to cross-compile Android ARM64 Go Brain Core" }
} finally {
  Pop-Location
}
Write-Host "Embedded Android ARM64 Core ready: $CoreOut ($([Math]::Round((Get-Item $CoreOut).Length / 1MB, 1)) MB)"

$AndroidDir = Join-Path $MobileDir "android"
if (-not $env:ANDROID_HOME -and -not $env:ANDROID_SDK_ROOT) {
  foreach ($cand in @("G:\DevTools\android-sdk", "$env:LOCALAPPDATA\Android\Sdk", "C:\Android\Sdk")) {
    if (Test-Path $cand) {
      $env:ANDROID_HOME = $cand
      $env:ANDROID_SDK_ROOT = $cand
      break
    }
  }
}
if (-not $env:ANDROID_HOME -and -not $env:ANDROID_SDK_ROOT) {
  if ($Release) { throw "Android SDK required for Release verification" }
  Write-Warning "ANDROID_HOME / ANDROID_SDK_ROOT 未设置：Android 工程已同步至 $AndroidDir。可使用 Android Studio 打开或通过 GitHub Actions (Build Android APK) 云端直接生成 APK。"
  exit 0
}

$Variant = if ($Release) { "Release" } else { "Debug" }
Write-Host "4/4 Compiling Android $Variant APK via Gradle..."
Push-Location $AndroidDir
try {
  .\gradlew.bat "assemble$Variant"
  if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
} finally {
  Pop-Location
}

$Artifact = if ($Release) { "release/app-release-unsigned.apk" } else { "debug/app-debug.apk" }
$ApkSrc = Join-Path $AndroidDir "app/build/outputs/apk/$Artifact"
if (-not (Test-Path $ApkSrc)) {
  throw "APK output not found at $ApkSrc"
}
if ($Release) {
  python (Join-Path $MobileDir "verify-release.py") $ApkSrc
  if ($LASTEXITCODE -ne 0) { throw "Release policy verification failed" }
}
$ApkDst = Join-Path $TargetDir ("nisoo-android-" + (Split-Path $ApkSrc -Leaf).Substring(4))
Copy-Item $ApkSrc $ApkDst -Force
Write-Host "Android APK ready at: $ApkDst"
