use std::collections::VecDeque;
use std::path::PathBuf;
use std::sync::{Mutex, MutexGuard, OnceLock};
use std::time::{Duration, SystemTime, UNIX_EPOCH};

use serde::{Deserialize, Serialize};
use tauri::{AppHandle, Manager};
use tauri_plugin_autostart::ManagerExt as _;

use crate::remote::has_remote_token;

/// 远程 API 协议代际上限，与 Go 壳 desktopAPICompatVersion 一致。
pub const API_COMPAT_VERSION: i64 = 2;
/// keyring service 名（Win DPAPI / Mac Keychain / Linux Secret Service）。
pub const KEYRING_SERVICE: &str = "nisoo-desktop";
pub const KEYRING_USER: &str = "remote-token";
/// Go Core 就绪横幅前缀（kernel.go readyBannerPrefix）。
pub const READY_BANNER_PREFIX: &str = "NISOO_DESKTOP_READY:";
/// 截屏长边上限，与 Go 壳 defaultDesktopScreenMaxDimension 一致。
pub const SCREEN_MAX_DIMENSION: u32 = 1600;

/// 无毒锁安全加锁助手：即便其他线程曾发生 panic，也能恢复内部数据而不连锁崩溃。
#[inline]
pub fn lock_unpoisoned<T>(m: &Mutex<T>) -> MutexGuard<'_, T> {
    m.lock().unwrap_or_else(|poisoned| poisoned.into_inner())
}

/// 进程级复用 HTTP 客户端（健康探活 / 远程探测共用 TLS 与连接池，避免反复初始化）。
pub fn shared_http_client() -> &'static reqwest::Client {
    static CLIENT: OnceLock<reqwest::Client> = OnceLock::new();
    CLIENT.get_or_init(|| {
        reqwest::Client::builder()
            .connect_timeout(Duration::from_secs(3))
            .timeout(Duration::from_secs(5))
            .pool_idle_timeout(Duration::from_secs(30))
            .user_agent(format!("nisoo-desktop/{}", env!("CARGO_PKG_VERSION")))
            .build()
            .unwrap_or_else(|_| reqwest::Client::new())
    })
}

pub fn is_zero_i64(v: &i64) -> bool {
    *v == 0
}

// ---------------------------------------------------------------------------
// 配置持久化：app_config_dir/shell-config.json
// ---------------------------------------------------------------------------

fn default_appearance_dark() -> bool {
    true
}

fn default_appearance_rgb() -> [u8; 3] {
    [16, 20, 29]
}

fn default_hotkey_focus() -> String {
    "Alt+Space".to_string()
}

fn default_hotkey_screenshot() -> String {
    "Alt+Shift+S".to_string()
}

#[derive(Serialize, Deserialize, Clone)]
#[serde(default, rename_all = "camelCase")]
pub struct ShellConfig {
    /// 关闭偏好：ask | tray | quit
    pub close_action: String,
    pub quiet_hours_enabled: bool,
    pub quiet_start: String,
    pub quiet_end: String,
    pub start_in_pet_mode: bool,
    /// off | medallion | head | expanded
    pub pet_display_mode: String,
    pub foreground_sense_enabled: bool,
    /// local | remote
    pub mode: String,
    pub remote_url: String,
    pub remote_edition: String,
    pub pro_sync_contract: String,
    pub remote_capabilities: Vec<String>,
    pub mini_mode: bool,
    /// 上次同步的窗口深浅色与宿主底色，供冷启 visible=false 阶段零白闪/零暗边预注入 DWM 外观
    #[serde(default = "default_appearance_dark")]
    pub last_appearance_dark: bool,
    #[serde(default = "default_appearance_rgb")]
    pub last_appearance_rgb: [u8; 3],
    /// 退出迷你/桌宠前持久化的正常窗口逻辑尺寸，跨重启保留
    #[serde(default)]
    pub normal_size: Option<(f64, f64)>,
    /// 桌宠窗口上次物理坐标，懒重建时恢复
    #[serde(default)]
    pub pet_position: Option<(i32, i32)>,
    /// 可自定义全局热键（默认 Alt+Space / Alt+Shift+S）
    #[serde(default = "default_hotkey_focus")]
    pub hotkey_focus: String,
    #[serde(default = "default_hotkey_screenshot")]
    pub hotkey_screenshot: String,
}

