//! 桌面壳轮转文件日志、Panic Hook 与脱敏诊断包导出。
//!
//! - 日志目录：`<dataDir>/logs/nisoo-shell-YYYY-MM-DD.log`（自动保留最近 7 天）
//! - 诊断包：`<dataDir>/logs/nisoo-diagnostics-YYYYMMDD-HHMMSS.txt`（零密钥脱敏，供排障直发）

use std::fs::{self, OpenOptions};
use std::io::Write;
use std::path::{Path, PathBuf};
use std::sync::{Mutex, OnceLock};

use tauri::{AppHandle, Manager};

use crate::state::{
    get_config, lock_unpoisoned, now_unix, resolve_nisoo_data_dir, rfc3339_utc, ShellState,
};

const MAX_RETAINED_LOG_DAYS: usize = 7;
const DIAGNOSTIC_TAIL_LINES: usize = 200;

static LOG_DIR: OnceLock<PathBuf> = OnceLock::new();
static LOG_WRITE_LOCK: OnceLock<Mutex<()>> = OnceLock::new();

fn log_mutex() -> &'static Mutex<()> {
    LOG_WRITE_LOCK.get_or_init(|| Mutex::new(()))
}

/// 从 RFC3339 UTC 字符串取前 10 位日期 `YYYY-MM-DD`。
fn today_utc_ymd() -> String {
    let ts = rfc3339_utc(now_unix());
    ts.get(..10).unwrap_or("1970-01-01").to_string()
}

pub fn resolve_logs_dir(app: &AppHandle) -> Result<PathBuf, String> {
    let dir = resolve_nisoo_data_dir(app)?.join("logs");
    fs::create_dir_all(&dir).map_err(|e| format!("创建日志目录失败：{e}"))?;
    Ok(dir)
}

fn prune_old_shell_logs(dir: &Path, retain: usize) {
    let Ok(entries) = fs::read_dir(dir) else {
        return;
    };
    let mut files: Vec<(String, PathBuf)> = entries
        .flatten()
        .filter_map(|e| {
            let name = e.file_name().to_string_lossy().to_string();
            if name.starts_with("nisoo-shell-") && name.ends_with(".log") {
                Some((name, e.path()))
            } else {
                None
            }
        })
        .collect();
    if files.len() <= retain {
        return;
    }
    files.sort_by(|a, b| b.0.cmp(&a.0));
    for (_, path) in files.into_iter().skip(retain) {
        let _ = fs::remove_file(path);
    }
}

fn append_log_line(dir: &Path, level: &str, message: &str) {
    let _guard = lock_unpoisoned(log_mutex());
    let file_path = dir.join(format!("nisoo-shell-{}.log", today_utc_ymd()));
    if let Ok(mut f) = OpenOptions::new()
        .create(true)
        .append(true)
        .open(&file_path)
    {
        let ts = rfc3339_utc(now_unix());
        let _ = writeln!(f, "[{ts}] [{level}] {message}");
    }
}

pub fn log_shell(level: &str, message: &str) {
    eprintln!("[nisoo-shell] [{level}] {message}");
    if let Some(dir) = LOG_DIR.get() {
        append_log_line(dir, level, message);
    }
}

pub fn init_shell_logging(app: &AppHandle) {
    if let Ok(dir) = resolve_logs_dir(app) {
        prune_old_shell_logs(&dir, MAX_RETAINED_LOG_DAYS);
        let _ = LOG_DIR.set(dir.clone());
        append_log_line(
            &dir,
            "INFO",
            &format!(
                "nisoo-desktop v{} starting (os={} arch={})",
                env!("CARGO_PKG_VERSION"),
                std::env::consts::OS,
                std::env::consts::ARCH
            ),
        );
        let prev_hook = std::panic::take_hook();
        std::panic::set_hook(Box::new(move |info| {
            let loc = info
                .location()
                .map(|l| format!("{}:{}:{}", l.file(), l.line(), l.column()))
                .unwrap_or_else(|| "unknown".to_string());
            let payload = if let Some(s) = info.payload().downcast_ref::<&str>() {
                (*s).to_string()
            } else if let Some(s) = info.payload().downcast_ref::<String>() {
                s.clone()
            } else {
                "non-string panic payload".to_string()
            };
            append_log_line(&dir, "PANIC", &format!("at {loc}: {payload}"));
            prev_hook(info);
        }));
    }
}

fn sanitize_url_for_diag(raw: &str) -> String {
    let trimmed = raw.trim();
    if trimmed.is_empty() {
        return String::new();
    }
    match tauri::Url::parse(trimmed) {
        Ok(mut u) => {
            let _ = u.set_username("");
            let _ = u.set_password(None);
            u.set_query(None);
            u.set_fragment(None);
            u.to_string()
        }
        Err(_) => "<redacted-url>".to_string(),
    }
}

