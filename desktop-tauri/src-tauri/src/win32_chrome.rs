//! Win32 原生窗口质感桥接：
//! 1. Windows 11 Snap Layouts（悬停自定义最大化按钮触发原生分屏浮窗）
//! 2. 标题栏原生系统菜单（GetSystemMenu + TrackPopupMenu + WM_SYSCOMMAND）
//! 3. DWM 深浅标题栏/圆角/边框发丝线同步（DwmSetWindowAttribute，消除冷启动白闪）
//!
//! 非 Windows 平台提供安全的无副作用空实现。

use std::sync::Mutex;

use tauri::AppHandle;

use crate::state::lock_unpoisoned;

#[allow(dead_code)] // Retained for future Win11 Snap Layouts capture-tracking + unit tests
#[derive(Clone, Copy, Default)]
pub struct MaxButtonRect {
    pub x: f64,
    pub y: f64,
    pub width: f64,
    pub height: f64,
    pub dpr: f64,
}

#[derive(Default)]
struct ChromeState {
    max_btn: MaxButtonRect,
    pet_mode: bool,
}

static CHROME_STATE: Mutex<ChromeState> = Mutex::new(ChromeState {
    max_btn: MaxButtonRect {
        x: 0.0,
        y: 0.0,
        width: 0.0,
        height: 0.0,
        dpr: 1.0,
    },
    pet_mode: false,
});

#[allow(dead_code)] // Retained for future Win11 Snap Layouts capture-tracking + unit tests
pub fn hit_test_max_button(client_x: i32, client_y: i32, rect: MaxButtonRect) -> bool {
    if rect.width <= 0.0 || rect.height <= 0.0 {
        return false;
    }
    let dpr = if (0.5..=4.0).contains(&rect.dpr) {
        rect.dpr
    } else {
        1.0
    };
    let left = (rect.x * dpr).round() as i32;
    let top = (rect.y * dpr).round() as i32;
    let right = ((rect.x + rect.width) * dpr).round() as i32;
    let bottom = ((rect.y + rect.height) * dpr).round() as i32;
    client_x >= left && client_x < right && client_y >= top && client_y < bottom
}

pub fn clamp_rgb_byte(v: i32) -> u8 {
    v.clamp(0, 255) as u8
}

/// RGB -> Windows COLORREF (0x00BBGGRR)
pub fn rgb_to_colorref(r: u8, g: u8, b: u8) -> u32 {
    (r as u32) | ((g as u32) << 8) | ((b as u32) << 16)
}

/// 与背景色协调的 1px 柔和 DWM 窗框边框色（对齐 Go 壳 computeDwmBorderColor）。
pub fn compute_dwm_border_color(is_dark: bool, r: u8, g: u8, b: u8) -> u32 {
    let delta: i32 = if is_dark { 22 } else { -24 };
    rgb_to_colorref(
        clamp_rgb_byte(r as i32 + delta),
        clamp_rgb_byte(g as i32 + delta),
        clamp_rgb_byte(b as i32 + delta),
    )
}

pub fn set_chrome_pet_mode(pet: bool) {
    lock_unpoisoned(&CHROME_STATE).pet_mode = pet;
}

pub fn set_maximize_button_rect_internal(
    app: &AppHandle,
    x: f64,
    y: f64,
    width: f64,
    height: f64,
    dpr: f64,
) {
    let mut guard = lock_unpoisoned(&CHROME_STATE);
    if !x.is_finite()
        || !y.is_finite()
        || !width.is_finite()
        || !height.is_finite()
        || width <= 0.0
        || height <= 0.0
    {
        guard.max_btn = MaxButtonRect::default();
        return;
    }
    let clean_dpr = if dpr.is_finite() && (0.5..=4.0).contains(&dpr) {
        dpr
    } else {
        1.0
    };
    guard.max_btn = MaxButtonRect {
        x,
        y,
        width,
        height,
        dpr: clean_dpr,
    };
    drop(guard);
    // TECH-DEBT S1: Do not subclass WM_NCHITTEST -> HTMAXBUTTON here; swallowing
    // WM_NCLBUTTONDOWN without capture blocks WebView2 DOM onClick and drops WM_NCLBUTTONUP.
    // DOM button clicks go directly through toggle_maximise_window until full capture tracking is added.
    let _ = app;
}

pub fn show_window_system_menu_internal(app: &AppHandle) -> bool {
    if lock_unpoisoned(&CHROME_STATE).pet_mode {
        return false;
    }
    #[cfg(windows)]
    {
        platform::show_system_menu(app)
    }
    #[cfg(not(windows))]
    {
        let _ = app;
        false
    }
}