impl Default for ShellConfig {
    fn default() -> Self {
        Self {
            close_action: "ask".to_string(),
            quiet_hours_enabled: false,
            quiet_start: "23:30".to_string(),
            quiet_end: "07:30".to_string(),
            start_in_pet_mode: false,
            pet_display_mode: "off".to_string(),
            foreground_sense_enabled: false,
            mode: "local".to_string(),
            remote_url: String::new(),
            remote_edition: String::new(),
            pro_sync_contract: String::new(),
            remote_capabilities: Vec::new(),
            mini_mode: false,
            last_appearance_dark: default_appearance_dark(),
            last_appearance_rgb: default_appearance_rgb(),
            normal_size: None,
            pet_position: None,
            hotkey_focus: default_hotkey_focus(),
            hotkey_screenshot: default_hotkey_screenshot(),
        }
    }
}

pub fn normalize_close_action(action: &str) -> String {
    match action.trim() {
        "tray" | "quit" => action.trim().to_string(),
        _ => "ask".to_string(),
    }
}

pub fn normalize_pet_display_mode(mode: &str) -> String {
    match mode.trim().to_lowercase().as_str() {
        "medallion" | "pet" | "compact" => "medallion",
        "head" | "orb" | "mini_head" => "head",
        "expanded" | "chat" => "expanded",
        _ => "off",
    }
    .to_string()
}

pub fn normalize_mode(mode: &str) -> String {
    match mode.trim().to_lowercase().as_str() {
        "remote" | "server_desktop_pro" => "remote",
        _ => "local",
    }
    .to_string()
}

pub fn deployment_mode_for(mode: &str) -> &'static str {
    if normalize_mode(mode) == "remote" {
        "server_desktop_pro"
    } else {
        "desktop_standalone"
    }
}

/// 桌宠窗尺寸，与 Go 壳 petWindowDimensions 一致。
pub fn pet_window_dimensions(mode: &str) -> (f64, f64) {
    match mode {
        "head" => (88.0, 88.0),
        "expanded" => (248.0, 316.0),
        _ => (156.0, 156.0),
    }
}

// ---------------------------------------------------------------------------
// 全局状态
// ---------------------------------------------------------------------------

#[derive(Default)]
pub struct RuntimeState {
    pub main_revealed: bool,
    pub hidden_to_tray: bool,
    pub quitting: bool,
    pub tray_ready: bool,
    pub hotkey_focus_ok: bool,
    pub hotkey_screenshot_ok: bool,
    pub active_focus_shortcut: Option<tauri_plugin_global_shortcut::Shortcut>,
    pub active_screenshot_shortcut: Option<tauri_plugin_global_shortcut::Shortcut>,
    /// 迷你/桌宠前的正常窗口尺寸（逻辑像素），退出时恢复。
    pub normal_size: Option<(f64, f64)>,
    pub foreground_paused_until: Option<i64>, // unix 秒
    pub has_remote_token: Option<bool>,
    pub remote_connected: bool,
    pub remote_version: String,
    pub remote_latency_ms: i64,
    pub remote_last_error: String,
    pub remote_last_checked: Option<i64>, // unix 秒
    pub auth_required: bool,
    pub auth_verified: bool,
    pub sidecar_healthy: bool,
    pub sidecar_health_started: bool,
    pub sidecar_restart_attempts: u8,
}

