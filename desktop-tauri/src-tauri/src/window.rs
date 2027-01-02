#[cfg(target_os = "macos")]
use tauri::menu::Submenu;
use tauri::{
    menu::{Menu, MenuItem, PredefinedMenuItem},
    AppHandle, Emitter, LogicalSize, Manager,
};
use tauri_plugin_notification::NotificationExt as _;
use tauri_plugin_shell::ShellExt;

use crate::capture::trigger_quick_screenshot;
use crate::sidecar::kill_sidecar;
use crate::state::{
    get_config, is_quiet_now, lock_unpoisoned, normalize_pet_display_mode, pet_window_dimensions,
    resolve_nisoo_data_dir, update_config, ShellState,
};
use crate::webview_mem::{resume_webview, suspend_webview_if_safe, trim_process_working_set};
use crate::win32_chrome::set_chrome_pet_mode;

pub fn show_main_window(app: &AppHandle) {
    {
        let state = app.state::<ShellState>();
        let mut rt = lock_unpoisoned(&state.runtime);
        rt.hidden_to_tray = false;
        rt.main_revealed = true;
    }
    if let Some(win) = app.get_webview_window("main") {
        resume_webview(&win);
        let _ = win.unminimize();
        let _ = win.show();
        let _ = win.set_focus();
    }
}

/// 前端首帧挂载后触发首次显窗，配合 `tauri.conf.json` 中 `visible: false` 与预注入 DWM 外观消除冷启白闪。
pub fn mark_window_ready_internal(app: &AppHandle) {
    let pet_off = get_config(app).pet_display_mode == "off";
    let should_show = {
        let state = app.state::<ShellState>();
        let mut rt = lock_unpoisoned(&state.runtime);
        let first_reveal = !rt.main_revealed;
        rt.main_revealed = true;
        first_reveal && !rt.hidden_to_tray && pet_off
    };
    if should_show {
        show_main_window(app);
    }
}

/// 按需懒建桌宠窗口（未启用桌宠时常驻 0 个额外 WebView2 渲染进程）。
fn ensure_pet_window(app: &AppHandle) -> Result<tauri::WebviewWindow, String> {
    if let Some(existing) = app.get_webview_window("pet") {
        return Ok(existing);
    }
    let win_cfg = app
        .config()
        .app
        .windows
        .iter()
        .find(|w| w.label == "pet")
        .ok_or_else(|| "桌宠窗口不存在（tauri.conf.json 未配置 pet 窗口）".to_string())?;
    let mut builder =
        tauri::WebviewWindowBuilder::from_config(app, win_cfg).map_err(|e| e.to_string())?;
    if let Ok(data_dir) = resolve_nisoo_data_dir(app) {
        let wv2_dir = data_dir.join("webview2");
        let _ = std::fs::create_dir_all(&wv2_dir);
        builder = builder.data_directory(wv2_dir);
    }
    let win = builder
        .build()
        .map_err(|e| format!("创建桌宠窗口失败：{e}"))?;
    if let Some((px, py)) = get_config(app).pet_position {
        if is_point_inside_any_monitor(&win, px, py) {
            let _ = win.set_position(tauri::PhysicalPosition::new(px, py));
        }
    }
    Ok(win)
}

fn is_point_inside_any_monitor(win: &tauri::WebviewWindow, x: i32, y: i32) -> bool {
    let Ok(monitors) = win.available_monitors() else {
        return false;
    };
    monitors.iter().any(|m| {
        let pos = m.position();
        let size = m.size();
        x >= pos.x - 40
            && y >= pos.y - 40
            && x <= pos.x + size.width as i32 - 40
            && y <= pos.y + size.height as i32 - 40
    })
}

pub fn snapshot_pet_position(app: &AppHandle) {
    if let Some(pet_win) = app.get_webview_window("pet") {
        if let Ok(pos) = pet_win.outer_position() {
            let _ = update_config(app, |cfg| {
                cfg.pet_position = Some((pos.x, pos.y));
            });
        }
    }
}