pub fn sync_window_appearance_internal(app: &AppHandle, is_dark: bool, r: i32, g: i32, b: i32) {
    let (rr, gg, bb) = (clamp_rgb_byte(r), clamp_rgb_byte(g), clamp_rgb_byte(b));
    #[cfg(windows)]
    platform::sync_dwm_chrome(app, is_dark, rr, gg, bb);
    #[cfg(not(windows))]
    {
        let _ = (app, is_dark, rr, gg, bb);
    }
}

#[cfg(windows)]
mod platform {
    use std::ffi::c_void;

    use tauri::{AppHandle, Manager};
    use windows::Win32::Foundation::{HWND, LPARAM, POINT, WPARAM};
    use windows::Win32::Graphics::Dwm::{
        DwmSetWindowAttribute, DWMWA_BORDER_COLOR, DWMWA_CAPTION_COLOR,
        DWMWA_USE_IMMERSIVE_DARK_MODE, DWMWA_WINDOW_CORNER_PREFERENCE, DWMWCP_ROUND,
    };
    use windows::Win32::UI::WindowsAndMessaging::{
        EnableMenuItem, GetCursorPos, GetSystemMenu, IsZoomed, PostMessageW, SetForegroundWindow,
        TrackPopupMenu, MF_BYCOMMAND, MF_ENABLED, MF_GRAYED, SC_MAXIMIZE, SC_RESTORE,
        TPM_RETURNCMD, TPM_RIGHTBUTTON, WM_SYSCOMMAND,
    };

    use super::{compute_dwm_border_color, rgb_to_colorref};

    fn main_hwnd(app: &AppHandle) -> Option<HWND> {
        let win = app.get_webview_window("main")?;
        let raw = win.hwnd().ok()?;
        Some(HWND(raw.0))
    }

    pub fn show_system_menu(app: &AppHandle) -> bool {
        let Some(hwnd) = main_hwnd(app) else {
            return false;
        };
        unsafe {
            let hmenu = GetSystemMenu(hwnd, false);
            if hmenu.0.is_null() {
                return false;
            }
            if IsZoomed(hwnd).as_bool() {
                let _ = EnableMenuItem(hmenu, SC_RESTORE, MF_BYCOMMAND | MF_ENABLED);
                let _ = EnableMenuItem(hmenu, SC_MAXIMIZE, MF_BYCOMMAND | MF_GRAYED);
            } else {
                let _ = EnableMenuItem(hmenu, SC_RESTORE, MF_BYCOMMAND | MF_GRAYED);
                let _ = EnableMenuItem(hmenu, SC_MAXIMIZE, MF_BYCOMMAND | MF_ENABLED);
            }
            let mut pt = POINT::default();
            if GetCursorPos(&mut pt).is_err() {
                return false;
            }
            let _ = SetForegroundWindow(hwnd);
            let cmd = TrackPopupMenu(
                hmenu,
                TPM_RETURNCMD | TPM_RIGHTBUTTON,
                pt.x,
                pt.y,
                Some(0),
                hwnd,
                None,
            );
            if cmd.0 != 0 {
                let _ = PostMessageW(Some(hwnd), WM_SYSCOMMAND, WPARAM(cmd.0 as usize), LPARAM(0));
            }
            true
        }
    }

    pub fn sync_dwm_chrome(app: &AppHandle, is_dark: bool, r: u8, g: u8, b: u8) {
        let Some(hwnd) = main_hwnd(app) else {
            return;
        };
        unsafe {
            let dark_val: u32 = if is_dark { 1 } else { 0 };
            let _ = DwmSetWindowAttribute(
                hwnd,
                DWMWA_USE_IMMERSIVE_DARK_MODE,
                &dark_val as *const _ as *const c_void,
                std::mem::size_of::<u32>() as u32,
            );
            let border = compute_dwm_border_color(is_dark, r, g, b);
            let _ = DwmSetWindowAttribute(
                hwnd,
                DWMWA_BORDER_COLOR,
                &border as *const _ as *const c_void,
                std::mem::size_of::<u32>() as u32,
            );
            let caption = rgb_to_colorref(r, g, b);
            let _ = DwmSetWindowAttribute(
                hwnd,
                DWMWA_CAPTION_COLOR,
                &caption as *const _ as *const c_void,
                std::mem::size_of::<u32>() as u32,
            );
            let round = DWMWCP_ROUND;
            let _ = DwmSetWindowAttribute(
                hwnd,
                DWMWA_WINDOW_CORNER_PREFERENCE,
                &round as *const _ as *const c_void,
                std::mem::size_of_val(&round) as u32,
            );
        }
    }
}