#[derive(Default)]
pub struct ShellState {
    pub sidecar: Mutex<Option<tauri_plugin_shell::process::CommandChild>>,
    pub sidecar_port: Mutex<Option<u16>>,
    pub sidecar_url: Mutex<Option<String>>,
    pub sidecar_error: Mutex<Option<String>>,
    pub sidecar_stderr_tail: Mutex<VecDeque<String>>,
    pub config: Mutex<ShellConfig>,
    pub config_path: Mutex<Option<PathBuf>>,
    pub runtime: Mutex<RuntimeState>,
}

/// 解析与 Go Core / 原桌面版一致的数据根目录，保证本地数据库无缝继承：
/// 1. 环境变量 NISOO_DATA_DIR / ERDAI_DATA_DIR（便于测试隔离）
/// 2. Windows: %LOCALAPPDATA%\Nisoo（仅当 Nisoo 不存在且旧 ErDai 存在时兼容 ErDai）
/// 3. macOS: ~/Library/Application Support/Nisoo；Linux: $XDG_DATA_HOME/nisoo
/// 4. 兜底回退 Tauri app_data_dir()
pub fn resolve_nisoo_data_dir(app: &AppHandle) -> Result<PathBuf, String> {
    for key in ["NISOO_DATA_DIR", "ERDAI_DATA_DIR"] {
        if let Ok(raw) = std::env::var(key) {
            let trimmed = raw.trim();
            if !trimmed.is_empty() {
                return Ok(PathBuf::from(trimmed));
            }
        }
    }
    #[cfg(windows)]
    {
        if let Ok(local_app) = std::env::var("LOCALAPPDATA") {
            let trimmed = local_app.trim();
            if !trimmed.is_empty() {
                let base = PathBuf::from(trimmed);
                let primary = base.join("Nisoo");
                let legacy = base.join("ErDai");
                if primary.exists() || !legacy.exists() {
                    return Ok(primary);
                }
                return Ok(legacy);
            }
        }
    }
    #[cfg(target_os = "macos")]
    {
        if let Ok(home) = std::env::var("HOME") {
            let trimmed = home.trim();
            if !trimmed.is_empty() {
                let base = PathBuf::from(trimmed).join("Library/Application Support");
                let primary = base.join("Nisoo");
                let legacy = base.join("ErDai");
                if primary.exists() || !legacy.exists() {
                    return Ok(primary);
                }
                return Ok(legacy);
            }
        }
    }
    #[cfg(target_os = "linux")]
    {
        let base = std::env::var("XDG_DATA_HOME")
            .ok()
            .filter(|s| !s.trim().is_empty())
            .map(PathBuf::from)
            .or_else(|| {
                std::env::var("HOME")
                    .ok()
                    .filter(|s| !s.trim().is_empty())
                    .map(|h| PathBuf::from(h).join(".local/share"))
            });
        if let Some(base) = base {
            let primary = base.join("nisoo");
            let legacy = base.join("erdai");
            if primary.exists() || !legacy.exists() {
                return Ok(primary);
            }
            return Ok(legacy);
        }
    }
    app.path()
        .app_data_dir()
        .map_err(|e| format!("无法定位数据目录：{e}"))
}

fn config_path(app: &AppHandle) -> Result<PathBuf, String> {
    let dir = resolve_nisoo_data_dir(app)?;
    Ok(dir.join("shell-config.json"))
}

/// 首次调用时从磁盘载入配置（setup 阶段也会先调一次）。
pub fn ensure_config_loaded(app: &AppHandle) {
    let state = app.state::<ShellState>();
    if lock_unpoisoned(&state.config_path).is_some() {
        return;
    }
    let Ok(path) = config_path(app) else {
        return;
    };
    if let Ok(raw) = std::fs::read_to_string(&path) {
        if let Ok(mut cfg) = serde_json::from_str::<ShellConfig>(&raw) {
            cfg.close_action = normalize_close_action(&cfg.close_action);
            cfg.pet_display_mode = normalize_pet_display_mode(&cfg.pet_display_mode);
            cfg.mode = normalize_mode(&cfg.mode);
            if cfg.quiet_start.trim().is_empty() {
                cfg.quiet_start = "23:30".to_string();
            }
            if cfg.quiet_end.trim().is_empty() {
                cfg.quiet_end = "07:30".to_string();
            }
            *lock_unpoisoned(&state.config) = cfg;
        } else {
            eprintln!(
                "[nisoo-shell] 配置文件解析失败，使用默认值：{}",
                path.display()
            );
        }
    }
    *lock_unpoisoned(&state.config_path) = Some(path);
}