/// 退出桌宠模式时先落盘当前位置，再销毁桌宠窗口并归还物理页，释放第二套 WebView2 进程。
pub fn destroy_pet_window(app: &AppHandle) {
    if let Some(pet_win) = app.get_webview_window("pet") {
        if let Ok(pos) = pet_win.outer_position() {
            let _ = update_config(app, |cfg| {
                cfg.pet_position = Some((pos.x, pos.y));
            });
        }
        let _ = pet_win.destroy();
        trim_process_working_set();
    }
}

/// 仅应用迷你窗尺寸与置顶属性（不提前 show，供冷启阶段配合首帧防白闪显窗使用）。
pub fn apply_mini_window_geometry(app: &AppHandle) -> Result<(), String> {
    let win = app
        .get_webview_window("main")
        .ok_or_else(|| "主窗口不存在".to_string())?;
    let _ = win.set_min_size(Some(LogicalSize::new(360.0, 540.0)));
    win.set_size(LogicalSize::new(430.0, 660.0))
        .map_err(|e| e.to_string())?;
    let _ = win.set_always_on_top(true);
    Ok(())
}

pub fn hide_main_to_tray(app: &AppHandle) {
    if let Some(win) = app.get_webview_window("main") {
        let _ = win.hide();
        suspend_webview_if_safe(&win);
        trim_process_working_set();
    }
    lock_unpoisoned(&app.state::<ShellState>().runtime).hidden_to_tray = true;
}

/// 记录当前主窗尺寸为正常尺寸（迷你/桌宠切换前调用）。
pub fn snapshot_normal_size(app: &AppHandle) {
    let cfg = get_config(app);
    if cfg.mini_mode || cfg.pet_display_mode != "off" {
        return;
    }
    if let Some(win) = app.get_webview_window("main") {
        if win.is_maximized().unwrap_or(false) || win.is_fullscreen().unwrap_or(false) {
            return;
        }
        if let Ok(size) = win.inner_size() {
            let scale = win.scale_factor().unwrap_or(1.0);
            let (w, h) = (size.width as f64 / scale, size.height as f64 / scale);
            if w >= 680.0 && h >= 520.0 {
                lock_unpoisoned(&app.state::<ShellState>().runtime).normal_size = Some((w, h));
                let _ = update_config(app, |c| {
                    c.normal_size = Some((w, h));
                });
            }
        }
    }
}

fn restored_normal_size(app: &AppHandle) -> (f64, f64) {
    if let Some((w, h)) = lock_unpoisoned(&app.state::<ShellState>().runtime).normal_size {
        if w >= 680.0 && h >= 520.0 {
            return (w, h);
        }
    }
    if let Some((w, h)) = get_config(app).normal_size {
        if w >= 680.0 && h >= 520.0 {
            return (w, h);
        }
    }
    (1280.0, 800.0)
}

/// 迷你模式：主窗缩到 430x660 置顶。
pub fn set_mini_mode_internal(app: &AppHandle, mini: bool) -> Result<bool, String> {
    if mini {
        snapshot_normal_size(app);
    }
    let prev_cfg = get_config(app);
    let was_pet = prev_cfg.pet_display_mode != "off";
    let was_mini = prev_cfg.mini_mode;
    update_config(app, |cfg| {
        cfg.mini_mode = mini;
        if mini {
            cfg.pet_display_mode = "off".to_string();
        }
    })?;
    if was_pet && mini {
        set_chrome_pet_mode(false);
        destroy_pet_window(app);
        let _ = app.emit(
            "nisoo:pet-mode",
            serde_json::json!({ "pet": false, "displayMode": "off" }),
        );
    }
    let win = app
        .get_webview_window("main")
        .ok_or_else(|| "主窗口不存在".to_string())?;
    if mini {
        apply_mini_window_geometry(app)?;
    } else if was_mini || was_pet {
        let _ = win.set_always_on_top(false);
        let _ = win.set_min_size(Some(LogicalSize::new(360.0, 540.0)));
        let (w, h) = restored_normal_size(app);
        win.set_size(LogicalSize::new(w, h))
            .map_err(|e| e.to_string())?;
        let _ = win.center();
    }
    show_main_window(app);
    Ok(mini)
}

