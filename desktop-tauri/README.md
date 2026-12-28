# nisoo 桌面壳（Tauri 2）脚手架

> ⚠️ **未编译验证声明**：本脚手架于 2026-12-28 凌晨编写，编写环境无 Rust/Go 工具链，
> **未经编译、未经运行验证**。代码按 Tauri 2 官方 API 形态书写，首次构建大概率需要
> 修正若干 API 细节（插件版本、capability 标识符、xcap/keyring 接口）。请勿当作可直接发布的代码。

> ⚠️ **无 Apple 开发者证书**：用户暂无 Apple Developer 账号。macOS 产物为**未签名预览**，
> 首次打开需右键「打开」绕过 Gatekeeper；签名 + 公证 + stapling 留作 TODO，
> 拿到 Developer ID 证书后在 CI 中补齐（见 `.github/workflows/desktop-tauri.yml` 注释）。
> Windows 产物同样未做代码签名，SmartScreen 会有提示。

## 架构（定版路线）

```
┌─────────────────────────────────────────────┐
│ React 工作台（go/webui，不动）                │
│   └─ desktopBridge.ts（协议冻结，见 docs/）   │
├─────────────────────────────────────────────┤
│ Tauri 2 桌面壳（本目录，Rust）                 │
│   主窗口 / 透明置顶桌宠窗 / 托盘 / Alt+Space   │
│   自启动 / 剪贴板 / 通知 / 截屏 / 前台感知     │
│   密钥存储（keyring：Win DPAPI / Mac Keychain）│
├─────────────────────────────────────────────┤
│ Go Core sidecar（nisoo-runtime，externalBin） │
│   壳负责拉起 / 探活 / 端口分配 / 退出清理       │
│   通信沿用本地端口 + SSE，前端零改动            │
└─────────────────────────────────────────────┘
```

- 发布目标：Windows + Mac 同步发，官网直发（DMG + NSIS/MSI），不进 Mac App Store
  （透明桌宠窗需 `macos-private-api`，与 App Store 冲突）。
- 分工：Python 管 AI 胶水与脚本，Go 管业务内核，Rust 管桌面壳与系统集成，
  TypeScript/React 管界面。

## 迁移清单映射（Wails v2 → Tauri 2）

| 现有能力（desktop/app.go / desktopBridge.ts） | Tauri 实现方式 | 状态 |
|---|---|---|
| 主窗口 / 窗口尺寸记忆 | tauri.conf.json + window-state 插件 | 脚手架已配 |
| 透明置顶桌宠窗（petMode/medallion/head/expanded） | 第二窗口 + transparent/alwaysOnTop + macOSPrivateApi | ⚠️ spike 待验 |
| 托盘 + HideToTray + ShowPetMenu | tray-icon API | 骨架已写 |
| Alt+Space 全局热键 → erdai:quick-focus | global-shortcut 插件 | 骨架已写 |
| 自启动 | autostart 插件 | 脚手架已配 |
| 剪贴板读文本/读图 | clipboard-manager 插件 | 桩，待接 |
| 截屏 CaptureScreenImage → erdai:quick-screenshot | xcap crate 自接（无官方插件） | ⚠️ spike 待验 |
| 前台感知 ForegroundSense/Snapshot | 平台 API 自接（Win32 / NSWorkspace） | ⚠️ spike 待验 |
| 通知 ShowNotification + 安静时段 | notification 插件 + 壳内逻辑 | 桩，待接 |
| DPAPI 令牌加密 | keyring crate（Win DPAPI / Mac Keychain） | 桩，待接 |
| 本机/云端双模式、远程探针、版本门禁 | 壳内 reqwest 探活 + sidecar 管理 | 桩，待接 |
| Go 内核拉起（--desktop --lite --port 0） | shell 插件 sidecar（externalBin） | 骨架已写 |
| 自动更新 | updater 插件（强制签名，公钥占位） | 待证书/密钥 |
| MSI 打包 | NSIS/MSI bundler | CI 已配，未签名 |

## Spike 待验项（不达标不迁）

1. **透明桌宠窗**：Mac 上透明 + 置顶 + 点击穿透（set_ignore_cursor_events 无 forward
   悬停事件，桌宠 hover 交互需重新设计）；Windows 上透明窗阴影与圆角表现。
2. **截屏**：xcap 在 Win/Mac 的权限（Mac 需屏幕录制授权）、多显示器、DPI 缩放下
   返回图像尺寸与 data URI 体积。
3. **前台感知**：Win32 GetForegroundWindow / macOS NSWorkspace 前台应用读取，
   以及窗口标题读取的隐私与权限边界（现实现只回 category/appName/safeTitle）。
4. **Sidecar 生命周期**：僵死回收、端口占用、升级时旧进程清理、壳崩溃时子进程不残留。
5. **内存三档实测**：托盘闲置 / 仅桌宠 / 对话流式，与 Wails 版对比。

## 目录

- `src-tauri/Cargo.toml` — 依赖清单
- `src-tauri/tauri.conf.json` — 窗口、sidecar、updater、打包配置
- `src-tauri/src/main.rs` — 托盘、热键、sidecar 管理、command 桩
- `src-tauri/capabilities/default.json` — 最小权限集
- 仓库根 `.github/workflows/desktop-tauri.yml` — Win+Mac 矩阵构建（未签名）
- 仓库根 `docs/desktop-bridge-protocol.md` — 桥接协议冻结文档

## 首次构建（拿到工具链后）

```bash
# 前置：Rust stable、Node、Go（编 sidecar）
# 1. 编 Go Core sidecar，按 Tauri 命名规范放到 src-tauri/binaries/
#    nisoo-runtime-x86_64-pc-windows-msvc.exe / nisoo-runtime-aarch64-apple-darwin 等
# 2. 前端构建产物指向 go/webui 的 dist
# 3. cargo tauri dev / cargo tauri build
```

## 本机真机验证记录（2026-12-28，Ubuntu 24.04 VM）

- Linux：`cargo check` 通过（rustc 1.101，Tauri Linux 依赖 libwebkit2gtk-4.1 等已装）。剩余 warning：keyring/reqwest/tauri-plugin-updater/xcap 四个依赖未被代码引用（桩未接，预期内）、sidecar_port 字段未读。
- Windows：`cargo check --target x86_64-pc-windows-gnu`（mingw 交叉）通过，`cargo build` 成功产出 PE32+ exe。Wine 9.0 冒烟受阻：缺 bcryptprimitives.dll（Wine 版本旧），未验证运行行为；WebView2 在 Wine 下亦缺失，行为验证须真 Windows/CI。
- macOS：`cargo check --target aarch64-apple-darwin` 受阻于无 Apple SDK 头文件（objc2/ring 的 C 代码需 macOS SDK），osxcross 需自备 Apple SDK（授权限制），未绕。Mac 编译验证走 CI macOS runner。
- Go sidecar：工具链交叉编译 windows/amd64、darwin/arm64、darwin/amd64、linux/amd64 均成功（hello 级别占位程序，scaffold 内无 Go 源码）。
- 占位资源（非正式资产）：icons/ 为程序生成的纯色 PNG/ICO/ICNS 占位；binaries/nisoo-runtime-* 为占位 sidecar（Linux 为 shell 脚本，Win/Mac 为 Go hello 二进制）；go/webui/dist/index.html 为占位前端。正式打包前全部替换。
- 边界：Linux/Windows-gnu 编译通过 ≠ Win/Mac 运行时行为验证（托盘/热键/透明窗/WebView 差异仍须真机或 CI 产物验收）。
