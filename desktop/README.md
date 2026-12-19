# Nisoo 桌面端（Wails v2 原生壳）

本目录为 Nisoo 的独立桌面客户端外壳（模块 `erdai-desktop`），基于 **Wails v2** 与系统原生 WebView2 构建，与 `go/` 服务端核心解耦，不向服务端引入桌面 GUI 依赖。

## 数据位置与运行形态（本机 / 云端）

1. **本机模式（`desktop_standalone`）**：默认启动后自动拉起内嵌的本地运行时（启用 `--desktop --lite --port 0`），自动分配本地空闲端口并将数据保存至本机数据目录（兼容默认 `%LOCALAPPDATA%\ErDai`），零配置独立运行。
2. **云端模式（`remote` 桌面外壳）**：在界面右上角「设置 → 本机 / 云端」切换至「云端模式」，桌面端停止本地内核，由 24h 云端核心承担唯一真相源（不做双向双活同步）。支持一键 `/healthz` 连通探针与最低客户端版本/API 能力兼容门禁（`minClientVersion` / `apiCompatVersion`）；远端访问令牌在 Windows 下自动通过系统级 **DPAPI（`dpapi:v1:`）** 加密保存于 `desktop-secrets.json`（老版本明文启动自动迁移，环境变量 `ERDAI_REMOTE_TOKEN` / `NISOO_REMOTE_TOKEN` 仍具最高优先级）；同时保留暖灯小屋双圆窗 `oo` 系统托盘、`Alt+Space` 全局热键、桌宠悬浮窗与剪贴板读图。
3. **自托管浏览器（`server_standalone`）**：当服务端 `ERDAI_HEADLESS_CLOUD=0` 时，浏览器直连同一套 WebUI 自动隐藏桌面专属控件且零报错；跨实例搬迁与角色分享通过「系统 → 同步」的 `Pro-Sync` 与 `Nisoo Pack v1` 完成。

## 本机 Codex 和 DSH 只读问答预览

1. 安装已验证的 `codex-cli 0.178.0-alpha.5`，在「设置 → 工具连接 → 原生助手」检测版本。DSH 使用已验证的 Windows DSH NEXT `0.2.2-rc.5`。
2. 展开「Codex 本机模型」，填写可信的本机 Responses 服务端口和模型 ID。目标为 `http://127.0.0.1:<port>/v1/responses`，需支持流式响应和无密钥访问。服务本身可能转发或计费。保存只记录配置，首次提问才能确认模型可用性。此模式使用单独的 Codex 资料目录，不读取现有订阅登录。
3. 使用 DSH 时展开「DSH 本机模型」，填写兼容 Messages 流式响应的本机端口。当前模型为 `deepseek-v4-flash`，地址为 `http://127.0.0.1:<port>/v1/messages`。两个连接可分别配置和断开。
4. 在「事务与提醒 → 我的事务」打开本人持有的事务，保存当前改动，再选择已连接的助手并展开提问区。核对问题、模型和是否沿用上下文，确认发送。每轮可选目标、成果、下一步和已采纳经验，默认均不附加。预览展示本轮新增的全部文字。续问会保留此前已提交的上下文，需隔离时选择「另开会话」。可将回复追加到成果草稿，核对后再保存。
5. 可在同一线程追问或另开会话。连接变更、旧回执不匹配、额外权限请求会阻止续用。「停止本轮」只停止本机进程，服务商可能已经收到请求或计费。中断后先返回列表查看最新版本，未收到结果不会自动重发。断开连接会保留历史。Nisoo 加密保存事务回执，CLI 另在数据目录 `native/codex` 或 `native/dsh` 下保留原生会话文件，请按私人数据管理。此模式不提供项目目录授权或文件修改。

本地验证可在 `runner` 目录设置 `NISOO_TEST_CODEX_SESSION=1` 后运行 `go test -run TestCodexLocalRoundTrip -count=1 .`。该测试使用安装的 CLI 和隔离的本机模拟服务。

## 性能与资源占用优化

1. **WebView2 内存与 GPU 降载**：
   - 默认沿用 `<dataDir>/webview2`。如果 Windows 无法在该位置创建 WebView2 控制器，可在退出后将 `desktop-mode.json` 的 `webviewProfileDir` 设为已存在的本机私有目录绝对路径。仅重定位浏览器数据，数据库和云端连接配置不变。删除该字段即可恢复原浏览器配置。窗口启用 `ResizeDebounceMS: 32` 与禁用误触缩放重绘，接入 `OnSuspend` / `OnResume` 系统低功耗钩子；
   - 主窗口 × 默认询问「隐藏到托盘」或「退出程序」，可以记住选择。在「设置 → 云端与设备 → 桌面端体验」可恢复每次询问。桌宠 × 和 Alt+F4 共用关闭偏好，询问时使用原生菜单。最小化保留任务栏按钮。隐藏后单击通知区图标（可能在 ∧ 内）或再次双击桌面快捷方式即可恢复完整窗口。托盘注册失败时改为最小化。
   - 右键点击桌宠圆章或小头像可切换形态、打开完整窗口、隐藏到托盘或退出程序。
   - 隐藏进系统托盘时自动派发 `erdai:window-visibility` 与 `erdai:desktop-visibility` 事件（附加 `.erdai-tray-hidden` 类），暂停后台前景轮询与远端心跳探测，并做 30s 限流的工作集内存裁剪（`SetProcessWorkingSetSize` + `debug.FreeOSMemory()`）。