/// 桌宠形态：调桌宠窗尺寸/显隐、存配置、同步 Win32 chrome 标志并发 nisoo:pet-mode 事件。
pub fn set_pet_display_mode_internal(app: &AppHandle, mode: &str) -> Result<String, String> {
    let normalized = normalize_pet_display_mode(mode);
    let pet = normalized != "off";
    if pet {
        snapshot_normal_size(app);
    }
    update_config(app, |cfg| {
        cfg.pet_display_mode = normalized.clone();
        if pet {
            cfg.mini_mode = false;
        }
    })?;
    set_chrome_pet_mode(pet);
    if pet {
        let pet_win = ensure_pet_window(app)?;
        let base_url = lock_unpoisoned(&app.state::<ShellState>().sidecar_url).clone();
        if let Some(base) = base_url {
            let pet_url_str = format!("{}/chat?desktop=1&pet=1", base.trim_end_matches('/'));
            let needs_nav = pet_win
                .url()
                .map(|cur| !cur.as_str().starts_with(base.trim_end_matches('/')))
                .unwrap_or(true);
            if needs_nav {
                if let Ok(parsed) = pet_url_str.parse::<tauri::Url>() {
                    let _ = pet_win.navigate(parsed);
                }
            }
        }
        let (w, h) = pet_window_dimensions(&normalized);
        let _ = pet_win.set_min_size(Some(LogicalSize::new(72.0, 72.0)));
        pet_win
            .set_size(LogicalSize::new(w, h))
            .map_err(|e| e.to_string())?;
        let _ = pet_win.set_always_on_top(true);
        let _ = pet_win.show();
        hide_main_to_tray(app);
    } else {
        destroy_pet_window(app);
        show_main_window(app);
    }
    let _ = app.emit(
        "nisoo:pet-mode",
        serde_json::json!({ "pet": pet, "displayMode": normalized }),
    );
    Ok(normalized)
}

/// Alt+Space 快速快聊。
pub fn toggle_quick_chat(app: &AppHandle) {
    let cfg = get_config(app);
    let hidden = lock_unpoisoned(&app.state::<ShellState>().runtime).hidden_to_tray
        || app
            .get_webview_window("main")
            .and_then(|w| w.is_visible().ok())
            .map(|v| !v)
            .unwrap_or(false);
    if hidden {
        let _ = set_mini_mode_internal(app, true);
        let _ = app.emit("nisoo:quick-focus", serde_json::json!({ "mini": true }));
    } else if cfg.mini_mode {
        hide_main_to_tray(app);
    } else {
        let _ = set_mini_mode_internal(app, true);
        let _ = app.emit("nisoo:quick-focus", serde_json::json!({ "mini": true }));
    }
}

pub fn quit_internal(app: &AppHandle) {
    lock_unpoisoned(&app.state::<ShellState>().runtime).quitting = true;
    kill_sidecar(app);
    app.exit(0);
}

pub fn handle_close_request(app: &AppHandle) {
    match get_config(app).close_action.as_str() {
        "tray" => hide_main_to_tray(app),
        "quit" => quit_internal(app),
        _ => {
            if let Err(e) = show_close_choice_menu(app) {
                eprintln!("[nisoo-shell] 关闭选择菜单弹出失败：{e}，改为隐藏到托盘");
                hide_main_to_tray(app);
            }
        }
    }
}

