# Nisoo Android 原生客户端壳（Capacitor · `v1.3.0`）

本目录为 Nisoo的 Android 原生安装包外壳（应用名 `Nisoo`，暖灯小屋双圆窗 `oo` 图标），**与 Wails 桌面端及自托管浏览器 100% 共享同一份 `go/webui/src` → `go/webui/dist` React UI 代码**，只维护一套界面。

## 架构说明

- **前端 UI（唯一一份）**：`go/webui/dist`（同时打包进 Wails 桌面可执行文件与 Android APK 内置资源），默认展示轻陪伴入口（对话 / 家园 / 提醒 / 日记），按需展开控制台。
- **持久化大脑（云端模式）**：连接部署在云端（如 Docker / VPS / NAS）的 Nisoo Core；个人或生产云可开启 `ERDAI_HEADLESS_CLOUD=1` 关闭公网浏览器网页，只为桌面端与手机端提供持久化 API、记忆、日记、家园、保险柜与私人 MCP 服务。
- **首次打开手机 App**　进入「连接 Nisoo」，填写 Core 的 HTTPS 地址和管理员密钥。客户端通过 `GET /auth/session` 验证成功后才保存连接。换服在「设置 → 云端与设备」中进行，修改地址需重新输入密钥。手机端使用密钥连接，账号密码登录用于同源网页。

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
