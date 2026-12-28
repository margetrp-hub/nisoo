# nisoo 桌面壳（Tauri 2）脚手架

> **实现状态（2026-12-28）**：28 个 bridge command 已从桩接成真实现（见下「Command 状态表」），
> Linux 与 Windows-gnu 交叉 `cargo check` 均通过。**运行时行为未经真机验证**
> （托盘/热键/透明桌宠窗/截屏权限/keyring 弹窗等须 Win/Mac 真机或 CI 产物验收），
> macOS 前台感知仍为明确报错占位。请勿当作可直接发布的代码。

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
| 主窗口 / 窗口尺寸记忆 | tauri.conf.json + window-state 插件 | 已注册，真机待验 |
| 透明置顶桌宠窗（petMode/medallion/head/expanded） | 第二窗口 + transparent/alwaysOnTop + macOSPrivateApi，尺寸 156/88/248×316 对齐 Go 壳 | 已实现，⚠️ spike 待验 |
| 托盘 + HideToTray + ShowPetMenu | tray-icon + 原生菜单（条目对齐 Go 壳 tray 菜单） | 已实现，真机待验 |
| Alt+Space 快速快聊 + Alt+Shift+S 快速截屏 | global-shortcut 插件，注册结果进 DesktopInfo.hotkey | 已实现，真机待验 |
| 自启动 | autostart 插件 ManagerExt enable/disable/is_enabled | 已实现 |
| 剪贴板读文本/读图 | clipboard-manager 插件，图片 RGBA→PNG base64 data URI | 已实现 |
| 截屏 CaptureScreenImage → erdai:quick-screenshot | xcap 截主屏，长边缩 1600，PNG data URI | 已实现，⚠️ 权限/DPI 待验 |
| 前台感知 ForegroundSense/Snapshot | Linux x11rb / Windows Win32 GetForegroundWindow / macOS 明确报错占位；隐私脱敏对齐 foreground_privacy.go | 已实现（mac 除外） |
| 通知 ShowNotification + 安静时段 | notification 插件 + 壳内安静时段拦截（跨夜） | 已实现 |
| DPAPI 令牌加密 | keyring crate（service=nisoo-desktop；Win DPAPI / Mac Keychain / Linux Secret Service） | 已实现 |
| 本机/云端双模式、远程探针、版本门禁 | reqwest GET /healthz + apiCompat 期望 2 + 鉴权探活，配置 JSON 持久化 | 已实现 |
| Go 内核拉起（--desktop --lite --port 0 --data-dir） | shell 插件 sidecar，stdout 就绪行解析端口 + /healthz 探活重试 + 退出 kill | 已实现，真机待验 |
| 自动更新 | updater 插件（强制签名，公钥占位） | 待证书/密钥 |
| MSI 打包 | NSIS/MSI bundler | CI 已配，未签名 |

## Spike 待验项（不达标不迁）

1. **透明桌宠窗**：Mac 上透明 + 置顶 + 点击穿透（set_ignore_cursor_events 无 forward
   悬停事件，桌宠 hover 交互需重新设计）；Windows 上透明窗阴影与圆角表现。
2. **截屏**：xcap 在 Win/Mac 的权限（Mac 需屏幕录制授权）、多显示器、DPI 缩放下
   返回图像尺寸与 data URI 体积。
3. **前台感知**：Windows 已接 Win32 GetForegroundWindow、Linux 已接 x11rb（无 DISPLAY
   回明确 idle 状态）；macOS NSWorkspace 尚未接入，command 返回明确错误待 CI 真机验证。
   隐私边界：只回 category/appName/safeTitle，命中隐私关键词整窗屏蔽。
4. **Sidecar 生命周期**：僵死回收、端口占用、升级时旧进程清理、壳崩溃时子进程不残留。
5. **内存三档实测**：托盘闲置 / 仅桌宠 / 对话流式，与 Wails 版对比。

## 目录

- `src-tauri/Cargo.toml` — 依赖清单
- `src-tauri/tauri.conf.json` — 窗口、sidecar、updater、打包配置
- `src-tauri/src/main.rs` — 托盘、热键、sidecar 管理、28 个 command 真实现（含纯逻辑单测）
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

## Command 状态表（2026-12-28 真实现）

前端 invoke 参数名由 Tauri 自动 snake_case→camelCase（如 `remoteUrl`、`remoteToken`、
`clearToken`、`startHhmm`/`endHhmm`）；返回字段 camelCase 对齐 desktopBridge.ts 的
DesktopInfo / ForegroundSnapshot / RemoteProbeResult。配置持久化在
`app_config_dir/shell-config.json`（closeAction、quietHours、startInPetMode、
petDisplayMode、foregroundSense、mode/remoteUrl、miniMode 等），remote token 只进
keyring（service=`nisoo-desktop`），不落配置文件。