fn read_recent_log_tail(dir: &Path, max_lines: usize) -> String {
    let Ok(entries) = fs::read_dir(dir) else {
        return "(no logs found)".to_string();
    };
    let mut files: Vec<(String, PathBuf)> = entries
        .flatten()
        .filter_map(|e| {
            let name = e.file_name().to_string_lossy().to_string();
            if name.starts_with("nisoo-shell-") && name.ends_with(".log") {
                Some((name, e.path()))
            } else {
                None
            }
        })
        .collect();
    files.sort_by(|a, b| b.0.cmp(&a.0));
    let Some((name, latest)) = files.into_iter().next() else {
        return "(no shell log files yet)".to_string();
    };
    let Ok(content) = fs::read_to_string(&latest) else {
        return format!("(failed to read {name})");
    };
    let lines: Vec<&str> = content.lines().collect();
    let start = lines.len().saturating_sub(max_lines);
    format!(
        "--- {} (last {} lines) ---\n{}",
        name,
        lines.len() - start,
        lines[start..].join("\n")
    )
}

pub fn open_logs_dir_internal(app: &AppHandle) -> Result<(), String> {
    let dir = resolve_logs_dir(app)?;
    #[cfg(target_os = "windows")]
    {
        std::process::Command::new("explorer")
            .arg(&dir)
            .spawn()
            .map_err(|e| format!("打开日志目录失败：{e}"))?;
    }
    #[cfg(target_os = "macos")]
    {
        std::process::Command::new("open")
            .arg(&dir)
            .spawn()
            .map_err(|e| format!("打开日志目录失败：{e}"))?;
    }
    #[cfg(all(unix, not(target_os = "macos")))]
    {
        std::process::Command::new("xdg-open")
            .arg(&dir)
            .spawn()
            .map_err(|e| format!("打开日志目录失败：{e}"))?;
    }
    Ok(())
}

pub fn export_diagnostic_bundle_internal(app: &AppHandle) -> Result<String, String> {
    let dir = resolve_logs_dir(app)?;
    let cfg = get_config(app);
    let state = app.state::<ShellState>();
    let rt = lock_unpoisoned(&state.runtime);
    let now_ts = rfc3339_utc(now_unix());
    let file_stamp = now_ts.replace(['-', ':'], "");
    let diag_path = dir.join(format!("nisoo-diagnostics-{file_stamp}.txt"));

    let mut report = String::with_capacity(4096);
    report.push_str("# Nisoo Desktop Diagnostic Bundle (Zero-Secret Sanitized)\n");
    report.push_str(&format!("generated_at: {now_ts}\n"));
    report.push_str(&format!("app_version: {}\n", env!("CARGO_PKG_VERSION")));
    report.push_str(&format!(
        "platform: {} / {}\n",
        std::env::consts::OS,
        std::env::consts::ARCH
    ));
    report.push_str(&format!("mode: {}\n", cfg.mode));
    report.push_str(&format!(
        "remote_url_sanitized: {}\n",
        sanitize_url_for_diag(&cfg.remote_url)
    ));
    report.push_str(&format!(
        "close_action: {} | mini_mode: {} | pet_mode: {}\n",
        cfg.close_action, cfg.mini_mode, cfg.pet_display_mode
    ));
    report.push_str(&format!(
        "hotkeys: focus={} (ok={}) | screenshot={} (ok={})\n",
        cfg.hotkey_focus, rt.hotkey_focus_ok, cfg.hotkey_screenshot, rt.hotkey_screenshot_ok
    ));
    report.push_str(&format!(
        "tray_ready: {} | sidecar_healthy: {} | sidecar_restarts: {}\n",
        rt.tray_ready, rt.sidecar_healthy, rt.sidecar_restart_attempts
    ));
    report.push_str(&format!(
        "remote_connected: {} | remote_version: {} | remote_latency_ms: {}\n",
        rt.remote_connected, rt.remote_version, rt.remote_latency_ms
    ));
    if !rt.remote_last_error.is_empty() {
        report.push_str(&format!("remote_last_error: {}\n", rt.remote_last_error));
    }
    drop(rt);
    report.push('\n');
    report.push_str(&read_recent_log_tail(&dir, DIAGNOSTIC_TAIL_LINES));
    report.push('\n');

    fs::write(&diag_path, report.as_bytes()).map_err(|e| format!("写入诊断包失败：{e}"))?;
    log_shell(
        "INFO",
        &format!(
            "exported sanitized diagnostic bundle: {}",
            diag_path.display()
        ),
    );
    Ok(diag_path.to_string_lossy().to_string())
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn sanitize_url_strips_userinfo_and_query_tokens() {
        let cleaned =
            sanitize_url_for_diag("https://admin:secret123@api.example.com:8443/v1?token=abc#frag");
        assert!(!cleaned.contains("secret123"));
        assert!(!cleaned.contains("token=abc"));
        assert!(cleaned.starts_with("https://api.example.com:8443/v1"));
    }
}