pub fn save_config(app: &AppHandle) -> Result<(), String> {
    ensure_config_loaded(app);
    let state = app.state::<ShellState>();
    let path = lock_unpoisoned(&state.config_path)
        .clone()
        .ok_or_else(|| "配置路径未初始化".to_string())?;
    let cfg = lock_unpoisoned(&state.config).clone();
    if let Some(parent) = path.parent() {
        std::fs::create_dir_all(parent).map_err(|e| format!("创建配置目录失败：{e}"))?;
    }
    let raw = serde_json::to_string_pretty(&cfg).map_err(|e| e.to_string())?;
    let tmp = path.with_extension("json.tmp");
    std::fs::write(&tmp, raw).map_err(|e| format!("写配置失败：{e}"))?;
    std::fs::rename(&tmp, &path).map_err(|e| format!("保存配置失败：{e}"))?;
    Ok(())
}

pub fn get_config(app: &AppHandle) -> ShellConfig {
    ensure_config_loaded(app);
    lock_unpoisoned(&app.state::<ShellState>().config).clone()
}

pub fn update_config<F: FnOnce(&mut ShellConfig)>(
    app: &AppHandle,
    f: F,
) -> Result<ShellConfig, String> {
    ensure_config_loaded(app);
    {
        let state = app.state::<ShellState>();
        let mut cfg = lock_unpoisoned(&state.config);
        f(&mut cfg);
    }
    save_config(app)?;
    Ok(get_config(app))
}

// ---------------------------------------------------------------------------
// 时间工具（无 chrono 依赖：UTC RFC3339 手算，本地时分走平台 API）
// ---------------------------------------------------------------------------

pub fn now_unix() -> i64 {
    SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .map(|d| d.as_secs() as i64)
        .unwrap_or(0)
}

/// unix 秒 → RFC3339 UTC（civil-from-days 算法）。
pub fn rfc3339_utc(unix: i64) -> String {
    let days = unix.div_euclid(86_400);
    let secs = unix.rem_euclid(86_400);
    let (hh, mm, ss) = (secs / 3600, (secs % 3600) / 60, secs % 60);
    let z = days + 719_468;
    let era = z.div_euclid(146_097);
    let doe = z.rem_euclid(146_097);
    let yoe = (doe - doe / 1460 + doe / 36_524 - doe / 146_096) / 365;
    let y = yoe + era * 400;
    let doy = doe - (365 * yoe + yoe / 4 - yoe / 100);
    let mp = (5 * doy + 2) / 153;
    let d = doy - (153 * mp + 2) / 5 + 1;
    let m = if mp < 10 { mp + 3 } else { mp - 9 };
    let year = if m <= 2 { y + 1 } else { y };
    format!("{year:04}-{m:02}-{d:02}T{hh:02}:{mm:02}:{ss:02}Z")
}

#[cfg(unix)]
fn local_minutes_of_day() -> Option<i32> {
    #[repr(C)]
    struct CTm {
        tm_sec: i32,
        tm_min: i32,
        tm_hour: i32,
        tm_mday: i32,
        tm_mon: i32,
        tm_year: i32,
        tm_wday: i32,
        tm_yday: i32,
        tm_isdst: i32,
        tm_gmtoff: i64,
        tm_zone: *const std::ffi::c_char,
    }
    extern "C" {
        fn localtime_r(timep: *const i64, result: *mut CTm) -> *mut CTm;
    }
    let t = now_unix();
    let mut tm = CTm {
        tm_sec: 0,
        tm_min: 0,
        tm_hour: 0,
        tm_mday: 0,
        tm_mon: 0,
        tm_year: 0,
        tm_wday: 0,
        tm_yday: 0,
        tm_isdst: 0,
        tm_gmtoff: 0,
        tm_zone: std::ptr::null(),
    };
    let out = unsafe { localtime_r(&t, &mut tm) };
    if out.is_null() {
        None
    } else {
        Some(tm.tm_hour * 60 + tm.tm_min)
    }
}

