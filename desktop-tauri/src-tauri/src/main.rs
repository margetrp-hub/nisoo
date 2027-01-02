//! Nisoo 桌面壳入口（Tauri 2 + Rust，模块化重构版）。
//!
//! 模块边界：
//! - `state`           配置持久化、无毒锁助手、全局复用 HTTP 客户端、时间/安静时段、DesktopInfo
//! - `remote`          远端探针、版本门禁、Keyring 密钥存储
//! - `sidecar`         Go Core sidecar 生命周期、Windows Job Object 防孤儿进程、自动指数退避自愈
//! - `win32_chrome`    Win11 Snap Layouts（HTMAXBUTTON）、原生系统菜单、DWM 深浅色/圆角/边框发丝线
//! - `assets_protocol` 2.5D 分层与贴图资产本地零回环直供协议（`nisoo-assets://`）
//! - `window`          主窗 / 迷你窗 / 桌宠窗、托盘菜单与关闭偏好
//! - `capture`         剪贴板图片与 xcap 主屏截屏 PNG 编码
//! - `foreground`      跨平台前台窗口隐私脱敏感知

#![cfg_attr(not(debug_assertions), windows_subsystem = "windows")]

mod assets_protocol;
mod capture;
mod foreground;
mod hotkeys;
mod logging;
mod remote;
mod sidecar;
mod state;
mod webview_mem;
mod win32_chrome;
mod window;

use tauri::{
    tray::{MouseButton, MouseButtonState, TrayIconBuilder, TrayIconEvent},
    AppHandle, Emitter, Manager, RunEvent, WindowEvent,
};
use tauri_plugin_autostart::ManagerExt as _;
use tauri_plugin_clipboard_manager::ClipboardExt as _;
use tauri_plugin_global_shortcut::ShortcutState;

use assets_protocol::handle_assets_protocol;
use capture::{capture_screen_data_uri, rgba_to_png_data_uri, trigger_quick_screenshot};
use foreground::{
    read_foreground_native, sanitize_foreground_window, ForegroundError, ForegroundSnapshot,
};
use hotkeys::apply_global_hotkeys;
use logging::{
    export_diagnostic_bundle_internal, init_shell_logging, log_shell, open_logs_dir_internal,
};
use remote::{
    apply_probe_result, load_remote_token, probe_remote_server, reconnect_remote_server_internal,
    save_remote_connection_internal, RemoteProbeResult,
};
use sidecar::{kill_sidecar, spawn_sidecar};
use state::{
    desktop_info, ensure_config_loaded, get_config, lock_unpoisoned, normalize_close_action,
    now_unix, parse_hhmm, resolve_nisoo_data_dir, rfc3339_utc, update_config, DesktopInfo,
    ShellState,
};
use win32_chrome::{
    set_maximize_button_rect_internal, show_window_system_menu_internal,
    sync_window_appearance_internal,
};
use window::{
    apply_mini_window_geometry, build_shell_menu, destroy_pet_window, handle_close_request,
    handle_menu_event, hide_main_to_tray, mark_window_ready_internal, open_data_dir_internal,
    quit_internal, set_mini_mode_internal, set_pet_display_mode_internal, show_main_window,
    show_notification_internal, toggle_quick_chat,
};

// ---------------------------------------------------------------------------
// Tauri Commands（snake_case，参数 camelCase 自动映射，对齐 desktopBridge.ts）
// ---------------------------------------------------------------------------

#[tauri::command]
fn get_desktop_info(app: AppHandle) -> DesktopInfo {
    desktop_info(&app)
}

#[tauri::command]
fn set_mini_mode(app: AppHandle, mini: bool) -> Result<bool, String> {
    set_mini_mode_internal(&app, mini)
}

#[tauri::command]
fn set_pet_mode(app: AppHandle, pet: bool) -> Result<bool, String> {
    let target = if pet { "medallion" } else { "off" };
    let res = set_pet_display_mode_internal(&app, target)?;
    Ok(res != "off")
}

#[tauri::command]
fn set_pet_display_mode(app: AppHandle, mode: String) -> Result<String, String> {
    set_pet_display_mode_internal(&app, &mode)
}

#[tauri::command]
fn set_start_in_pet_mode(app: AppHandle, enabled: bool) -> Result<DesktopInfo, String> {
    update_config(&app, |cfg| cfg.start_in_pet_mode = enabled)?;
    Ok(desktop_info(&app))
}

