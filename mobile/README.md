# Nisoo Android 原生客户端（Capacitor + 内置独立 Go 大脑核）

本目录为 Nisoo 的 Android 原生安装包工程（应用名 `Nisoo`），**与桌面端及云端 100% 共享同一份 `go/webui/dist` UI 与同一份纯 Go 大脑核心**。

## 架构说明（三端独立运行 · 共享一个大脑）

- **本地独立大脑（内置纯 Go ARM64 内核 `libnisoo_core.so`）**：`scripts/build-android.ps1` 与 CI 会自动交叉编译 `CGO_ENABLED=0 GOOS=linux GOARCH=arm64` 纯 Go 内核打入 `jniLibs/arm64-v8a/libnisoo_core.so`，由 `NisooLocalCorePlugin` 在 App 进程内拉起本地 `127.0.0.1:<随机端口>` 与独立 `nisoo.sqlite3`。**即使没有云端、电脑关机或断网，手机也可 100% 独立运行**。
- **无感共享大脑同步（`/api/v1/brain-sync/*`）**：在「设置 → 设备 → 共享大脑」填入云端或电脑节点后，对话、记忆、角色、路由池、`bot2api` 与端到端加密密钥保险柜会在后台及每次切回前台时无感增量合流，实现电脑 / 云端 / 手机打开完全一致。
- **外部网络严格 HTTPS**：Release 策略继续强制对所有外部地址禁用明文 HTTP，仅对 App 内置回环 `127.0.0.1` 放行。

## 构建 Android APK

### 方式 1：本地一键构建（需已安装 Android SDK + JDK 17）
```powershell
powershell -ExecutionPolicy Bypass -File scripts/build-android.ps1
```
产物路径：`dist/nisoo-android/nisoo-android-debug.apk`

### 方式 2：GitHub Actions 云端自动出包（本机无需安装 Android SDK）
在 GitHub 仓库 Actions 页面手动触发 **`Build Android APK`** workflow，构建通过后可下载可安装的 Debug 包和单独的未签名 Release 校验包。

## Release 验收

使用 JDK 17、Android SDK 34 和 Command-line Tools，在仓库根目录运行 `./scripts/build-android.ps1 -Release`。本地和 Actions 均保留 Debug 路径。Release 校验产物为 `nisoo-android-release-unsigned.apk`，仅供检查，不能直接安装。构建前 `npm ci` 复用锁文件。

`npx cap sync android` 复制 UI 后，`network-policy.mjs` 为生成工程写入 Release 清单与网络配置。WebView 只保留内置 HTTPS 来源，云端 API 请用可信 HTTPS 地址。不要将 API 地址加入 WebView 导航白名单。`verify-release.py` 用 `apkanalyzer` 核对编译后的清单和网络资源，并读取 APK 中的 Capacitor 配置。检查失败时禁止发布。

签名后在同一份待发 APK 上重跑检查并登记构建号、SHA256、设备和 WebView 版本。使用受控测试端点确认明文 API 及 HTTPS 页内 HTTP 子资源被阻止，可信 HTTPS 请求成功，外域导航未在应用 WebView 内打开。记录客户端错误与服务端请求计数，不能仅凭连接失败判定拦截成功。