#[cfg(windows)]
fn local_minutes_of_day() -> Option<i32> {
    #[repr(C)]
    #[derive(Default)]
    struct WinSystemTime {
        year: u16,
        month: u16,
        day_of_week: u16,
        day: u16,
        hour: u16,
        minute: u16,
        second: u16,
        milliseconds: u16,
    }
    extern "system" {
        fn GetLocalTime(lp_system_time: *mut WinSystemTime);
    }
    let mut st = WinSystemTime::default();
    unsafe { GetLocalTime(&mut st) };
    Some(st.hour as i32 * 60 + st.minute as i32)
}

#[cfg(not(any(unix, windows)))]
fn local_minutes_of_day() -> Option<i32> {
    None
}

pub fn parse_hhmm(raw: &str) -> Option<i32> {
    let mut parts = raw.trim().split(':');
    let hh: i32 = parts.next()?.trim().parse().ok()?;
    let mm: i32 = parts.next()?.trim().parse().ok()?;
    if parts.next().is_some() || !(0..=23).contains(&hh) || !(0..=59).contains(&mm) {
        return None;
    }
    Some(hh * 60 + mm)
}

/// 安静时段判定，与 Go 壳 isQuietTimeNow 一致（含跨夜、起止相同=全天）。
pub fn is_quiet_now(cfg: &ShellConfig) -> bool {
    if !cfg.quiet_hours_enabled {
        return false;
    }
    let (Some(start), Some(end), Some(cur)) = (
        parse_hhmm(&cfg.quiet_start),
        parse_hhmm(&cfg.quiet_end),
        local_minutes_of_day(),
    ) else {
        return false;
    };
    if start == end {
        return true;
    }
    if start < end {
        cur >= start && cur < end
    } else {
        cur >= start || cur < end
    }
}

// ---------------------------------------------------------------------------
// DesktopInfo（对齐 desktopBridge.ts，camelCase）
// ---------------------------------------------------------------------------

#[derive(Serialize, Clone)]
#[serde(rename_all = "camelCase")]
pub struct DesktopInfo {
    pub desktop: bool,
    pub platform: String,
    pub mini_mode: bool,
    pub pet_mode: bool,
    pub pet_display_mode: String,
    pub start_in_pet_mode: bool,
    pub always_on_top: bool,
    pub hidden_to_tray: bool,
    pub data_dir: String,
    pub version: String,
    pub mode: String,
    pub deployment_mode: String,
    #[serde(skip_serializing_if = "String::is_empty")]
    pub remote_url: String,
    pub remote_connected: bool,
    #[serde(skip_serializing_if = "String::is_empty")]
    pub remote_edition: String,
    #[serde(skip_serializing_if = "String::is_empty")]
    pub remote_version: String,
    #[serde(skip_serializing_if = "String::is_empty")]
    pub pro_sync_contract: String,
    #[serde(skip_serializing_if = "Vec::is_empty")]
    pub remote_capabilities: Vec<String>,
    #[serde(skip_serializing_if = "is_zero_i64")]
    pub remote_latency_ms: i64,
    #[serde(skip_serializing_if = "String::is_empty")]
    pub remote_last_error: String,
    #[serde(skip_serializing_if = "String::is_empty")]
    pub remote_last_checked: String,
    pub has_remote_token: bool,
    pub auth_required: bool,
    pub auth_verified: bool,
    #[serde(skip_serializing_if = "String::is_empty")]
    pub hotkey: String,
    pub hotkey_focus: String,
    pub hotkey_screenshot: String,
    pub hotkey_focus_ok: bool,
    pub hotkey_screenshot_ok: bool,
    pub tray_ready: bool,
    pub quiet_hours_enabled: bool,
    pub quiet_start: String,
    pub quiet_end: String,
    pub autostart_supported: bool,
    pub autostart_enabled: bool,
    pub foreground_sense_enabled: bool,
    #[serde(skip_serializing_if = "String::is_empty")]
    pub foreground_paused_until: String,
}