#[tauri::command]
fn toggle_always_on_top(app: AppHandle) -> Result<bool, String> {
    let win = app
        .get_webview_window("main")
        .ok_or_else(|| "主窗口不存在".to_string())?;
    let next = !win.is_always_on_top().map_err(|e| e.to_string())?;
    win.set_always_on_top(next).map_err(|e| e.to_string())?;
    Ok(next)
}

#[tauri::command]
fn set_foreground_sense(app: AppHandle, enabled: bool) -> Result<DesktopInfo, String> {
    update_config(&app, |cfg| cfg.foreground_sense_enabled = enabled)?;
    if !enabled {
        lock_unpoisoned(&app.state::<ShellState>().runtime).foreground_paused_until = None;
    }
    Ok(desktop_info(&app))
}

#[tauri::command]
fn pause_foreground_sense(app: AppHandle, minutes: i64) -> Result<DesktopInfo, String> {
    let mins = minutes.clamp(1, 24 * 60);
    let until = now_unix() + mins * 60;
    lock_unpoisoned(&app.state::<ShellState>().runtime).foreground_paused_until = Some(until);
    Ok(desktop_info(&app))
}

#[tauri::command]
fn get_foreground_snapshot(app: AppHandle) -> Result<ForegroundSnapshot, String> {
    let cfg = get_config(&app);
    if !cfg.foreground_sense_enabled {
        return Ok(ForegroundSnapshot {
            enabled: false,
            paused_until: String::new(),
            category: "disabled".to_string(),
            app_name: String::new(),
            safe_title: String::new(),
            blocked: false,
            updated_at: rfc3339_utc(now_unix()),
        });
    }
    let paused = lock_unpoisoned(&app.state::<ShellState>().runtime).foreground_paused_until;
    if let Some(until) = paused {
        if until > now_unix() {
            return Ok(ForegroundSnapshot {
                enabled: true,
                paused_until: rfc3339_utc(until),
                category: "disabled".to_string(),
                app_name: String::new(),
                safe_title: "前台感知已临时暂停".to_string(),
                blocked: false,
                updated_at: rfc3339_utc(now_unix()),
            });
        }
    }
    match read_foreground_native() {
        Ok((title, proc_path)) => Ok(sanitize_foreground_window(&title, &proc_path)),
        Err(ForegroundError::Unavailable(msg)) => Ok(ForegroundSnapshot {
            enabled: true,
            paused_until: String::new(),
            category: "idle".to_string(),
            app_name: String::new(),
            safe_title: msg,
            blocked: false,
            updated_at: rfc3339_utc(now_unix()),
        }),
        Err(ForegroundError::Fatal(msg)) => Err(msg),
    }
}

#[tauri::command]
async fn read_clipboard_text(app: AppHandle) -> Result<String, String> {
    tauri::async_runtime::spawn_blocking(move || {
        app.clipboard()
            .read_text()
            .map_err(|e| format!("读取剪贴板文本失败：{e}"))
    })
    .await
    .map_err(|e| format!("剪贴板任务失败：{e}"))?
}

#[tauri::command]
async fn read_clipboard_image(app: AppHandle) -> Result<String, String> {
    tauri::async_runtime::spawn_blocking(move || {
        let Ok(img) = app.clipboard().read_image() else {
            return Ok(String::new());
        };
        let (w, h) = (img.width(), img.height());
        rgba_to_png_data_uri(img.rgba().to_vec(), w, h, 0)
    })
    .await
    .map_err(|e| format!("剪贴板任务失败：{e}"))?
}

#[tauri::command]
async fn capture_screen_image() -> Result<String, String> {
    tauri::async_runtime::spawn_blocking(capture_screen_data_uri)
        .await
        .map_err(|e| format!("截屏任务失败：{e}"))?
}

#[tauri::command]
fn open_data_dir(app: AppHandle) -> Result<(), String> {
    open_data_dir_internal(&app)
}

#[tauri::command]
fn hide_to_tray(app: AppHandle) -> Result<(), String> {
    hide_main_to_tray(&app);
    Ok(())
}

#[tauri::command]
fn set_media_active(active: bool) {
    webview_mem::set_media_active(active);
}

#[tauri::command]
fn minimise_window(app: AppHandle) -> Result<(), String> {
    if let Some(win) = app.get_webview_window("main") {
        win.minimize().map_err(|e| e.to_string())?;
    }
    Ok(())
}