| command | 实现 | 状态 |
|---|---|---|
| get_desktop_info | 完整 DesktopInfo（配置+运行时+autostart 实查+hotkey 注册结果+hasRemoteToken） | ✅ |
| set_mini_mode | 主窗 430×660 置顶 / 恢复正常尺寸居中，存配置 | ✅ |
| set_pet_mode | medallion/off 转 set_pet_display_mode | ✅ |
| set_pet_display_mode | 存配置+发 erdai:pet-mode+调桌宠窗尺寸（156/88/248×316）显隐 | ✅ |
| set_start_in_pet_mode | 存配置，启动时进桌宠 | ✅ |
| toggle_always_on_top | 主窗置顶翻转 | ✅ |
| set_foreground_sense | 存配置，关时清暂停 | ✅ |
| pause_foreground_sense | 暂停至多 480 分钟，0=解除 | ✅ |
| get_foreground_snapshot | 尊重开关/暂停/隐藏到托盘；Linux x11rb、Windows Win32、macOS 明确报错；隐私脱敏 | ✅（mac 待 CI） |
| read_clipboard_text | clipboard-manager read_text（阻塞线程池） | ✅ |
| read_clipboard_image | read_image RGBA→PNG data URI，无图回空串 | ✅ |
| capture_screen_image | xcap 主屏→长边 1600→PNG data URI | ✅ |
| open_data_dir | shell open 打开 app_data_dir | ✅ |
| hide_to_tray / minimise_window / toggle_maximise_window | 主窗隐藏/最小化/最大化翻转 | ✅ |
| close_window | 按 closeAction：tray 隐藏 / quit 退出 / ask 弹原生选择菜单（含记住选择）；OS 关闭按钮同样拦截 | ✅ |
| show_pet_menu | 原生菜单 popup（桌宠窗优先） | ✅ |
| get_close_action / set_close_action | 配置读写，非法值归一 ask | ✅ |
| quit_app | kill sidecar 后退出 | ✅ |
| show_notification | notification 插件，安静时段拦截（不弹不发事件） | ✅ |
| set_quiet_hours | 校验 HH:MM，存配置 | ✅ |
| set_autostart | autostart 插件 enable/disable 后回读 is_enabled | ✅ |
| test_remote_server | GET /healthz 解析 version/minClientVersion/apiCompatVersion/schemaVersion/edition/deploymentMode/proSyncContract/capabilities，apiCompat 期望 2，Bearer+X-Erdai-Admin-Token，鉴权探活 voice-mode | ✅ |
| save_connection_mode | 转 save_remote_connection（保留已存 token） | ✅ |
| save_remote_connection | token 进 keyring；remote 探针后存模式并 kill sidecar，local 存模式并拉 sidecar（失败报错不阻断保存） | ✅ |
| reconnect_remote_server | remote 重新探针（失败返回错误信息），local 确保 sidecar 在跑 | ✅ |

事件：erdai:quick-focus / quick-screenshot(+error) / pet-mode / desktop-notification /
connection-status / kernel-ready / sidecar-health / sidecar-error / sidecar-exited。

## 验证记录（2026-12-28，command 真实现后）

- Linux：`CARGO_BUILD_JOBS=2 cargo check` ✅ 通过；`cargo check --tests` ✅ 通过
  （纯逻辑单测：RFC3339、安静时段解析、隐私脱敏分类、就绪行/端口提取、semver/URL、配置归一）。
- Windows：`CARGO_BUILD_JOBS=2 cargo check --target x86_64-pc-windows-gnu` ✅ 通过
  （含 windows crate 前台感知 cfg 代码）。
- 剩余 warning：仅 `tauri-plugin-updater` 未被引用（updater 未注册，公钥占位，预期内）。
- `cargo test` 链接受阻：本 VM 当前缺 gdk-3.0/webkit2gtk-4.1 的 pkg-config 开发包
  （check 不链接故通过，单测代码已由 check --tests 验证可编译）；补齐系统依赖后可跑。
- 未验证：Win/Mac 真机运行时行为（托盘/热键/透明窗/截屏权限/keyring）、macOS 编译
  （无 Apple SDK，走 CI）、sidecar 真实 Go Core 联调（占位二进制）、前端 desktopBridge
  切 Tauri invoke（不在本次范围）。

## 2026-12-28 续接验证（本机 Ubuntu VM）
- 28 个 command 全部真实现（无 TODO 桩）；Linux cargo check ✅、windows-gnu 交叉 check ✅、cargo test 6/6 ✅。
- 补齐 gtk/webkit dev 依赖后 cargo build 链接成功；xvfb 无头冒烟：壳启动、sidecar 占位进程拉起并检测到退出、无残留进程（托盘因无 dbus 告警，属无头环境限制）。
- 前端 desktopBridge.ts 增加 Tauri invoke/listen 分支（Wails 分支保留），独立 tsc strict 检查通过（装/未装 @tauri-apps/api 均过）；webui 需加 @tauri-apps/api v2 依赖才能构建 Tauri 版。
- 未验：真实 Go Core sidecar 联调（克隆仓库内容被执行风险检查拦截，未在其中构建）、Win/Mac 真机运行时、macOS 编译（CI）、updater 密钥、icons 正式资源。