2. **前景窗口与剪贴板监控优化**：
   - `runForegroundSenseLoop` 采用事件驱动休眠（默认关闭或隐藏托盘非深夜时段 **0 次/秒**后台唤醒），`readForegroundWindowNative` 缓存进程路径查询结果，`GetForegroundSnapshot` 具备 2s 结果缓存；
   - 剪贴板 `CF_DIB` 读图支持 3 次短退避重试、直接操作 `NRGBA.Pix` 切片、超 1600px 自动等比缩放及 `png.BestSpeed` 极速编码。
3. **SSE 零缓冲反代连接池与唤醒过渡**：
   - 反代复用可控 `http.Transport` 连接池（`MaxIdleConns: 64`、`MaxIdleConnsPerHost: 16`、`IdleConnTimeout: 90s`），模式切换时主动关闭旧连接池空闲连接；
   - `FlushInterval: -1` 配合 `Cache-Control: no-cache, no-transform` 与 `X-Accel-Buffering: no` 保真透传流式回复；忽略客户端主动取消（`499`）防误报断线；
   - `Alt+Space` / 托盘唤醒恢复窗口记忆尺寸并原生前置键盘焦点，托盘悬停文本实时同步当前模式与连通状态。

## 本地一键打包（Windows）

从仓库根目录执行，首次构建需要安装锁文件对应的依赖。

```powershell
npm --prefix go/webui ci
# 完整包，含本地内核，支持本地与远程两种模式
pwsh -File scripts/build-desktop.ps1
# 纯云端包，跳过本地内核
pwsh -File scripts/build-desktop.ps1 -CloudOnly
```

- 完整包输出到 `dist/nisoo-desktop-windows-amd64/`。本地运行时已编入 `nisoo-desktop.exe`，最终目录只需要这一个启动文件。首次启动会在私有数据目录生成隐藏运行时。
- 纯云端包输出到 `dist/nisoo-desktop-cloud-windows-amd64/`。可单独复制 `nisoo-desktop.exe`。首次启动在引导页填写云端地址。升级前请从托盘完全退出旧实例。
- 两种包均在编译前将 `go/webui/dist` 同步到 `desktop/frontend/embedded-ui/`，通过生产构建标签将界面编入桌面程序，并验证入口和资源。远程模式下页面和静态资源由本机提供，API 与鉴权请求转发给服务器。无头服务器的根地址返回 JSON 属于正常行为。

## Windows 个人预览版

在 Windows x64 构建环境中，确保 `windres` 和 WiX CLI 5（`wix.exe`）已加入 PATH。使用现有前端锁文件安装依赖后，运行 `pwsh -File scripts/build-desktop.ps1 -Preview`。构建脚本将内部文件放在 `dist/preview-stage/`，只向 `dist/preview/` 输出 MSI。安装清单只包含内嵌本地运行时的桌面程序及许可、声明文件。

双击 MSI 安装到当前用户的 `%LOCALAPPDATA%\Programs\Nisoo Preview`。需有 WebView2 运行时。预览版默认数据目录为 `%LOCALAPPDATA%\Nisoo\Preview`，独立于旧版。可在 Windows 已安装的应用中卸载，保留个人数据。首次使用可先浏览角色和家园，真实对话需要连接已有云端或配置模型。勿向分发包加入本机配置、密钥、数据库或私有角色包。

## 开发调试

普通 `go test ./...` 不需要前端产物。手动生产构建前从仓库根目录运行以下命令。

```powershell
npm --prefix go/webui run build:desktop
cd desktop
go test -tags desktop,production -count=1 ./...
$env:CGO_ENABLED='0'
go build -tags desktop,production -o NUL .
```

- 远程模式可以用 `ERDAI_DESKTOP_UI_DIR` 指定开发资源目录。默认使用内嵌资源，未内嵌界面的开发构建兼容程序旁的 `webui_dist/`。
- 运行时可通过 `ERDAI_KERNEL_BIN` 指定自定义内核二进制路径，通过 `ERDAI_DATA_DIR` 指定独立数据目录，或通过 `ERDAI_REMOTE_URL` 切换为远程云端伴侣模式。

在仓库根目录运行 `python -X utf8 scripts/test-work-codex.py <内核程序路径>` 可复测浏览器交互。需要本机已安装对应版本的 CLI、Chrome、Node 和 Playwright。脚本使用临时 Lite 资料和本机模拟服务，检查续问、内容选择、停止和双端冲突，不使用个人订阅。


跨助手续办时先将需要的回答追加到成果草稿，检查并保存。切换助手后，勾选「成果」并预览再发。两边保留各自的线程，切换不会自动复制聊天历史。两个本机连接都按照已确认的文字和同线程历史重新构造请求，不转发 CLI 自动附带的规则、目录、工具列表或请求头。DSH 还会逐条核对原生历史。ACP 未提供轮次 ID 时仅展示会话 ID。连接只支持本机免密接口，不自动沿用官方订阅。

设置 `NISOO_TEST_DSH_SESSION=1` 后运行上述浏览器脚本，可追加 DSH 两轮及返回原 Codex 线程的验证。两种模型服务都使用临时本机模拟响应。
