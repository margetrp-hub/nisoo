//! nisoo 桌面壳入口（Tauri 2 + Rust）。
//!
//! 职责边界：只管桌面能力——窗口、托盘、热键、自启动、剪贴板、截屏、
//! 前台感知、密钥存储、Go Core sidecar 生命周期。业务逻辑全部在 Go Core，
//! 前端经 desktopBridge.ts 协议（docs/desktop-bridge-protocol.md）调用本壳。
//!
//! 编译验证（2026-12-28 Ubuntu VM）：Linux 与 Windows-gnu 交叉 cargo check 通过、
//! Windows exe 已交叉链接产出；macOS 因无 Apple SDK 未在本机验证，运行时行为未验。
//! 未实现能力一律返回明确的 TODO 错误，绝不假成功。

use std::sync::Mutex;

use serde::Serialize;
use tauri::{
    menu::{Menu, MenuItem},
    tray::TrayIconBuilder,
    AppHandle, Emitter, Manager,
};
use tauri_plugin_global_shortcut::{Code, GlobalShortcutExt, Modifiers, Shortcut, ShortcutState};
use tauri_plugin_shell::{process::CommandChild, ShellExt};

/// 全局状态：sidecar 子进程与运行模式。
#[derive(Default)]
struct ShellState {
    /// Go Core sidecar 子进程句柄，退出时必须 kill，避免残留。
    sidecar: Mutex<Option<CommandChild>>,
    /// 本地模式下 sidecar 监听端口（--port 0 由内核自选，探活时回读）。
    sidecar_port: Mutex<Option<u16>>,
}

/// 与前端 DesktopInfo 对齐的返回结构（字段名 camelCase，见桥接协议）。
#[derive(Serialize, Clone)]
#[serde(rename_all = "camelCase")]
struct DesktopInfo {
    desktop: bool,
    mini_mode: bool,
    always_on_top: bool,
    version: String,
    mode: String,
    tray_ready: bool,
    autostart_supported: bool,
    autostart_enabled: bool,
    // 其余字段（petMode/remote*/quietHours 等）随实现补齐，协议允许缺省。
}

fn todo<T>(what: &str) -> Result<T, String> {
    Err(format!("TODO 未实现：{what}（Tauri 壳迁移中，见 desktop-tauri/README.md）"))
}

// ---------------------------------------------------------------------------
// Sidecar 生命周期骨架
// ---------------------------------------------------------------------------

/// 拉起 Go Core sidecar。本地模式参数与现 Wails 壳一致：--desktop --lite --port 0。
/// TODO：端口回读协议（内核 stdout 首行打印监听端口或写端口文件）、探活重试、
/// 僵死回收与升级残留清理，均待 spike 验证后补齐。
fn spawn_sidecar(app: &AppHandle) -> Result<(), String> {
    let sidecar = app
        .shell()
        .sidecar("nisoo-runtime")
        .map_err(|e| format!("sidecar 定位失败：{e}"))?
        .args(["--desktop", "--lite", "--port", "0"]);
    let (_rx, child) = sidecar
        .spawn()
        .map_err(|e| format!("sidecar 拉起失败：{e}"))?;
    let state = app.state::<ShellState>();
    *state.sidecar.lock().unwrap() = Some(child);
    Ok(())
}

/// 退出清理：kill sidecar。壳崩溃时子进程残留问题待 spike（Job Object / 进程组）。
fn kill_sidecar(app: &AppHandle) {
    let state = app.state::<ShellState>();
    let child = state.sidecar.lock().unwrap().take();
    if let Some(child) = child {
        let _ = child.kill();
    }
}

// ---------------------------------------------------------------------------
// Command 桩：签名与 desktopBridge.ts 一一对应，未实现返回 TODO 错误
// ---------------------------------------------------------------------------

#[tauri::command]
fn get_desktop_info() -> Result<DesktopInfo, String> {
    Ok(DesktopInfo {
        desktop: true,
        mini_mode: false,
        always_on_top: false,
        version: env!("CARGO_PKG_VERSION").to_string(),
        mode: "local".to_string(),
        tray_ready: true,
        autostart_supported: true,
        autostart_enabled: false, // TODO：读 autostart 插件实际状态
    })
}

#[tauri::command]
fn set_mini_mode(_mini: bool) -> Result<bool, String> {
    todo("SetMiniMode 主窗口迷你模式")
}

#[tauri::command]
fn set_pet_mode(app: AppHandle, pet: bool) -> Result<bool, String> {
    // 桌宠窗显隐是壳内可直接做的部分；形态切换（medallion/head/expanded）待 spike。
    if let Some(pet_win) = app.get_webview_window("pet") {
        if pet {
            let _ = pet_win.show();
        } else {
            let _ = pet_win.hide();
        }
        let _ = app.emit("erdai:pet-mode", serde_json::json!({ "pet": pet }));
        Ok(pet)
    } else {
        Err("桌宠窗口不存在（tauri.conf.json 未配置 pet 窗口）".to_string())
    }
}