#[tauri::command]
fn start_dragging(window: tauri::WebviewWindow) -> Result<(), String> {
    window.start_dragging().map_err(|e| e.to_string())
}

#[tauri::command]
fn toggle_maximise_window(app: AppHandle) -> Result<bool, String> {
    if get_config(&app).mini_mode {
        let _ = set_mini_mode_internal(&app, false);
    }
    let win = app
        .get_webview_window("main")
        .ok_or_else(|| "主窗口不存在".to_string())?;
    if win.is_fullscreen().unwrap_or(false) {
        let _ = win.set_fullscreen(false);
    }
    if win.is_maximized().map_err(|e| e.to_string())? {
        win.unmaximize().map_err(|e| e.to_string())?;
        Ok(false)
    } else {
        win.maximize().map_err(|e| e.to_string())?;
        Ok(true)
    }
}

#[tauri::command]
fn set_maximize_button_rect(app: AppHandle, x: f64, y: f64, width: f64, height: f64, dpr: f64) {
    set_maximize_button_rect_internal(&app, x, y, width, height, dpr);
}

#[tauri::command]
fn show_window_system_menu(app: AppHandle) -> bool {
    show_window_system_menu_internal(&app)
}

#[tauri::command]
fn sync_window_appearance(app: AppHandle, is_dark: bool, r: i32, g: i32, b: i32) {
    sync_window_appearance_internal(&app, is_dark, r, g, b);
    let rgb = [
        win32_chrome::clamp_rgb_byte(r),
        win32_chrome::clamp_rgb_byte(g),
        win32_chrome::clamp_rgb_byte(b),
    ];
    let cur = get_config(&app);
    if cur.last_appearance_dark != is_dark || cur.last_appearance_rgb != rgb {
        let _ = update_config(&app, |cfg| {
            cfg.last_appearance_dark = is_dark;
            cfg.last_appearance_rgb = rgb;
        });
    }
}

#[tauri::command]
fn mark_window_ready(app: AppHandle) {
    mark_window_ready_internal(&app);
}

#[tauri::command]
fn close_window(app: AppHandle) -> Result<(), String> {
    handle_close_request(&app);
    Ok(())
}

#[tauri::command]
fn show_pet_menu(app: AppHandle) -> Result<(), String> {
    let menu = build_shell_menu(&app)?;
    let target = app
        .get_webview_window("pet")
        .filter(|w| w.is_visible().unwrap_or(false))
        .or_else(|| app.get_webview_window("main"))
        .ok_or_else(|| "无可用窗口弹出菜单".to_string())?;
    target.popup_menu(&menu).map_err(|e| e.to_string())
}

#[tauri::command]
fn get_close_action(app: AppHandle) -> String {
    normalize_close_action(&get_config(&app).close_action)
}

#[tauri::command]
fn set_close_action(app: AppHandle, action: String) -> Result<(), String> {
    let normalized = normalize_close_action(&action);
    update_config(&app, |cfg| cfg.close_action = normalized)?;
    Ok(())
}

#[tauri::command]
fn quit_app(app: AppHandle) {
    quit_internal(&app);
}

#[tauri::command]
fn show_notification(app: AppHandle, title: String, body: String) -> Result<(), String> {
    show_notification_internal(&app, &title, &body)
}

#[tauri::command]
fn set_quiet_hours(
    app: AppHandle,
    enabled: bool,
    start_hhmm: String,
    end_hhmm: String,
) -> Result<bool, String> {
    for (label, value) in [("开始", &start_hhmm), ("结束", &end_hhmm)] {
        if !value.trim().is_empty() && parse_hhmm(value).is_none() {
            return Err(format!(
                "安静时段{label}时间格式无效（应为 HH:MM）：{value}"
            ));
        }
    }
    update_config(&app, |cfg| {
        cfg.quiet_hours_enabled = enabled;
        if !start_hhmm.trim().is_empty() {
            cfg.quiet_start = start_hhmm.trim().to_string();
        }
        if !end_hhmm.trim().is_empty() {
            cfg.quiet_end = end_hhmm.trim().to_string();
        }
    })?;
    Ok(enabled)
}

#[tauri::command]
fn set_autostart(app: AppHandle, enabled: bool) -> Result<bool, String> {
    let manager = app.autolaunch();
    if enabled {
        manager
            .enable()
            .map_err(|e| format!("启用自启动失败：{e}"))?;
    } else {
        manager
            .disable()
            .map_err(|e| format!("禁用自启动失败：{e}"))?;
    }
    manager
        .is_enabled()
        .map_err(|e| format!("读取自启动状态失败：{e}"))
}

