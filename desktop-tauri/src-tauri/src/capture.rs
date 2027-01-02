use std::time::Duration;

use base64::{engine::general_purpose::STANDARD as BASE64, Engine as _};
use tauri::{AppHandle, Emitter, Manager};

use crate::state::SCREEN_MAX_DIMENSION;
use crate::window::{notify_raw, set_mini_mode_internal};

pub fn rgba_to_png_data_uri(
    rgba: Vec<u8>,
    width: u32,
    height: u32,
    max_dim: u32,
) -> Result<String, String> {
    let img = image::RgbaImage::from_raw(width, height, rgba)
        .ok_or_else(|| "图像像素缓冲与尺寸不匹配".to_string())?;
    let img = if max_dim > 0 && (width > max_dim || height > max_dim) {
        let scale = max_dim as f64 / width.max(height) as f64;
        let nw = ((width as f64 * scale).round() as u32).max(1);
        let nh = ((height as f64 * scale).round() as u32).max(1);
        image::imageops::resize(&img, nw, nh, image::imageops::FilterType::Triangle)
    } else {
        img
    };
    let mut png: Vec<u8> = Vec::new();
    let encoder = image::codecs::png::PngEncoder::new(&mut png);
    image::ImageEncoder::write_image(
        encoder,
        img.as_raw(),
        img.width(),
        img.height(),
        image::ExtendedColorType::Rgba8,
    )
    .map_err(|e| format!("PNG 编码失败：{e}"))?;
    Ok(format!("data:image/png;base64,{}", BASE64.encode(&png)))
}

/// xcap 截主屏（无主屏标记时取第一块），长边缩到 1600。
pub fn capture_screen_data_uri() -> Result<String, String> {
    let monitors = xcap::Monitor::all().map_err(|e| format!("枚举显示器失败：{e}"))?;
    let monitor = monitors
        .iter()
        .find(|m| m.is_primary())
        .or_else(|| monitors.first())
        .ok_or_else(|| "未找到可用显示器（无图形会话或截屏权限未授予）".to_string())?;
    let img = monitor
        .capture_image()
        .map_err(|e| format!("截屏失败（macOS 需屏幕录制授权）：{e}"))?;
    let (w, h) = (img.width(), img.height());
    rgba_to_png_data_uri(img.into_raw(), w, h, SCREEN_MAX_DIMENSION)
}

/// 快速截屏：先藏主窗避免入镜，截完进迷你窗并发 nisoo:quick-screenshot。
pub fn trigger_quick_screenshot(app: AppHandle) {
    std::thread::spawn(move || {
        let was_visible = app
            .get_webview_window("main")
            .and_then(|w| w.is_visible().ok())
            .unwrap_or(false);
        if was_visible {
            if let Some(win) = app.get_webview_window("main") {
                let _ = win.hide();
            }
            std::thread::sleep(Duration::from_millis(160));
        }
        let result = capture_screen_data_uri();
        let _ = set_mini_mode_internal(&app, true);
        match result {
            Ok(uri) if !uri.is_empty() => {
                let _ = app.emit(
                    "nisoo:quick-screenshot",
                    serde_json::json!({ "image": uri }),
                );
            }
            Ok(_) => {
                let _ = notify_raw(&app, "截屏直问失败", "未能截取屏幕画面");
            }
            Err(e) => {
                let _ = notify_raw(&app, "截屏直问失败", &e);
                let _ = app.emit(
                    "nisoo:quick-screenshot-error",
                    serde_json::json!({ "message": e }),
                );
            }
        }
    });
}