#[tauri::command]
fn set_pet_display_mode(_mode: String) -> Result<String, String> {
    todo("SetPetDisplayMode 桌宠形态 medallion/head/expanded")
}

#[tauri::command]
fn set_start_in_pet_mode(_enabled: bool) -> Result<DesktopInfo, String> {
    todo("SetStartInPetMode 启动进桌宠模式（配置持久化）")
}

#[tauri::command]
fn toggle_always_on_top(app: AppHandle) -> Result<bool, String> {
    let win = app
        .get_webview_window("main")
        .ok_or("主窗口不存在".to_string())?;
    let now = win.is_always_on_top().map_err(|e| e.to_string())?;
    win.set_always_on_top(!now).map_err(|e| e.to_string())?;
    Ok(!now)
}

#[tauri::command]
fn set_foreground_sense(_enabled: bool) -> Result<DesktopInfo, String> {
    todo("SetForegroundSense 前台感知开关（平台 API 自接，spike 待验）")
}

#[tauri::command]
fn pause_foreground_sense(_minutes: u32) -> Result<DesktopInfo, String> {
    todo("PauseForegroundSense 前台感知暂停")
}

#[tauri::command]
fn get_foreground_snapshot() -> Result<serde_json::Value, String> {
    todo("GetForegroundSnapshot 前台应用快照（Win32/NSWorkspace，spike 待验）")
}

#[tauri::command]
fn read_clipboard_text() -> Result<String, String> {
    todo("ReadClipboardText 接 clipboard-manager 插件")
}

#[tauri::command]
fn read_clipboard_image() -> Result<String, String> {
    todo("ReadClipboardImage 接 clipboard-manager 插件并转 data URI")
}

#[tauri::command]
fn capture_screen_image() -> Result<String, String> {
    // TODO：xcap 截主屏 → PNG → base64 data URI。Mac 需屏幕录制授权，spike 待验。
    todo("CaptureScreenImage 接 xcap 截屏（spike 待验）")
}

#[tauri::command]
fn open_data_dir() -> Result<(), String> {
    todo("OpenDataDir 用 shell/opener 打开数据目录")
}

#[tauri::command]
fn hide_to_tray(app: AppHandle) -> Result<(), String> {
    if let Some(win) = app.get_webview_window("main") {
        win.hide().map_err(|e| e.to_string())?;
    }
    Ok(())
}

#[tauri::command]
fn minimise_window(app: AppHandle) -> Result<(), String> {
    if let Some(win) = app.get_webview_window("main") {
        win.minimize().map_err(|e| e.to_string())?;
    }
    Ok(())
}

#[tauri::command]
fn toggle_maximise_window(app: AppHandle) -> Result<bool, String> {
    let win = app
        .get_webview_window("main")
        .ok_or("主窗口不存在".to_string())?;
    if win.is_maximized().map_err(|e| e.to_string())? {
        win.unmaximize().map_err(|e| e.to_string())?;
        Ok(false)
    } else {
        win.maximize().map_err(|e| e.to_string())?;
        Ok(true)
    }
}

#[tauri::command]
fn close_window(app: AppHandle) -> Result<(), String> {
    // TODO：按 GetCloseAction 偏好决定隐藏到托盘还是退出，现先隐藏。
    hide_to_tray(app)
}

#[tauri::command]
fn show_pet_menu() -> Result<(), String> {
    todo("ShowPetMenu 桌宠右键菜单")
}

#[tauri::command]
fn get_close_action() -> Result<String, String> {
    todo("GetCloseAction 关闭偏好读取（配置持久化）")
}

#[tauri::command]
fn set_close_action(_action: String) -> Result<(), String> {
    todo("SetCloseAction 关闭偏好写入（配置持久化）")
}

#[tauri::command]
fn quit_app(app: AppHandle) {
    kill_sidecar(&app);
    app.exit(0);
}

#[tauri::command]
fn show_notification(_title: String, _body: String) -> Result<(), String> {
    todo("ShowNotification 接 notification 插件（含安静时段拦截）")
}

#[tauri::command]
fn set_quiet_hours(_enabled: bool, _start_hhmm: String, _end_hhmm: String) -> Result<bool, String> {
    todo("SetQuietHours 安静时段配置")
}

#[tauri::command]
fn set_autostart(_enabled: bool) -> Result<bool, String> {
    todo("SetAutostart 接 autostart 插件")
}

#[tauri::command]
fn test_remote_server(_remote_url: String, _remote_token: String) -> Result<serde_json::Value, String> {
    // 合并 TestRemoteServer / TestRemoteServerWithToken：token 可空。
    todo("TestRemoteServer 远程探针（健康检查+版本门禁，reqwest）")
}