#[tauri::command]
fn set_desktop_hotkeys(
    app: AppHandle,
    focus: String,
    screenshot: String,
) -> Result<DesktopInfo, String> {
    let prev = get_config(&app);
    let (focus_norm, shot_norm, focus_ok, shot_ok) =
        match apply_global_hotkeys(&app, &focus, &screenshot) {
            Ok(res) => res,
            Err(err) => {
                let _ = apply_global_hotkeys(&app, &prev.hotkey_focus, &prev.hotkey_screenshot);
                return Err(err);
            }
        };
    update_config(&app, |cfg| {
        cfg.hotkey_focus = focus_norm;
        cfg.hotkey_screenshot = shot_norm;
    })?;
    if !focus_ok || !shot_ok {
        let mut failed = Vec::new();
        if !focus_ok {
            failed.push("呼出迷你窗热键被占用");
        }
        if !shot_ok {
            failed.push("全局截屏热键被占用");
        }
        return Err(format!("已保存，但注册冲突：{}", failed.join("、")));
    }
    Ok(desktop_info(&app))
}

#[tauri::command]
fn open_logs_dir(app: AppHandle) -> Result<(), String> {
    open_logs_dir_internal(&app)
}

#[tauri::command]
fn export_diagnostic_bundle(app: AppHandle) -> Result<String, String> {
    export_diagnostic_bundle_internal(&app)
}

#[tauri::command]
async fn test_remote_server(
    remote_url: String,
    remote_token: String,
) -> Result<RemoteProbeResult, String> {
    let effective = if remote_token.trim().is_empty() {
        load_remote_token().unwrap_or_default()
    } else {
        remote_token
    };
    Ok(probe_remote_server(&remote_url, &effective).await)
}

#[tauri::command]
async fn save_connection_mode(
    app: AppHandle,
    mode: String,
    remote_url: String,
) -> Result<DesktopInfo, String> {
    save_remote_connection_internal(&app, &mode, &remote_url, "", false).await
}

#[tauri::command]
async fn save_remote_connection(
    app: AppHandle,
    mode: String,
    remote_url: String,
    remote_token: String,
    clear_token: bool,
) -> Result<DesktopInfo, String> {
    save_remote_connection_internal(&app, &mode, &remote_url, &remote_token, clear_token).await
}

#[tauri::command]
async fn reconnect_remote_server(app: AppHandle) -> Result<DesktopInfo, String> {
    reconnect_remote_server_internal(&app).await
}

// ---------------------------------------------------------------------------
// 入口
// ---------------------------------------------------------------------------