pub fn desktop_info(app: &AppHandle) -> DesktopInfo {
    let cfg = get_config(app);
    let state = app.state::<ShellState>();
    let rt = lock_unpoisoned(&state.runtime);
    let paused_until = match rt.foreground_paused_until {
        Some(t) if t > now_unix() => rfc3339_utc(t),
        _ => String::new(),
    };
    let hotkey_focus = if cfg.hotkey_focus.trim().is_empty() {
        default_hotkey_focus()
    } else {
        cfg.hotkey_focus.clone()
    };
    let hotkey_screenshot = if cfg.hotkey_screenshot.trim().is_empty() {
        default_hotkey_screenshot()
    } else {
        cfg.hotkey_screenshot.clone()
    };
    let hotkey = match (rt.hotkey_focus_ok, rt.hotkey_screenshot_ok) {
        (true, true) => format!("{hotkey_focus} / {hotkey_screenshot}"),
        (true, false) => hotkey_focus.clone(),
        (false, true) => hotkey_screenshot.clone(),
        (false, false) => String::new(),
    };
    let platform = if cfg!(target_os = "macos") {
        "macos"
    } else if cfg!(windows) {
        "windows"
    } else {
        "linux"
    }
    .to_string();
    let info = DesktopInfo {
        desktop: true,
        platform,
        mini_mode: cfg.mini_mode,
        pet_mode: cfg.pet_display_mode != "off",
        pet_display_mode: cfg.pet_display_mode.clone(),
        start_in_pet_mode: cfg.start_in_pet_mode,
        always_on_top: app
            .get_webview_window("main")
            .and_then(|w| w.is_always_on_top().ok())
            .unwrap_or(false),
        hidden_to_tray: rt.hidden_to_tray,
        data_dir: resolve_nisoo_data_dir(app)
            .map(|p| p.to_string_lossy().to_string())
            .unwrap_or_default(),
        version: env!("CARGO_PKG_VERSION").to_string(),
        mode: cfg.mode.clone(),
        deployment_mode: deployment_mode_for(&cfg.mode).to_string(),
        remote_url: cfg.remote_url.clone(),
        remote_connected: rt.remote_connected,
        remote_edition: cfg.remote_edition.clone(),
        remote_version: rt.remote_version.clone(),
        pro_sync_contract: cfg.pro_sync_contract.clone(),
        remote_capabilities: cfg.remote_capabilities.clone(),
        remote_latency_ms: rt.remote_latency_ms,
        remote_last_error: rt.remote_last_error.clone(),
        remote_last_checked: rt.remote_last_checked.map(rfc3339_utc).unwrap_or_default(),
        has_remote_token: false,
        auth_required: rt.auth_required,
        auth_verified: rt.auth_verified,
        hotkey,
        hotkey_focus,
        hotkey_screenshot,
        hotkey_focus_ok: rt.hotkey_focus_ok,
        hotkey_screenshot_ok: rt.hotkey_screenshot_ok,
        tray_ready: rt.tray_ready,
        quiet_hours_enabled: cfg.quiet_hours_enabled,
        quiet_start: cfg.quiet_start.clone(),
        quiet_end: cfg.quiet_end.clone(),
        autostart_supported: true,
        autostart_enabled: app.autolaunch().is_enabled().unwrap_or(false),
        foreground_sense_enabled: cfg.foreground_sense_enabled,
        foreground_paused_until: paused_until,
    };
    drop(rt);
    DesktopInfo {
        has_remote_token: has_remote_token(app),
        ..info
    }
}