#[tauri::command]
fn save_connection_mode(_mode: String, _remote_url: String) -> Result<DesktopInfo, String> {
    todo("SaveConnectionMode 连接模式持久化")
}

#[tauri::command]
fn save_remote_connection(
    _mode: String,
    _remote_url: String,
    _remote_token: String,
    _clear_token: bool,
) -> Result<DesktopInfo, String> {
    // TODO：token 进 keyring（Win DPAPI / Mac Keychain），含老版本 DPAPI 数据迁移。
    todo("SaveRemoteConnection 远程连接保存（keyring 存 token）")
}

#[tauri::command]
fn reconnect_remote_server() -> Result<DesktopInfo, String> {
    todo("ReconnectRemoteServer 远程重连")
}

// ---------------------------------------------------------------------------
// 入口：插件注册、托盘、Alt+Space 热键、sidecar 拉起
// ---------------------------------------------------------------------------

fn main() {
    // Alt+Space 快速唤起，与现 Wails 壳一致；触发后发 erdai:quick-focus 事件。
    let quick_focus = Shortcut::new(Some(Modifiers::ALT), Code::Space);

    tauri::Builder::default()
        .plugin(tauri_plugin_shell::init())
        .plugin(tauri_plugin_autostart::init(
            tauri_plugin_autostart::MacosLauncher::LaunchAgent,
            None,
        ))
        .plugin(tauri_plugin_clipboard_manager::init())
        .plugin(tauri_plugin_dialog::init())
        .plugin(tauri_plugin_notification::init())
        .plugin(tauri_plugin_window_state::Builder::default().build())
        .plugin(
            tauri_plugin_global_shortcut::Builder::new()
                .with_handler(move |app, shortcut, event| {
                    if shortcut == &quick_focus && event.state() == ShortcutState::Pressed {
                        if let Some(win) = app.get_webview_window("main") {
                            let _ = win.show();
                            let _ = win.set_focus();
                        }
                        let _ = app.emit("erdai:quick-focus", ());
                    }
                })
                .build(),
        )
        .manage(ShellState::default())
        .setup(move |app| {
            // 注册全局热键（失败不阻断启动，托盘仍可唤起）。
            let _ = app.global_shortcut().register(quick_focus);

            // 托盘：显示主窗口 / 退出。图标待补 icons/ 资源。
            let show = MenuItem::with_id(app, "show", "打开 Nisoo", true, None::<&str>)?;
            let quit = MenuItem::with_id(app, "quit", "退出", true, None::<&str>)?;
            let menu = Menu::with_items(app, &[&show, &quit])?;
            let _tray = TrayIconBuilder::new()
                .menu(&menu)
                .on_menu_event(|app, event| match event.id.as_ref() {
                    "show" => {
                        if let Some(win) = app.get_webview_window("main") {
                            let _ = win.show();
                            let _ = win.set_focus();
                        }
                    }
                    "quit" => {
                        kill_sidecar(app);
                        app.exit(0);
                    }
                    _ => {}
                })
                .build(app)?;

            // 拉起 Go Core sidecar；失败时前端应能看到明确错误而非白屏，
            // 错误上报通道（事件/状态查询）待补，暂记录到 stderr。
            if let Err(e) = spawn_sidecar(app.handle()) {
                eprintln!("[nisoo-shell] {e}");
            }
            Ok(())
        })
        .invoke_handler(tauri::generate_handler![
            get_desktop_info,
            set_mini_mode,
            set_pet_mode,
            set_pet_display_mode,
            set_start_in_pet_mode,
            toggle_always_on_top,
            set_foreground_sense,
            pause_foreground_sense,
            get_foreground_snapshot,
            read_clipboard_text,
            read_clipboard_image,
            capture_screen_image,
            open_data_dir,
            hide_to_tray,
            minimise_window,
            toggle_maximise_window,
            close_window,
            show_pet_menu,
            get_close_action,
            set_close_action,
            quit_app,
            show_notification,
            set_quiet_hours,
            set_autostart,
            test_remote_server,
            save_connection_mode,
            save_remote_connection,
            reconnect_remote_server,
        ])
        .run(tauri::generate_context!())
        .expect("nisoo 桌面壳启动失败");
}

// 事件清单（壳 → 前端，协议冻结，见 docs/desktop-bridge-protocol.md）：
// - erdai:quick-focus        Alt+Space 唤起
// - erdai:quick-screenshot   快速截屏完成，payload { image: dataUri }（待接）
// - erdai:pet-mode           桌宠模式变化，payload { pet, displayMode }
// - erdai:care-nudge         护肝提醒，payload { title, body }（待接，逻辑在 Go Core）