fn main() {
    webview_mem::configure_rich_interactive_profile();

    let mut builder = tauri::Builder::default()
        .plugin(tauri_plugin_single_instance::init(|app, _args, _cwd| {
            show_main_window(app);
        }))
        .manage(ShellState::default())
        .register_uri_scheme_protocol("nisoo-assets", handle_assets_protocol)
        .plugin(tauri_plugin_autostart::init(
            tauri_plugin_autostart::MacosLauncher::LaunchAgent,
            None,
        ))
        .plugin(tauri_plugin_clipboard_manager::init())
        .plugin(tauri_plugin_dialog::init())
        .plugin(
            tauri_plugin_global_shortcut::Builder::new()
                .with_handler(move |app, shortcut, event| {
                    if event.state() != ShortcutState::Pressed {
                        return;
                    }
                    let (active_focus, active_shot) = {
                        let state = app.state::<ShellState>();
                        let rt = lock_unpoisoned(&state.runtime);
                        (rt.active_focus_shortcut, rt.active_screenshot_shortcut)
                    };
                    if active_focus.as_ref() == Some(shortcut) {
                        toggle_quick_chat(app);
                    } else if active_shot.as_ref() == Some(shortcut) {
                        trigger_quick_screenshot(app.clone());
                    }
                })
                .build(),
        )
        .plugin(tauri_plugin_notification::init())
        .plugin(tauri_plugin_shell::init());
    // Signed release builds inject the minisign public key via NISOO_TAURI_UPDATER_PUBKEY.
    // Dev and unsigned preview builds skip registering updater instead of using a placeholder key.
    if let Some(pubkey) =
        option_env!("NISOO_TAURI_UPDATER_PUBKEY").filter(|key| !key.trim().is_empty())
    {
        builder = builder.plugin(tauri_plugin_updater::Builder::new().pubkey(pubkey).build());
    }
    let app = builder
        .plugin(
            tauri_plugin_window_state::Builder::new()
                // 排除 VISIBLE，避免 window-state 在前端首帧绘制前强制 show 导致白闪。
                .with_state_flags(
                    tauri_plugin_window_state::StateFlags::all()
                        .difference(tauri_plugin_window_state::StateFlags::VISIBLE),
                )
                .build(),
        )
        .on_menu_event(|app, event| handle_menu_event(app, event.id().as_ref()))
        .on_window_event(|window, event| match event {
            WindowEvent::CloseRequested { api, .. } if window.label() == "main" => {
                let app = window.app_handle().clone();
                let quitting = lock_unpoisoned(&app.state::<ShellState>().runtime).quitting;
                if !quitting {
                    api.prevent_close();
                    handle_close_request(&app);
                }
            }
            WindowEvent::Focused(focused) if window.label() == "main" => {
                let _ = window.emit(
                    "nisoo:window-focus",
                    serde_json::json!({ "focused": *focused }),
                );
            }
            WindowEvent::Moved(_) if window.label() == "pet" => {
                window::snapshot_pet_position(window.app_handle());
            }
            _ => {}
        })
        .setup(move |app| {
            let handle = app.handle().clone();
            // Create main window with WebView2 user-data anchored inside Nisoo's canonical data dir
            // (so %LOCALAPPDATA%\Nisoo holds both SQLite and WebView2 state, and NISOO_DATA_DIR isolates tests).
            // The "pet" window is created lazily on demand in window::ensure_pet_window so idle users never pay
            // for a second WebView2 renderer process.
            let wv2_dir = resolve_nisoo_data_dir(&handle)
                .map(|d| d.join("webview2"))
                .ok();
            if let Some(ref dir) = wv2_dir {
                let _ = std::fs::create_dir_all(dir);
            }
            for win_cfg in app.config().app.windows.iter() {
                if win_cfg.label == "pet" {
                    continue;
                }
                if handle.get_webview_window(&win_cfg.label).is_none() {
                    let mut builder = tauri::WebviewWindowBuilder::from_config(&handle, win_cfg)?;
                    if let Some(ref dir) = wv2_dir {
                        builder = builder.data_directory(dir.clone());
                    }
                    #[cfg(target_os = "macos")]
                    if win_cfg.label == "main" {
                        builder = builder
                            .decorations(true)
                            .title_bar_style(tauri::TitleBarStyle::Overlay)
                            .hidden_title(true);
                    }
                    builder.build()?;
                }
            }
            #[cfg(target_os = "macos")]
            if let Ok(app_menu) = window::build_macos_app_menu(&handle) {
                let _ = app.set_menu(app_menu);
            }
            init_shell_logging(&handle);
            ensure_config_loaded(&handle);
            let cfg = get_config(&handle);
            // 主窗尚处于 visible=false 阶段先按上次持久化外观同步 DWM 边框与标题栏色，彻底消除深/浅色冷启首帧闪烁。
            sync_window_appearance_internal(
                &handle,
                cfg.last_appearance_dark,
                cfg.last_appearance_rgb[0] as i32,
                cfg.last_appearance_rgb[1] as i32,
                cfg.last_appearance_rgb[2] as i32,
            );
            #[cfg(unix)]
            {
                let sig_handle = handle.clone();
                tauri::async_runtime::spawn(async move {
                    use tokio::signal::unix::{signal, SignalKind};
                    let mut term = signal(SignalKind::terminate()).ok();
                    let mut int = signal(SignalKind::interrupt()).ok();
                    tokio::select! {
                        _ = async { if let Some(s) = term.as_mut() { s.recv().await; } } => {}
                        _ = async { if let Some(s) = int.as_mut() { s.recv().await; } } => {}
                    }
                    kill_sidecar(&sig_handle);
                    sig_handle.exit(0);
                });
            }

            let _ = apply_global_hotkeys(&handle, &cfg.hotkey_focus, &cfg.hotkey_screenshot);

            let tray_tip = format!(
                "Nisoo · {} 呼出 · {} 截屏",
                cfg.hotkey_focus, cfg.hotkey_screenshot
            );
            match build_shell_menu(&handle) {
                Ok(menu) => {
                    let mut tray_builder = TrayIconBuilder::new()
                        .menu(&menu)
                        .show_menu_on_left_click(false)
                        .tooltip(&tray_tip)
                        .on_tray_icon_event(|tray, event| {
                            if let TrayIconEvent::Click {
                                button: MouseButton::Left,
                                button_state: MouseButtonState::Up,
                                ..
                            } = event
                            {
                                show_main_window(tray.app_handle());
                            }
                        });
                    if let Some(icon) = app.default_window_icon().cloned() {
                        tray_builder = tray_builder.icon(icon);
                    }
                    let tray = tray_builder.build(app);
                    match tray {
                        Ok(_) => {
                            lock_unpoisoned(&handle.state::<ShellState>().runtime).tray_ready =
                                true;
                        }
                        Err(e) => eprintln!("[nisoo-shell] 托盘创建失败：{e}"),
                    }
                }
                Err(e) => eprintln!("[nisoo-shell] 托盘菜单构建失败：{e}"),
            }

            if cfg.start_in_pet_mode {
                let mode = if cfg.pet_display_mode != "off" {
                    cfg.pet_display_mode.clone()
                } else {
                    "medallion".to_string()
                };
                if let Err(e) = set_pet_display_mode_internal(&handle, &mode) {
                    eprintln!("[nisoo-shell] 启动进桌宠失败：{e}");
                    show_main_window(&handle);
                }
            } else {
                if cfg.pet_display_mode != "off" {
                    let _ = update_config(&handle, |c| c.pet_display_mode = "off".to_string());
                }
                destroy_pet_window(&handle);
                if cfg.mini_mode {
                    let _ = apply_mini_window_geometry(&handle);
                }
                // 默认等待前端首帧调用 mark_window_ready 显窗；1800ms 兜底确保异常场景绝不卡死在不可见状态。
                let fallback_handle = handle.clone();
                tauri::async_runtime::spawn(async move {
                    tokio::time::sleep(std::time::Duration::from_millis(1800)).await;
                    let pet_off = get_config(&fallback_handle).pet_display_mode == "off";
                    let should_reveal = {
                        let state = fallback_handle.state::<ShellState>();
                        let rt = lock_unpoisoned(&state.runtime);
                        !rt.main_revealed && !rt.hidden_to_tray && pet_off
                    };
                    if should_reveal {
                        show_main_window(&fallback_handle);
                    }
                });
            }

            if cfg.mode == "remote" && !cfg.remote_url.trim().is_empty() {
                let handle2 = handle.clone();
                let url = cfg.remote_url.clone();
                tauri::async_runtime::spawn(async move {
                    let token = load_remote_token().unwrap_or_default();
                    let probe = probe_remote_server(&url, &token).await;
                    apply_probe_result(&handle2, &probe);
                });
            } else if let Err(e) = spawn_sidecar(&handle) {
                log_shell("ERROR", &e);
                *lock_unpoisoned(&handle.state::<ShellState>().sidecar_error) = Some(e.clone());
                let _ = handle.emit("nisoo:sidecar-error", serde_json::json!({ "message": e }));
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
            set_media_active,
            minimise_window,
            start_dragging,
            toggle_maximise_window,
            set_maximize_button_rect,
            show_window_system_menu,
            sync_window_appearance,
            mark_window_ready,
            close_window,
            show_pet_menu,
            get_close_action,
            set_close_action,
            quit_app,
            show_notification,
            set_quiet_hours,
            set_autostart,
            set_desktop_hotkeys,
            open_logs_dir,
            export_diagnostic_bundle,
            test_remote_server,
            save_connection_mode,
            save_remote_connection,
            reconnect_remote_server,
        ])
        .build(tauri::generate_context!())
        .expect("nisoo 桌面壳启动失败");

    app.run(|app, event| match event {
        RunEvent::Exit => {
            kill_sidecar(app);
        }
        #[cfg(target_os = "macos")]
        RunEvent::Reopen {
            has_visible_windows: false,
            ..
        } => {
            show_main_window(app);
        }
        _ => {}
    });
}

#[cfg(test)]
mod tests {
    use super::foreground::sanitize_foreground_window;
    use super::remote::{normalize_http_base_url, semver_less_than};
    use super::sidecar::{extract_local_port, parse_ready_banner_line, port_from_url};
    use super::state::{
        lock_unpoisoned, normalize_close_action, normalize_pet_display_mode, parse_hhmm,
        pet_window_dimensions, rfc3339_utc, ShellConfig,
    };
    use super::win32_chrome::{
        compute_dwm_border_color, hit_test_max_button, rgb_to_colorref, MaxButtonRect,
    };
    use std::sync::Mutex;

    #[test]
    fn rfc3339_known_instants() {
        assert_eq!(rfc3339_utc(0), "1970-01-01T00:00:00Z");
        assert_eq!(rfc3339_utc(1_767_225_600), "2026-01-01T00:00:00Z");
    }

    #[test]
    fn quiet_hours_parse_and_wrap() {
        assert_eq!(parse_hhmm("23:30"), Some(23 * 60 + 30));
        assert_eq!(parse_hhmm("24:00"), None);
        assert_eq!(parse_hhmm("7:5x"), None);
    }

    #[test]
    fn sanitize_blocks_privacy_and_classifies() {
        let blocked = sanitize_foreground_window("Sign in - 1Password", "1Password.exe");
        assert!(blocked.blocked);
        assert_eq!(blocked.category, "privacy_shielded");
        assert_eq!(blocked.safe_title, "[隐私已屏蔽]");

        let coding = sanitize_foreground_window("main.go - VS Code", "/usr/bin/code");
        assert_eq!(coding.category, "coding");
        assert_eq!(coding.app_name, "VS Code");

        let idle = sanitize_foreground_window("", "");
        assert_eq!(idle.category, "idle");
    }

    #[test]
    fn ready_banner_and_port_extraction() {
        let line = r#"noise NISOO_DESKTOP_READY:{"ready":true,"adminUrl":"http://127.0.0.1:43123","coreUrl":"http://127.0.0.1:43124","bootPath":"/chat?desktop=1","version":"2026.1229.1"}"#;
        let info = parse_ready_banner_line(line).expect("banner");
        assert_eq!(port_from_url(&info.admin_url), Some(43123));
        assert_eq!(
            extract_local_port("listening on http://127.0.0.1:8080/x"),
            Some(8080)
        );
        assert_eq!(extract_local_port("no port here"), None);
    }

    #[test]
    fn calver_semver_and_url_normalize() {
        assert!(semver_less_than("1.4.3", "2026.1229.1"));
        assert!(semver_less_than("2026.1229.1", "2026.1229.2"));
        assert!(!semver_less_than("v2026.1229.1", "2026.1229.1"));
        assert_eq!(
            normalize_http_base_url("https://example.com/").unwrap(),
            "https://example.com"
        );
        assert!(normalize_http_base_url("ftp://example.com").is_err());
        assert!(normalize_http_base_url("").is_err());
    }

    #[test]
    fn config_defaults_and_normalizers() {
        let cfg = ShellConfig::default();
        assert_eq!(cfg.close_action, "ask");
        assert_eq!(cfg.quiet_start, "23:30");
        assert_eq!(normalize_pet_display_mode("head"), "head");
        assert_eq!(normalize_pet_display_mode("bogus"), "off");
        assert_eq!(normalize_close_action("tray"), "tray");
        assert_eq!(normalize_close_action("bogus"), "ask");
        assert_eq!(pet_window_dimensions("expanded"), (248.0, 316.0));
    }

    #[test]
    fn win32_chrome_hit_test_and_colorref() {
        let rect = MaxButtonRect {
            x: 100.0,
            y: 0.0,
            width: 46.0,
            height: 32.0,
            dpr: 1.5,
        };
        assert!(hit_test_max_button(180, 20, rect));
        assert!(!hit_test_max_button(140, 20, rect));
        assert_eq!(rgb_to_colorref(0x12, 0x34, 0x56), 0x0056_3412);
        assert_eq!(
            compute_dwm_border_color(true, 20, 20, 20),
            rgb_to_colorref(42, 42, 42)
        );
        assert_eq!(
            compute_dwm_border_color(false, 250, 250, 250),
            rgb_to_colorref(226, 226, 226)
        );
    }

    #[test]
    fn lock_unpoisoned_recovers_after_panic() {
        let m = Mutex::new(41);
        let _ = std::panic::catch_unwind(std::panic::AssertUnwindSafe(|| {
            let mut g = m.lock().unwrap();
            *g = 42;
            panic!("simulated thread panic");
        }));
        assert_eq!(*lock_unpoisoned(&m), 42);
    }
}