fn menu_item(app: &AppHandle, id: &str, label: &str) -> Result<MenuItem<tauri::Wry>, String> {
    MenuItem::with_id(app, id, label, true, None::<&str>).map_err(|e| e.to_string())
}

pub fn build_shell_menu(app: &AppHandle) -> Result<Menu<tauri::Wry>, String> {
    let sep = PredefinedMenuItem::separator(app).map_err(|e| e.to_string())?;
    Menu::with_items(
        app,
        &[
            &menu_item(app, "show", "打开 Nisoo")?,
            &menu_item(app, "quick", "切换迷你快聊窗 (Alt+Space)")?,
            &menu_item(app, "pet-medallion", "桌宠圆章")?,
            &menu_item(app, "pet-head", "极简小头悬浮球")?,
            &menu_item(app, "pet-expanded", "桌宠展开")?,
            &menu_item(app, "pet-off", "退出桌宠模式")?,
            &menu_item(app, "screenshot", "全局截屏直问 (Alt+Shift+S)")?,
            &menu_item(app, "open-data", "打开本地数据目录")?,
            &sep,
            &menu_item(app, "hide", "隐藏到托盘")?,
            &menu_item(app, "quit", "退出 Nisoo")?,
        ],
    )
    .map_err(|e| e.to_string())
}

/// macOS 顶栏原生应用菜单（补齐 Edit 标准 Cmd+C/V/X/A/Z 快捷键与 Window 菜单，确保 macOS 一等公民质感）。
#[cfg(target_os = "macos")]
pub fn build_macos_app_menu(app: &AppHandle) -> Result<Menu<tauri::Wry>, String> {
    let app_submenu = Submenu::with_items(
        app,
        "Nisoo",
        true,
        &[
            &PredefinedMenuItem::about(app, Some("关于 Nisoo"), None).map_err(|e| e.to_string())?,
            &PredefinedMenuItem::separator(app).map_err(|e| e.to_string())?,
            &menu_item(app, "quick", "切换迷你快聊窗")?,
            &menu_item(app, "screenshot", "全局截屏直问")?,
            &menu_item(app, "open-data", "打开本地数据目录")?,
            &PredefinedMenuItem::separator(app).map_err(|e| e.to_string())?,
            &PredefinedMenuItem::hide(app, Some("隐藏 Nisoo")).map_err(|e| e.to_string())?,
            &PredefinedMenuItem::hide_others(app, Some("隐藏其他")).map_err(|e| e.to_string())?,
            &PredefinedMenuItem::show_all(app, Some("全部显示")).map_err(|e| e.to_string())?,
            &PredefinedMenuItem::separator(app).map_err(|e| e.to_string())?,
            &PredefinedMenuItem::quit(app, Some("退出 Nisoo")).map_err(|e| e.to_string())?,
        ],
    )
    .map_err(|e| e.to_string())?;

    let edit_submenu = Submenu::with_items(
        app,
        "编辑",
        true,
        &[
            &PredefinedMenuItem::undo(app, None).map_err(|e| e.to_string())?,
            &PredefinedMenuItem::redo(app, None).map_err(|e| e.to_string())?,
            &PredefinedMenuItem::separator(app).map_err(|e| e.to_string())?,
            &PredefinedMenuItem::cut(app, None).map_err(|e| e.to_string())?,
            &PredefinedMenuItem::copy(app, None).map_err(|e| e.to_string())?,
            &PredefinedMenuItem::paste(app, None).map_err(|e| e.to_string())?,
            &PredefinedMenuItem::select_all(app, None).map_err(|e| e.to_string())?,
        ],
    )
    .map_err(|e| e.to_string())?;

    let window_submenu = Submenu::with_items(
        app,
        "窗口",
        true,
        &[
            &PredefinedMenuItem::minimize(app, None).map_err(|e| e.to_string())?,
            &PredefinedMenuItem::maximize(app, None).map_err(|e| e.to_string())?,
            &PredefinedMenuItem::separator(app).map_err(|e| e.to_string())?,
            &menu_item(app, "show", "显示主窗口")?,
            &PredefinedMenuItem::close_window(app, None).map_err(|e| e.to_string())?,
        ],
    )
    .map_err(|e| e.to_string())?;

    Menu::with_items(app, &[&app_submenu, &edit_submenu, &window_submenu])
        .map_err(|e| e.to_string())
}

fn show_close_choice_menu(app: &AppHandle) -> Result<(), String> {
    let sep1 = PredefinedMenuItem::separator(app).map_err(|e| e.to_string())?;
    let sep2 = PredefinedMenuItem::separator(app).map_err(|e| e.to_string())?;
    let menu = Menu::with_items(
        app,
        &[
            &menu_item(app, "close-hide", "隐藏到托盘（后台运行）")?,
            &menu_item(app, "close-quit", "退出程序")?,
            &sep1,
            &menu_item(app, "close-always-hide", "记住选择：以后都隐藏到托盘")?,
            &menu_item(app, "close-always-quit", "记住选择：以后都退出程序")?,
            &sep2,
            &menu_item(app, "close-cancel", "取消")?,
        ],
    )
    .map_err(|e| e.to_string())?;
    let win = app
        .get_webview_window("main")
        .ok_or_else(|| "主窗口不存在".to_string())?;
    win.popup_menu(&menu).map_err(|e| e.to_string())
}

pub fn handle_menu_event(app: &AppHandle, id: &str) {
    match id {
        "show" => {
            let _ = set_mini_mode_internal(app, false);
            let _ = set_pet_display_mode_internal(app, "off");
            show_main_window(app);
        }
        "quick" => toggle_quick_chat(app),
        "pet-medallion" => {
            let _ = set_pet_display_mode_internal(app, "medallion");
        }
        "pet-head" => {
            let _ = set_pet_display_mode_internal(app, "head");
        }
        "pet-expanded" => {
            let _ = set_pet_display_mode_internal(app, "expanded");
        }
        "pet-off" => {
            let _ = set_pet_display_mode_internal(app, "off");
        }
        "screenshot" => trigger_quick_screenshot(app.clone()),
        "open-data" => {
            let _ = open_data_dir_internal(app);
        }
        "hide" | "close-hide" => hide_main_to_tray(app),
        "quit" | "close-quit" => quit_internal(app),
        "close-always-hide" => {
            let _ = update_config(app, |cfg| cfg.close_action = "tray".to_string());
            hide_main_to_tray(app);
        }
        "close-always-quit" => {
            let _ = update_config(app, |cfg| cfg.close_action = "quit".to_string());
            quit_internal(app);
        }
        _ => {}
    }
}

pub fn open_data_dir_internal(app: &AppHandle) -> Result<(), String> {
    let dir = resolve_nisoo_data_dir(app)?;
    std::fs::create_dir_all(&dir).map_err(|e| format!("创建数据目录失败：{e}"))?;
    // Shell open keeps Cargo dependencies lean without adding tauri-plugin-opener.
    #[allow(deprecated)]
    app.shell()
        .open(dir.to_string_lossy().to_string(), None)
        .map_err(|e| format!("打开数据目录失败：{e}"))
}

pub fn notify_raw(app: &AppHandle, title: &str, body: &str) -> Result<(), String> {
    app.notification()
        .builder()
        .title(title.to_string())
        .body(body.to_string())
        .show()
        .map_err(|e| format!("发送通知失败：{e}"))
}

pub fn show_notification_internal(app: &AppHandle, title: &str, body: &str) -> Result<(), String> {
    if is_quiet_now(&get_config(app)) {
        return Ok(());
    }
    notify_raw(app, title, body)?;
    let _ = app.emit(
        "nisoo:desktop-notification",
        serde_json::json!({ "title": title, "body": body }),
    );
    Ok(())
}
