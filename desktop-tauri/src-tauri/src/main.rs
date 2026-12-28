//! nisoo 桌面壳入口（Tauri 2 + Rust）。
//!
//! 职责边界：只管桌面能力——窗口、托盘、热键、自启动、剪贴板、截屏、
//! 前台感知、密钥存储、Go Core sidecar 生命周期。业务逻辑全部在 Go Core，
//! 前端经 desktopBridge.ts 协议调用本壳（command 名 snake_case，
//! 参数/返回字段 camelCase，与前端类型一一对应）。
//!
//! 行为对齐现 Wails 壳（desktop/app.go、kernel.go、foreground_privacy.go
//! 文本逻辑）：桌宠尺寸、迷你窗尺寸、安静时段、关闭偏好、远程探针的
//! 版本门禁（apiCompat 期望 2）与鉴权探活、截屏 1600px 缩放等。
//! 未能在本机验证的平台路径（macOS 前台感知）返回明确错误，绝不假成功。

use std::collections::VecDeque;
use std::path::PathBuf;
use std::sync::Mutex;
use std::time::{Duration, Instant, SystemTime, UNIX_EPOCH};

use base64::{engine::general_purpose::STANDARD as BASE64, Engine as _};
use serde::{Deserialize, Serialize};
use tauri::{
    menu::{Menu, MenuItem, PredefinedMenuItem},
    tray::TrayIconBuilder,
    AppHandle, Emitter, LogicalSize, Manager, RunEvent, WindowEvent,
};
use tauri_plugin_autostart::ManagerExt as _;
use tauri_plugin_clipboard_manager::ClipboardExt as _;
use tauri_plugin_global_shortcut::{Code, GlobalShortcutExt, Modifiers, Shortcut, ShortcutState};
use tauri_plugin_notification::NotificationExt as _;
use tauri_plugin_shell::{process::CommandEvent, ShellExt};

/// 远程 API 协议代际上限，与 Go 壳 desktopAPICompatVersion 一致。
const API_COMPAT_VERSION: i64 = 2;
/// keyring service 名（Win DPAPI / Mac Keychain / Linux Secret Service）。
const KEYRING_SERVICE: &str = "nisoo-desktop";
const KEYRING_USER: &str = "remote-token";
/// Go Core 就绪横幅前缀（kernel.go readyBannerPrefix）。
const READY_BANNER_PREFIX: &str = "ERDAI_DESKTOP_READY:";
/// 截屏长边上限，与 Go 壳 defaultDesktopScreenMaxDimension 一致。
const SCREEN_MAX_DIMENSION: u32 = 1600;

// ---------------------------------------------------------------------------
// 配置持久化：app_config_dir/shell-config.json
// ---------------------------------------------------------------------------

#[derive(Serialize, Deserialize, Clone)]
#[serde(default, rename_all = "camelCase")]
struct ShellConfig {
    /// 关闭偏好：ask | tray | quit
    close_action: String,
    quiet_hours_enabled: bool,
    quiet_start: String,
    quiet_end: String,
    start_in_pet_mode: bool,
    /// off | medallion | head | expanded
    pet_display_mode: String,
    foreground_sense_enabled: bool,
    /// local | remote
    mode: String,
    remote_url: String,
    remote_edition: String,
    pro_sync_contract: String,
    remote_capabilities: Vec<String>,
    mini_mode: bool,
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
        }
    }
}

fn normalize_close_action(action: &str) -> String {
    match action.trim() {
        "tray" | "quit" => action.trim().to_string(),
        _ => "ask".to_string(),
    }
}

fn normalize_pet_display_mode(mode: &str) -> String {
    match mode.trim().to_lowercase().as_str() {
        "medallion" | "pet" | "compact" => "medallion",
        "head" | "orb" | "mini_head" => "head",
        "expanded" | "chat" => "expanded",
        _ => "off",
    }
    .to_string()
}

fn normalize_mode(mode: &str) -> String {
    match mode.trim().to_lowercase().as_str() {
        "remote" | "server_desktop_pro" => "remote",
        _ => "local",
    }
    .to_string()
}

fn deployment_mode_for(mode: &str) -> &'static str {
    if normalize_mode(mode) == "remote" {
        "server_desktop_pro"
    } else {
        "desktop_standalone"
    }
}

/// 桌宠窗尺寸，与 Go 壳 petWindowDimensions 一致。
fn pet_window_dimensions(mode: &str) -> (f64, f64) {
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
struct RuntimeState {
    hidden_to_tray: bool,
    quitting: bool,
    tray_ready: bool,
    hotkey_focus_ok: bool,
    hotkey_screenshot_ok: bool,
    /// 迷你/桌宠前的正常窗口尺寸（逻辑像素），退出时恢复。
    normal_size: Option<(f64, f64)>,
    foreground_paused_until: Option<i64>, // unix 秒
    has_remote_token: Option<bool>,
    remote_connected: bool,
    remote_version: String,
    remote_latency_ms: i64,
    remote_last_error: String,
    remote_last_checked: Option<i64>, // unix 秒
    auth_required: bool,
    auth_verified: bool,
    sidecar_healthy: bool,
    sidecar_health_started: bool,
}

#[derive(Default)]
struct ShellState {
    sidecar: Mutex<Option<tauri_plugin_shell::process::CommandChild>>,
    sidecar_port: Mutex<Option<u16>>,
    sidecar_url: Mutex<Option<String>>,
    sidecar_error: Mutex<Option<String>>,
    sidecar_stderr_tail: Mutex<VecDeque<String>>,
    config: Mutex<ShellConfig>,
    config_path: Mutex<Option<PathBuf>>,
    runtime: Mutex<RuntimeState>,
}

fn config_path(app: &AppHandle) -> Result<PathBuf, String> {
    let dir = app
        .path()
        .app_config_dir()
        .map_err(|e| format!("无法定位配置目录：{e}"))?;
    Ok(dir.join("shell-config.json"))
}

/// 首次调用时从磁盘载入配置（setup 阶段也会先调一次）。
fn ensure_config_loaded(app: &AppHandle) {
    let state = app.state::<ShellState>();
    if state.config_path.lock().unwrap().is_some() {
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
            *state.config.lock().unwrap() = cfg;
        } else {
            eprintln!("[nisoo-shell] 配置文件解析失败，使用默认值：{}", path.display());
        }
    }
    *state.config_path.lock().unwrap() = Some(path);
}

fn save_config(app: &AppHandle) -> Result<(), String> {
    ensure_config_loaded(app);
    let state = app.state::<ShellState>();
    let path = state
        .config_path
        .lock()
        .unwrap()
        .clone()
        .ok_or("配置路径未初始化".to_string())?;
    let cfg = state.config.lock().unwrap().clone();
    if let Some(parent) = path.parent() {
        std::fs::create_dir_all(parent).map_err(|e| format!("创建配置目录失败：{e}"))?;
    }
    let raw = serde_json::to_string_pretty(&cfg).map_err(|e| e.to_string())?;
    let tmp = path.with_extension("json.tmp");
    std::fs::write(&tmp, raw).map_err(|e| format!("写配置失败：{e}"))?;
    std::fs::rename(&tmp, &path).map_err(|e| format!("保存配置失败：{e}"))?;
    Ok(())
}

fn get_config(app: &AppHandle) -> ShellConfig {
    ensure_config_loaded(app);
    app.state::<ShellState>().config.lock().unwrap().clone()
}

/// 改配置并落盘；落盘失败返回 Err（内存值已改，调用方决定是否上报）。
fn update_config<F: FnOnce(&mut ShellConfig)>(app: &AppHandle, f: F) -> Result<ShellConfig, String> {
    ensure_config_loaded(app);
    {
        let state = app.state::<ShellState>();
        let mut cfg = state.config.lock().unwrap();
        f(&mut cfg);
    }
    save_config(app)?;
    Ok(get_config(app))
}

// ---------------------------------------------------------------------------
// 时间工具（无 chrono 依赖：UTC RFC3339 手算，本地时分走平台 API）
// ---------------------------------------------------------------------------

fn now_unix() -> i64 {
    SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .map(|d| d.as_secs() as i64)
        .unwrap_or(0)
}

/// unix 秒 → RFC3339 UTC（civil-from-days 算法）。
fn rfc3339_utc(unix: i64) -> String {
    let days = unix.div_euclid(86_400);
    let secs = unix.rem_euclid(86_400);
    let (hh, mm, ss) = (secs / 3600, (secs % 3600) / 60, secs % 60);
    // Howard Hinnant civil_from_days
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
    struct SystemTime {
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
        fn GetLocalTime(lp_system_time: *mut SystemTime);
    }
    let mut st = SystemTime::default();
    unsafe { GetLocalTime(&mut st) };
    Some(st.hour as i32 * 60 + st.minute as i32)
}

#[cfg(not(any(unix, windows)))]
fn local_minutes_of_day() -> Option<i32> {
    None
}

fn parse_hhmm(raw: &str) -> Option<i32> {
    let mut parts = raw.trim().split(':');
    let hh: i32 = parts.next()?.trim().parse().ok()?;
    let mm: i32 = parts.next()?.trim().parse().ok()?;
    if parts.next().is_some() || !(0..=23).contains(&hh) || !(0..=59).contains(&mm) {
        return None;
    }
    Some(hh * 60 + mm)
}

/// 安静时段判定，与 Go 壳 isQuietTimeNow 一致（含跨夜、起止相同=全天）。
fn is_quiet_now(cfg: &ShellConfig) -> bool {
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
// keyring：remote token
// ---------------------------------------------------------------------------

fn load_remote_token() -> Option<String> {
    let entry = keyring::Entry::new(KEYRING_SERVICE, KEYRING_USER).ok()?;
    match entry.get_password() {
        Ok(pw) if !pw.trim().is_empty() => Some(pw),
        _ => None,
    }
}

/// 保存/清除 token，返回保存后是否持有 token。keyring 不可用时明确报错，
/// 不静默落明文文件。
fn save_remote_token(app: &AppHandle, token: &str, clear: bool) -> Result<bool, String> {
    let trimmed = token.trim();
    let entry = keyring::Entry::new(KEYRING_SERVICE, KEYRING_USER)
        .map_err(|e| format!("密钥存储不可用：{e}"))?;
    let has = if clear {
        match entry.delete_credential() {
            Ok(()) | Err(keyring::Error::NoEntry) => false,
            Err(e) => return Err(format!("清除令牌失败：{e}")),
        }
    } else if !trimmed.is_empty() {
        entry
            .set_password(trimmed)
            .map_err(|e| format!("保存令牌到系统密钥存储失败：{e}"))?;
        true
    } else {
        load_remote_token().is_some()
    };
    app.state::<ShellState>().runtime.lock().unwrap().has_remote_token = Some(has);
    Ok(has)
}

fn has_remote_token(app: &AppHandle) -> bool {
    let state = app.state::<ShellState>();
    if let Some(has) = state.runtime.lock().unwrap().has_remote_token {
        return has;
    }
    let has = load_remote_token().is_some();
    state.runtime.lock().unwrap().has_remote_token = Some(has);
    has
}

// ---------------------------------------------------------------------------
// DesktopInfo / RemoteProbeResult（对齐 desktopBridge.ts，camelCase）
// ---------------------------------------------------------------------------

#[derive(Serialize, Clone)]
#[serde(rename_all = "camelCase")]
struct DesktopInfo {
    desktop: bool,
    mini_mode: bool,
    pet_mode: bool,
    pet_display_mode: String,
    start_in_pet_mode: bool,
    always_on_top: bool,
    hidden_to_tray: bool,
    data_dir: String,
    version: String,
    mode: String,
    deployment_mode: String,
    #[serde(skip_serializing_if = "String::is_empty")]
    remote_url: String,
    remote_connected: bool,
    #[serde(skip_serializing_if = "String::is_empty")]
    remote_edition: String,
    #[serde(skip_serializing_if = "String::is_empty")]
    remote_version: String,
    #[serde(skip_serializing_if = "String::is_empty")]
    pro_sync_contract: String,
    #[serde(skip_serializing_if = "Vec::is_empty")]
    remote_capabilities: Vec<String>,
    #[serde(skip_serializing_if = "is_zero_i64")]
    remote_latency_ms: i64,
    #[serde(skip_serializing_if = "String::is_empty")]
    remote_last_error: String,
    #[serde(skip_serializing_if = "String::is_empty")]
    remote_last_checked: String,
    has_remote_token: bool,
    auth_required: bool,
    auth_verified: bool,
    #[serde(skip_serializing_if = "String::is_empty")]
    hotkey: String,
    tray_ready: bool,
    quiet_hours_enabled: bool,
    quiet_start: String,
    quiet_end: String,
    autostart_supported: bool,
    autostart_enabled: bool,
    foreground_sense_enabled: bool,
    #[serde(skip_serializing_if = "String::is_empty")]
    foreground_paused_until: String,
}

fn is_zero_i64(v: &i64) -> bool {
    *v == 0
}

fn desktop_info(app: &AppHandle) -> DesktopInfo {
    let cfg = get_config(app);
    let state = app.state::<ShellState>();
    let rt = state.runtime.lock().unwrap();
    let paused_until = match rt.foreground_paused_until {
        Some(t) if t > now_unix() => rfc3339_utc(t),
        _ => String::new(),
    };
    let hotkey = match (rt.hotkey_focus_ok, rt.hotkey_screenshot_ok) {
        (true, true) => "Alt+Space / Alt+Shift+S",
        (true, false) => "Alt+Space",
        (false, true) => "Alt+Shift+S",
        (false, false) => "",
    }
    .to_string();
    let info = DesktopInfo {
        desktop: true,
        mini_mode: cfg.mini_mode,
        pet_mode: cfg.pet_display_mode != "off",
        pet_display_mode: cfg.pet_display_mode.clone(),
        start_in_pet_mode: cfg.start_in_pet_mode,
        always_on_top: app
            .get_webview_window("main")
            .and_then(|w| w.is_always_on_top().ok())
            .unwrap_or(false),
        hidden_to_tray: rt.hidden_to_tray,
        data_dir: app
            .path()
            .app_data_dir()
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
        has_remote_token: false, // 锁外填充，避免 keyring 调用持锁
        auth_required: rt.auth_required,
        auth_verified: rt.auth_verified,
        hotkey,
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

#[derive(Serialize, Clone, Default)]
#[serde(rename_all = "camelCase")]
struct RemoteProbeResult {
    ok: bool,
    #[serde(skip_serializing_if = "String::is_empty")]
    version: String,
    #[serde(skip_serializing_if = "String::is_empty")]
    min_client_version: String,
    #[serde(skip_serializing_if = "is_zero_i64")]
    api_compat_version: i64,
    #[serde(skip_serializing_if = "std::ops::Not::not")]
    version_incompatible: bool,
    #[serde(skip_serializing_if = "is_zero_i64")]
    schema_version: i64,
    #[serde(skip_serializing_if = "String::is_empty")]
    edition: String,
    #[serde(skip_serializing_if = "String::is_empty")]
    deployment_mode: String,
    #[serde(skip_serializing_if = "String::is_empty")]
    pro_sync_contract: String,
    #[serde(skip_serializing_if = "Vec::is_empty")]
    capabilities: Vec<String>,
    #[serde(skip_serializing_if = "is_zero_i64")]
    latency_ms: i64,
    has_remote_token: bool,
    auth_required: bool,
    auth_verified: bool,
    message: String,
}

fn normalize_http_base_url(raw: &str) -> Result<String, String> {
    let trimmed = raw.trim();
    if trimmed.is_empty() {
        return Err("请输入远程服务器地址".to_string());
    }
    let parsed = reqwest::Url::parse(trimmed)
        .map_err(|_| "请输入有效的 http:// 或 https:// 地址".to_string())?;
    if !matches!(parsed.scheme(), "http" | "https") || parsed.host_str().is_none() {
        return Err("请输入有效的 http:// 或 https:// 地址".to_string());
    }
    Ok(trimmed.trim_end_matches('/').to_string())
}

fn parse_semver(raw: &str) -> Option<[i64; 3]> {
    let clean = raw.trim().trim_start_matches('v');
    let clean = clean.split(['-', '+']).next()?;
    let parts: Vec<&str> = clean.split('.').collect();
    if parts.len() < 2 || parts.len() > 3 {
        return None;
    }
    let mut out = [0i64; 3];
    for (i, p) in parts.iter().enumerate() {
        if p.is_empty() || !p.chars().all(|c| c.is_ascii_digit()) {
            return None;
        }
        out[i] = p.parse().ok()?;
    }
    Some(out)
}

fn semver_less_than(a: &str, b: &str) -> bool {
    match (parse_semver(a), parse_semver(b)) {
        (Some(pa), Some(pb)) => pa < pb,
        _ => false,
    }
}

/// 远程探针：GET {base}/healthz 解析版本字段 + 版本门禁 + 鉴权探活，
/// 逻辑对齐 Go 壳 probeRemoteServerWithToken / probeRemoteAuth。
/// token 非空时带 Authorization: Bearer（并兼容 X-Erdai-Admin-Token）。
async fn probe_remote_server(raw_url: &str, token: &str) -> RemoteProbeResult {
    let token = token.trim().to_string();
    let has_token = !token.is_empty();
    let base = match normalize_http_base_url(raw_url) {
        Ok(b) => b,
        Err(e) => {
            return RemoteProbeResult {
                ok: false,
                has_remote_token: has_token,
                message: e,
                ..Default::default()
            }
        }
    };
    let client = match reqwest::Client::builder()
        .timeout(Duration::from_secs(4))
        .connect_timeout(Duration::from_secs(3))
        .build()
    {
        Ok(c) => c,
        Err(e) => {
            return RemoteProbeResult {
                ok: false,
                has_remote_token: has_token,
                message: format!("HTTP 客户端初始化失败：{e}"),
                ..Default::default()
            }
        }
    };
    let started = Instant::now();
    let mut req = client
        .get(format!("{base}/healthz"))
        .header("Accept", "application/json")
        .header(
            "User-Agent",
            format!("nisoo-desktop/{}", env!("CARGO_PKG_VERSION")),
        );
    if has_token {
        req = req
            .header("Authorization", format!("Bearer {token}"))
            .header("X-Erdai-Admin-Token", &token);
    }
    let resp = match req.send().await {
        Ok(r) => r,
        Err(e) => {
            return RemoteProbeResult {
                ok: false,
                latency_ms: started.elapsed().as_millis() as i64,
                has_remote_token: has_token,
                message: format!("云端不可用（断网或地址不可达，云端模式下本机无离线记忆）：{e}"),
                ..Default::default()
            }
        }
    };
    let latency_ms = started.elapsed().as_millis() as i64;
    let status = resp.status();
    if !status.is_success() {
        return RemoteProbeResult {
            ok: false,
            latency_ms,
            has_remote_token: has_token,
            message: format!("服务端返回 HTTP {}", status.as_u16()),
            ..Default::default()
        };
    }
    let body = resp.text().await.unwrap_or_default();
    let payload: serde_json::Value = serde_json::from_str(&body).unwrap_or(serde_json::Value::Null);
    let data = payload.get("data").cloned().unwrap_or(serde_json::Value::Null);
    let pick_str = |key: &str| -> String {
        for src in [&payload, &data] {
            if let Some(v) = src.get(key).and_then(|v| v.as_str()) {
                if !v.trim().is_empty() {
                    return v.trim().to_string();
                }
            }
        }
        String::new()
    };
    let pick_i64 = |key: &str| -> i64 {
        for src in [&payload, &data] {
            if let Some(v) = src.get(key).and_then(|v| v.as_i64()) {
                if v != 0 {
                    return v;
                }
            }
        }
        0
    };
    if payload.get("ok").and_then(|v| v.as_bool()) == Some(false)
        || data.get("ok").and_then(|v| v.as_bool()) == Some(false)
    {
        return RemoteProbeResult {
            ok: false,
            latency_ms,
            has_remote_token: has_token,
            message: "服务端健康检查返回 ok=false".to_string(),
            ..Default::default()
        };
    }
    let version = pick_str("version");
    let min_client_version = pick_str("minClientVersion");
    let api_compat_version = pick_i64("apiCompatVersion");
    let schema_version = pick_i64("schemaVersion");
    let edition = pick_str("edition").to_lowercase();
    let dep_mode = pick_str("deploymentMode");
    let contract = pick_str("proSyncContract");
    let mut capabilities: Vec<String> = Vec::new();
    for src in [&payload, &data] {
        if let Some(arr) = src.get("capabilities").and_then(|v| v.as_array()) {
            capabilities = arr
                .iter()
                .filter_map(|v| v.as_str())
                .map(|s| s.trim().to_string())
                .filter(|s| !s.is_empty())
                .collect();
            if !capabilities.is_empty() {
                break;
            }
        }
    }

    // 版本门禁（checkRemoteClientCompat）
    let client_version = env!("CARGO_PKG_VERSION");
    let incompat_msg = if !min_client_version.is_empty()
        && semver_less_than(client_version, &min_client_version)
    {
        Some(format!(
            "当前 Nisoo 桌面端版本 (v{}) 低于云端要求的最低版本 (v{})，请先更新桌面客户端后再连接。",
            client_version.trim_start_matches('v'),
            min_client_version.trim_start_matches('v')
        ))
    } else if api_compat_version > API_COMPAT_VERSION {
        Some(format!(
            "云端 API 协议代际 (v{api_compat_version}) 高于当前桌面端支持上限 (v{API_COMPAT_VERSION})，请先更新 Nisoo 桌面端。"
        ))
    } else {
        None
    };
    if let Some(msg) = incompat_msg {
        return RemoteProbeResult {
            ok: false,
            version,
            min_client_version,
            api_compat_version,
            version_incompatible: true,
            schema_version,
            edition,
            deployment_mode: dep_mode,
            pro_sync_contract: contract,
            capabilities,
            latency_ms,
            has_remote_token: has_token,
            message: msg,
            ..Default::default()
        };
    }

    let message = if version.is_empty() {
        "连接成功".to_string()
    } else {
        format!("云端连接成功（v{version} · {latency_ms}ms）")
    };
    let mut out = RemoteProbeResult {
        ok: true,
        version,
        min_client_version,
        api_compat_version,
        version_incompatible: false,
        schema_version,
        edition,
        deployment_mode: dep_mode,
        pro_sync_contract: contract,
        capabilities,
        latency_ms,
        has_remote_token: has_token,
        auth_required: false,
        auth_verified: false,
        message,
    };

    // 鉴权探活（probeRemoteAuth）：伴侣接口 2xx=已就绪，401/403=需令牌。
    let mut auth_req = client
        .get(format!("{base}/api/v1/companion/voice-mode"))
        .header("Accept", "application/json")
        .header("User-Agent", "erdai-desktop");
    if has_token {
        auth_req = auth_req
            .header("Authorization", format!("Bearer {token}"))
            .header("X-Erdai-Admin-Token", &token);
    }
    if let Ok(auth_resp) = auth_req.send().await {
        let code = auth_resp.status().as_u16();
        if (200..300).contains(&code) {
            out.auth_verified = true;
            out.auth_required = false;
            if has_token && !out.message.contains("鉴权已就绪") {
                out.message.push_str(" · 鉴权已就绪");
            }
        } else if code == 401 || code == 403 {
            out.auth_required = true;
            out.auth_verified = false;
            out.message = if has_token {
                "服务在线，但访问令牌校验未通过，请核对 Admin Token".to_string()
            } else {
                "服务在线，伴侣接口需填写远端访问令牌".to_string()
            };
        }
    }
    out
}

/// 把探针结果写回运行时状态（及配置里的 edition/contract/capabilities）。
fn apply_probe_result(app: &AppHandle, probe: &RemoteProbeResult) {
    {
        let state = app.state::<ShellState>();
        let mut rt = state.runtime.lock().unwrap();
        rt.remote_last_checked = Some(now_unix());
        rt.remote_latency_ms = probe.latency_ms;
        rt.has_remote_token = Some(probe.has_remote_token);
        if probe.ok {
            rt.remote_connected = true;
            rt.remote_last_error = String::new();
            rt.auth_required = probe.auth_required;
            rt.auth_verified = probe.auth_verified;
            if !probe.version.is_empty() {
                rt.remote_version = probe.version.clone();
            }
        } else {
            rt.remote_connected = false;
            rt.remote_last_error = probe.message.clone();
            rt.auth_verified = false;
        }
    }
    if probe.ok {
        let _ = update_config(app, |cfg| {
            if !probe.edition.is_empty() {
                cfg.remote_edition = probe.edition.clone();
            }
            if !probe.pro_sync_contract.is_empty() {
                cfg.pro_sync_contract = probe.pro_sync_contract.clone();
            }
            if !probe.capabilities.is_empty() {
                cfg.remote_capabilities = probe.capabilities.clone();
            }
        });
    }
    let _ = app.emit("erdai:connection-status", desktop_info(app));
}

// ---------------------------------------------------------------------------
// 窗口 helpers：主窗 / 迷你 / 桌宠 / 托盘
// ---------------------------------------------------------------------------

fn show_main_window(app: &AppHandle) {
    app.state::<ShellState>().runtime.lock().unwrap().hidden_to_tray = false;
    if let Some(win) = app.get_webview_window("main") {
        let _ = win.unminimize();
        let _ = win.show();
        let _ = win.set_focus();
    }
}

fn hide_main_to_tray(app: &AppHandle) {
    if let Some(win) = app.get_webview_window("main") {
        let _ = win.hide();
    }
    app.state::<ShellState>().runtime.lock().unwrap().hidden_to_tray = true;
}

/// 记录当前主窗尺寸为正常尺寸（迷你/桌宠切换前调用）。
fn snapshot_normal_size(app: &AppHandle) {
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
                app.state::<ShellState>().runtime.lock().unwrap().normal_size = Some((w, h));
            }
        }
    }
}

fn restored_normal_size(app: &AppHandle) -> (f64, f64) {
    match app.state::<ShellState>().runtime.lock().unwrap().normal_size {
        Some((w, h)) if w >= 680.0 && h >= 520.0 => (w, h),
        _ => (1240.0, 800.0),
    }
}

/// 迷你模式：主窗缩到 430x660 置顶（Go 壳 SetMiniMode 尺寸）。
fn set_mini_mode_internal(app: &AppHandle, mini: bool) -> Result<bool, String> {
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
        if let Some(pet) = app.get_webview_window("pet") {
            let _ = pet.hide();
        }
        let _ = app.emit(
            "erdai:pet-mode",
            serde_json::json!({ "pet": false, "displayMode": "off" }),
        );
    }
    let win = app
        .get_webview_window("main")
        .ok_or("主窗口不存在".to_string())?;
    if mini {
        let _ = win.set_min_size(Some(LogicalSize::new(360.0, 540.0)));
        win.set_size(LogicalSize::new(430.0, 660.0))
            .map_err(|e| e.to_string())?;
        let _ = win.set_always_on_top(true);
    } else if was_mini || was_pet {
        // 仅从迷你/桌宠恢复时才还原尺寸，避免托盘「打开」误缩放正常窗。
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

/// 桌宠形态：调桌宠窗尺寸/显隐、存配置、发 erdai:pet-mode 事件。
fn set_pet_display_mode_internal(app: &AppHandle, mode: &str) -> Result<String, String> {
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
    let pet_win = app
        .get_webview_window("pet")
        .ok_or("桌宠窗口不存在（tauri.conf.json 未配置 pet 窗口）".to_string())?;
    if pet {
        let (w, h) = pet_window_dimensions(&normalized);
        let _ = pet_win.set_min_size(Some(LogicalSize::new(72.0, 72.0)));
        pet_win
            .set_size(LogicalSize::new(w, h))
            .map_err(|e| e.to_string())?;
        let _ = pet_win.set_always_on_top(true);
        let _ = pet_win.show();
        // 进桌宠后主窗收起（单窗 Go 壳是主窗变形，双窗壳等价为隐藏主窗）。
        hide_main_to_tray(app);
    } else {
        let _ = pet_win.hide();
        show_main_window(app);
    }
    let _ = app.emit(
        "erdai:pet-mode",
        serde_json::json!({ "pet": pet, "displayMode": normalized }),
    );
    Ok(normalized)
}

/// Alt+Space 快速快聊（Go 壳 ToggleQuickChat 语义）。
fn toggle_quick_chat(app: &AppHandle) {
    let cfg = get_config(app);
    let hidden = app.state::<ShellState>().runtime.lock().unwrap().hidden_to_tray
        || app
            .get_webview_window("main")
            .and_then(|w| w.is_visible().ok())
            .map(|v| !v)
            .unwrap_or(false);
    if hidden {
        let _ = set_mini_mode_internal(app, true);
        let _ = app.emit("erdai:quick-focus", serde_json::json!({ "mini": true }));
    } else if cfg.mini_mode {
        hide_main_to_tray(app);
    } else {
        let _ = set_mini_mode_internal(app, true);
        let _ = app.emit("erdai:quick-focus", serde_json::json!({ "mini": true }));
    }
}

fn quit_internal(app: &AppHandle) {
    app.state::<ShellState>().runtime.lock().unwrap().quitting = true;
    kill_sidecar(app);
    app.exit(0);
}

/// 关闭主窗：按 closeAction 偏好（tray 隐藏 / quit 退出 / ask 弹原生菜单）。
fn handle_close_request(app: &AppHandle) {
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

/// 桌宠/托盘共用原生菜单（条目对齐 Go 壳 tray 菜单）。
fn build_shell_menu(app: &AppHandle) -> Result<Menu<tauri::Wry>, String> {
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

/// ask 关闭选择菜单（对齐 Go 壳 closeChoice 菜单）。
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
        .ok_or("主窗口不存在".to_string())?;
    win.popup_menu(&menu).map_err(|e| e.to_string())
}

fn handle_menu_event(app: &AppHandle, id: &str) {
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

fn open_data_dir_internal(app: &AppHandle) -> Result<(), String> {
    let dir = app
        .path()
        .app_data_dir()
        .map_err(|e| format!("无法定位数据目录：{e}"))?;
    std::fs::create_dir_all(&dir).map_err(|e| format!("创建数据目录失败：{e}"))?;
    #[allow(deprecated)]
    app.shell()
        .open(dir.to_string_lossy().to_string(), None)
        .map_err(|e| format!("打开数据目录失败：{e}"))
}

// ---------------------------------------------------------------------------
// 通知（含安静时段拦截）
// ---------------------------------------------------------------------------

fn notify_raw(app: &AppHandle, title: &str, body: &str) -> Result<(), String> {
    app.notification()
        .builder()
        .title(title.to_string())
        .body(body.to_string())
        .show()
        .map_err(|e| format!("发送通知失败：{e}"))
}

fn show_notification_internal(app: &AppHandle, title: &str, body: &str) -> Result<(), String> {
    if is_quiet_now(&get_config(app)) {
        // 安静时段拦截：不弹系统通知、不发前端事件（对齐 Go 壳）。
        return Ok(());
    }
    notify_raw(app, title, body)?;
    let _ = app.emit(
        "erdai:desktop-notification",
        serde_json::json!({ "title": title, "body": body }),
    );
    Ok(())
}

// ---------------------------------------------------------------------------
// 剪贴板 / 截屏：PNG → base64 data URI
// ---------------------------------------------------------------------------

fn rgba_to_png_data_uri(rgba: Vec<u8>, width: u32, height: u32, max_dim: u32) -> Result<String, String> {
    let img = image::RgbaImage::from_raw(width, height, rgba)
        .ok_or("图像像素缓冲与尺寸不匹配".to_string())?;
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
fn capture_screen_data_uri() -> Result<String, String> {
    let monitors = xcap::Monitor::all().map_err(|e| format!("枚举显示器失败：{e}"))?;
    let monitor = monitors
        .iter()
        .find(|m| m.is_primary())
        .or_else(|| monitors.first())
        .ok_or("未找到可用显示器（无图形会话或截屏权限未授予）".to_string())?;
    let img = monitor
        .capture_image()
        .map_err(|e| format!("截屏失败（macOS 需屏幕录制授权）：{e}"))?;
    let (w, h) = (img.width(), img.height());
    rgba_to_png_data_uri(img.into_raw(), w, h, SCREEN_MAX_DIMENSION)
}

/// 快速截屏：先藏主窗避免入镜，截完进迷你窗并发 erdai:quick-screenshot。
fn trigger_quick_screenshot(app: AppHandle) {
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
                let _ = app.emit("erdai:quick-screenshot", serde_json::json!({ "image": uri }));
            }
            Ok(_) => {
                let _ = notify_raw(&app, "截屏直问失败", "未能截取屏幕画面");
            }
            Err(e) => {
                let _ = notify_raw(&app, "截屏直问失败", &e);
                let _ = app.emit(
                    "erdai:quick-screenshot-error",
                    serde_json::json!({ "message": e }),
                );
            }
        }
    });
}

// ---------------------------------------------------------------------------
// 前台感知：隐私脱敏（对齐 foreground_privacy.go）+ 平台读取
// ---------------------------------------------------------------------------

#[derive(Serialize, Clone)]
#[serde(rename_all = "camelCase")]
struct ForegroundSnapshot {
    enabled: bool,
    #[serde(skip_serializing_if = "String::is_empty")]
    paused_until: String,
    /// coding | writing | browsing | media | idle | privacy_shielded | disabled
    category: String,
    #[serde(skip_serializing_if = "String::is_empty")]
    app_name: String,
    #[serde(skip_serializing_if = "String::is_empty")]
    safe_title: String,
    blocked: bool,
    updated_at: String,
}

const FOREGROUND_PRIVACY_KEYWORDS: &[&str] = &[
    "1password", "bitwarden", "keepass", "lastpass", "dashlane", "enpass", "nordpass",
    "authenticator", "authy",
    "inprivate", "incognito", "private browsing", "无痕", "隐私浏览", "隐身窗口",
    "alipay", "支付宝", "wechat pay", "微信支付", "网银", "银行", "paypal", "stripe checkout",
    "checkout", "付款", "支付", "收银台",
    "login", "sign in", "log in", "登录", "密码", "password", "passkey", "otp", "验证码",
    "metamask", "ledger live", "trezor", "seed phrase", "助记词", "私钥", "private key",
    "keychain", "credential manager", "凭据管理器", "windows 安全中心",
];

fn friendly_app_name(base_exe: &str) -> String {
    let lower = base_exe.trim_end_matches(".exe").to_lowercase();
    match lower.as_str() {
        "code" => "VS Code",
        "windowsterminal" | "wt" => "Terminal",
        "msedge" => "Edge",
        "chrome" | "google-chrome" => "Chrome",
        "wechat" | "weixin" => "微信",
        "qq" => "QQ",
        "obsidian" => "Obsidian",
        "" => "桌面应用",
        _ => return base_exe.trim_end_matches(".exe").to_string(),
    }
    .to_string()
}

/// 只回 app 名/分类，标题脱敏：命中隐私关键词整窗屏蔽，标题截断 64 字。
fn sanitize_foreground_window(raw_title: &str, proc_path: &str) -> ForegroundSnapshot {
    let mut snap = ForegroundSnapshot {
        enabled: true,
        paused_until: String::new(),
        category: String::new(),
        app_name: String::new(),
        safe_title: String::new(),
        blocked: false,
        updated_at: rfc3339_utc(now_unix()),
    };
    let title = raw_title.trim().to_string();
    let trimmed_proc = proc_path.trim();
    let mut base_exe = trimmed_proc
        .rsplit(['/', '\\'])
        .next()
        .unwrap_or("")
        .trim()
        .to_string();
    if matches!(base_exe.as_str(), "." | "/" | "\\") {
        base_exe = String::new();
    }
    let combined_lower = format!("{title} {base_exe}").to_lowercase();
    if FOREGROUND_PRIVACY_KEYWORDS
        .iter()
        .any(|kw| combined_lower.contains(kw))
    {
        snap.blocked = true;
        snap.category = "privacy_shielded".to_string();
        snap.app_name = "隐私受保护窗口".to_string();
        snap.safe_title = "[隐私已屏蔽]".to_string();
        return snap;
    }
    if title.is_empty() && base_exe.is_empty() {
        snap.category = "idle".to_string();
        return snap;
    }
    let app_lower = base_exe.to_lowercase();
    let title_lower = title.to_lowercase();
    snap.category = if app_lower.contains("code")
        || app_lower.contains("cursor")
        || app_lower.contains("goland")
        || app_lower.contains("idea")
        || app_lower.contains("pycharm")
        || app_lower.contains("wt.exe")
        || app_lower.contains("powershell")
        || app_lower.contains("windowsterminal")
        || title_lower.contains(".go")
        || title_lower.contains(".ts")
        || title_lower.contains(".tsx")
    {
        "coding"
    } else if app_lower.contains("obsidian")
        || app_lower.contains("notion")
        || app_lower.contains("winword")
        || app_lower.contains("typora")
        || title_lower.contains(".md")
    {
        "writing"
    } else if app_lower.contains("vlc")
        || app_lower.contains("potplayer")
        || app_lower.contains("spotify")
        || app_lower.contains("cloudmusic")
        || title_lower.contains("bilibili")
        || title_lower.contains("youtube")
    {
        "media"
    } else {
        "browsing"
    }
    .to_string();
    snap.app_name = friendly_app_name(&base_exe);
    snap.safe_title = if title.chars().count() > 64 {
        format!("{}…", title.chars().take(64).collect::<String>())
    } else {
        title
    };
    snap
}

#[allow(dead_code)] // 各平台只构造其中一种变体
enum ForegroundError {
    /// 环境不可用（无 DISPLAY 等）：回明确状态快照，不假装有数据。
    Unavailable(String),
    /// 平台未实现/待验：明确报错（macOS/其他平台构造，Linux/Windows 不构造）。
    #[allow(dead_code)]
    Fatal(String),
}

#[cfg(target_os = "linux")]
fn read_foreground_native() -> Result<(String, String), ForegroundError> {
    use x11rb::connection::Connection as _;
    use x11rb::protocol::xproto::{AtomEnum, ConnectionExt as _};
    use x11rb::rust_connection::RustConnection;

    if std::env::var_os("DISPLAY").map(|v| v.is_empty()).unwrap_or(true) {
        return Err(ForegroundError::Unavailable(
            "无 DISPLAY（Wayland 或无图形会话），前台感知不可用".to_string(),
        ));
    }
    let (conn, screen_num) = RustConnection::connect(None).map_err(|e| {
        ForegroundError::Unavailable(format!("X11 连接失败，前台感知不可用：{e}"))
    })?;
    let root = conn.setup().roots[screen_num].root;
    let intern = |name: &[u8]| -> Result<u32, ForegroundError> {
        conn.intern_atom(false, name)
            .map_err(|e| ForegroundError::Unavailable(format!("X11 intern_atom 失败：{e}")))?
            .reply()
            .map(|r| r.atom)
            .map_err(|e| ForegroundError::Unavailable(format!("X11 intern_atom 回复失败：{e}")))
    };
    let active_atom = intern(b"_NET_ACTIVE_WINDOW")?;
    let reply = conn
        .get_property(false, root, active_atom, AtomEnum::WINDOW, 0, 1)
        .map_err(|e| ForegroundError::Unavailable(format!("X11 读取活动窗口失败：{e}")))?
        .reply()
        .map_err(|e| ForegroundError::Unavailable(format!("X11 读取活动窗口回复失败：{e}")))?;
    let win = reply
        .value32()
        .and_then(|mut it| it.next())
        .unwrap_or(0);
    if win == 0 {
        return Ok((String::new(), String::new()));
    }
    let get_text = |atom: u32, type_atom: AtomEnum| -> String {
        conn.get_property(false, win, atom, type_atom, 0, 1024)
            .ok()
            .and_then(|c| c.reply().ok())
            .map(|r| String::from_utf8_lossy(&r.value).trim_end_matches('\0').to_string())
            .unwrap_or_default()
    };
    // 标题：_NET_WM_NAME(UTF8) 优先，WM_NAME 回退
    let mut title = String::new();
    if let (Ok(name_atom), Ok(utf8_atom)) = (intern(b"_NET_WM_NAME"), intern(b"UTF8_STRING")) {
        title = conn
            .get_property(false, win, name_atom, utf8_atom, 0, 1024)
            .ok()
            .and_then(|c| c.reply().ok())
            .map(|r| String::from_utf8_lossy(&r.value).trim_end_matches('\0').to_string())
            .unwrap_or_default();
    }
    if title.trim().is_empty() {
        title = get_text(AtomEnum::WM_NAME.into(), AtomEnum::STRING);
    }
    // 进程：_NET_WM_PID → /proc/<pid>/exe 基名（或 comm）
    let mut proc_name = String::new();
    if let Ok(pid_atom) = intern(b"_NET_WM_PID") {
        if let Ok(reply) = conn
            .get_property(false, win, pid_atom, AtomEnum::CARDINAL, 0, 1)
            .ok()
            .and_then(|c| c.reply().ok())
            .ok_or(())
        {
            if let Some(pid) = reply.value32().and_then(|mut it| it.next()) {
                if let Ok(exe) = std::fs::read_link(format!("/proc/{pid}/exe")) {
                    proc_name = exe
                        .file_name()
                        .map(|n| n.to_string_lossy().to_string())
                        .unwrap_or_default();
                }
                if proc_name.is_empty() {
                    proc_name = std::fs::read_to_string(format!("/proc/{pid}/comm"))
                        .map(|s| s.trim().to_string())
                        .unwrap_or_default();
                }
            }
        }
    }
    // WM_CLASS 回退（instance\0class\0，取 class）
    if proc_name.is_empty() {
        let class_raw = get_text(AtomEnum::WM_CLASS.into(), AtomEnum::STRING);
        let parts: Vec<&str> = class_raw.split('\0').filter(|s| !s.is_empty()).collect();
        if let Some(class) = parts.get(1).or_else(|| parts.first()) {
            proc_name = class.to_string();
        }
    }
    Ok((title, proc_name))
}

#[cfg(windows)]
fn read_foreground_native() -> Result<(String, String), ForegroundError> {
    use windows::core::PWSTR;
    use windows::Win32::Foundation::CloseHandle;
    use windows::Win32::System::Threading::{
        OpenProcess, QueryFullProcessImageNameW, PROCESS_NAME_WIN32,
        PROCESS_QUERY_LIMITED_INFORMATION,
    };
    use windows::Win32::UI::WindowsAndMessaging::{
        GetForegroundWindow, GetWindowTextW, GetWindowThreadProcessId,
    };

    unsafe {
        let hwnd = GetForegroundWindow();
        if hwnd.0.is_null() {
            return Ok((String::new(), String::new()));
        }
        let mut buf = [0u16; 256];
        let len = GetWindowTextW(hwnd, &mut buf);
        let title = if len > 0 {
            String::from_utf16_lossy(&buf[..len as usize])
        } else {
            String::new()
        };
        let mut pid: u32 = 0;
        GetWindowThreadProcessId(hwnd, Some(&mut pid));
        if pid == 0 {
            return Ok((title, String::new()));
        }
        let mut proc_path = String::new();
        if let Ok(handle) = OpenProcess(PROCESS_QUERY_LIMITED_INFORMATION, false, pid) {
            let mut pbuf = [0u16; 512];
            let mut size = pbuf.len() as u32;
            if QueryFullProcessImageNameW(
                handle,
                PROCESS_NAME_WIN32,
                PWSTR(pbuf.as_mut_ptr()),
                &mut size,
            )
            .is_ok()
                && size > 0
            {
                proc_path = String::from_utf16_lossy(&pbuf[..size as usize]);
            }
            let _ = CloseHandle(handle);
        }
        Ok((title, proc_path))
    }
}

#[cfg(target_os = "macos")]
fn read_foreground_native() -> Result<(String, String), ForegroundError> {
    // NSWorkspace 前台应用读取待 macOS CI 真机验证后接入（需 objc2-app-kit
    // 依赖与辅助功能权限边界确认），此处明确报错不假装。
    Err(ForegroundError::Fatal(
        "macOS 前台感知尚未接入（NSWorkspace 实现待 CI 真机验证）".to_string(),
    ))
}

#[cfg(not(any(target_os = "linux", windows, target_os = "macos")))]
fn read_foreground_native() -> Result<(String, String), ForegroundError> {
    Err(ForegroundError::Fatal(
        "当前平台不支持前台感知".to_string(),
    ))
}

// ---------------------------------------------------------------------------
// Sidecar 生命周期：拉起、就绪行/端口解析、探活重试、退出清理
// ---------------------------------------------------------------------------

#[derive(Deserialize, Default)]
#[serde(rename_all = "camelCase")]
struct KernelReadyInfo {
    #[serde(default)]
    ready: bool,
    #[serde(default)]
    admin_url: String,
    #[serde(default)]
    core_url: String,
    #[serde(default)]
    boot_path: String,
    #[serde(default)]
    data_dir: String,
    #[serde(default)]
    version: String,
}

fn parse_ready_banner_line(line: &str) -> Option<KernelReadyInfo> {
    let idx = line.find(READY_BANNER_PREFIX)?;
    let raw = line[idx + READY_BANNER_PREFIX.len()..].trim();
    let info: KernelReadyInfo = serde_json::from_str(raw).ok()?;
    if info.ready && !info.admin_url.trim().is_empty() {
        Some(info)
    } else {
        None
    }
}

/// 从任意日志行里兜底提取本地监听端口（http://127.0.0.1:PORT 等形态）。
fn extract_local_port(line: &str) -> Option<u16> {
    for marker in ["127.0.0.1:", "localhost:", "[::1]:", "0.0.0.0:"] {
        if let Some(idx) = line.find(marker) {
            let rest = &line[idx + marker.len()..];
            let digits: String = rest.chars().take_while(|c| c.is_ascii_digit()).collect();
            if let Ok(port) = digits.parse::<u16>() {
                if port > 0 {
                    return Some(port);
                }
            }
        }
    }
    None
}

fn port_from_url(url: &str) -> Option<u16> {
    reqwest::Url::parse(url).ok()?.port()
}

/// 探活重试：GET {base}/healthz，约 30s 内成功即返回 true。
async fn wait_healthz(base_url: &str) -> bool {
    let Ok(client) = reqwest::Client::builder()
        .timeout(Duration::from_secs(2))
        .build()
    else {
        return false;
    };
    let url = format!("{}/healthz", base_url.trim_end_matches('/'));
    for _ in 0..60 {
        if let Ok(resp) = client.get(&url).send().await {
            if resp.status().is_success() {
                return true;
            }
        }
        tokio::time::sleep(Duration::from_millis(500)).await;
    }
    false
}

fn note_sidecar_ready(app: &AppHandle, base_url: String, payload: serde_json::Value) {
    let state = app.state::<ShellState>();
    *state.sidecar_url.lock().unwrap() = Some(base_url.clone());
    *state.sidecar_port.lock().unwrap() = port_from_url(&base_url);
    *state.sidecar_error.lock().unwrap() = None;
    let _ = app.emit("erdai:kernel-ready", payload.clone());
    // 主窗口导航到 Go Core 同源地址（bootPath 下发 session cookie 后跳 /chat）：
    // 前端 API 是相对路径，必须与 Go Core 同源，tauri:// 本地页调不到 API。
    if let Some(boot) = payload.get("bootPath").and_then(|v| v.as_str()) {
        let url = format!("{}{}", base_url.trim_end_matches('/'), boot);
        if let (Some(win), Ok(parsed)) = (
            app.get_webview_window("main"),
            url.parse::<tauri::Url>(),
        ) {
            let _ = win.navigate(parsed);
        }
    }
    // 探活只启动一次，避免多行日志重复重试。
    let should_probe = {
        let mut rt = state.runtime.lock().unwrap();
        if rt.sidecar_health_started {
            false
        } else {
            rt.sidecar_health_started = true;
            true
        }
    };
    if should_probe {
        let app2 = app.clone();
        tauri::async_runtime::spawn(async move {
            let ok = wait_healthz(&base_url).await;
            let state = app2.state::<ShellState>();
            state.runtime.lock().unwrap().sidecar_healthy = ok;
            if !ok {
                *state.sidecar_error.lock().unwrap() =
                    Some(format!("sidecar 已拉起但 /healthz 探活超时：{base_url}"));
            }
            let _ = app2.emit(
                "erdai:sidecar-health",
                serde_json::json!({ "ok": ok, "url": base_url }),
            );
        });
    }
}

/// 拉起 Go Core sidecar（--desktop --lite --port 0 --data-dir <app_data_dir>）。
/// 无 sidecar 文件/拉起失败时返回明确错误，调用方记录并继续启动（不阻断）。
fn spawn_sidecar(app: &AppHandle) -> Result<(), String> {
    {
        let state = app.state::<ShellState>();
        if state.sidecar.lock().unwrap().is_some() {
            return Ok(());
        }
    }
    let data_dir = app
        .path()
        .app_data_dir()
        .map_err(|e| format!("无法定位数据目录：{e}"))?;
    std::fs::create_dir_all(&data_dir).map_err(|e| format!("创建数据目录失败：{e}"))?;
    let sidecar = app
        .shell()
        .sidecar("nisoo-runtime")
        .map_err(|e| format!("sidecar 定位失败：{e}"))?
        .args([
            "--desktop",
            "--lite",
            "--port",
            "0",
            "--data-dir",
            &data_dir.to_string_lossy(),
        ]);
    let (mut rx, child) = sidecar.spawn().map_err(|e| {
        format!(
            "sidecar 拉起失败（本地内核未启动；请确认 nisoo-runtime 已随包分发到主程序同目录）：{e}"
        )
    })?;
    {
        let state = app.state::<ShellState>();
        *state.sidecar.lock().unwrap() = Some(child);
        *state.sidecar_error.lock().unwrap() = None;
        state.runtime.lock().unwrap().sidecar_health_started = false;
        state.runtime.lock().unwrap().sidecar_healthy = false;
    }
    let app2 = app.clone();
    tauri::async_runtime::spawn(async move {
        while let Some(event) = rx.recv().await {
            match event {
                CommandEvent::Stdout(bytes) => {
                    let line = String::from_utf8_lossy(&bytes).trim().to_string();
                    if line.is_empty() {
                        continue;
                    }
                    eprintln!("[nisoo-runtime] {line}");
                    if let Some(info) = parse_ready_banner_line(&line) {
                        note_sidecar_ready(
                            &app2,
                            info.admin_url.clone(),
                            serde_json::json!({
                                "ready": true,
                                "adminUrl": info.admin_url,
                                "coreUrl": info.core_url,
                                "bootPath": info.boot_path,
                                "dataDir": info.data_dir,
                                "version": info.version,
                                "port": port_from_url(&info.admin_url),
                            }),
                        );
                    } else if app2.state::<ShellState>().sidecar_url.lock().unwrap().is_none() {
                        if let Some(port) = extract_local_port(&line) {
                            note_sidecar_ready(
                                &app2,
                                format!("http://127.0.0.1:{port}"),
                                serde_json::json!({ "ready": true, "port": port }),
                            );
                        }
                    }
                }
                CommandEvent::Stderr(bytes) => {
                    let line = String::from_utf8_lossy(&bytes).trim().to_string();
                    if !line.is_empty() {
                        eprintln!("[nisoo-runtime:stderr] {line}");
                        let state = app2.state::<ShellState>();
                        let mut tail = state.sidecar_stderr_tail.lock().unwrap();
                        tail.push_back(line);
                        while tail.len() > 12 {
                            tail.pop_front();
                        }
                    }
                }
                CommandEvent::Error(e) => {
                    eprintln!("[nisoo-shell] sidecar 输出错误：{e}");
                }
                CommandEvent::Terminated(payload) => {
                    let state = app2.state::<ShellState>();
                    let quitting = state.runtime.lock().unwrap().quitting;
                    *state.sidecar.lock().unwrap() = None;
                    state.runtime.lock().unwrap().sidecar_healthy = false;
                    if !quitting {
                        let tail: Vec<String> =
                            state.sidecar_stderr_tail.lock().unwrap().iter().cloned().collect();
                        let msg = format!(
                            "sidecar 进程已退出（code={:?} signal={:?}）{}",
                            payload.code,
                            payload.signal,
                            if tail.is_empty() {
                                String::new()
                            } else {
                                format!("：{}", tail.join(" | "))
                            }
                        );
                        eprintln!("[nisoo-shell] {msg}");
                        *state.sidecar_error.lock().unwrap() = Some(msg.clone());
                        let _ = app2.emit(
                            "erdai:sidecar-exited",
                            serde_json::json!({ "message": msg }),
                        );
                    }
                }
                _ => {}
            }
        }
    });
    Ok(())
}

fn kill_sidecar(app: &AppHandle) {
    let state = app.state::<ShellState>();
    let child = state.sidecar.lock().unwrap().take();
    if let Some(child) = child {
        let _ = child.kill();
    }
    state.runtime.lock().unwrap().sidecar_healthy = false;
}

// ---------------------------------------------------------------------------
// Commands（与 desktopBridge.ts 一一对应；参数 camelCase 由 Tauri 自动映射）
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
    let mode = set_pet_display_mode_internal(&app, if pet { "medallion" } else { "off" })?;
    Ok(mode != "off")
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
        .ok_or("主窗口不存在".to_string())?;
    let now = win.is_always_on_top().map_err(|e| e.to_string())?;
    win.set_always_on_top(!now).map_err(|e| e.to_string())?;
    Ok(!now)
}

#[tauri::command]
fn set_foreground_sense(app: AppHandle, enabled: bool) -> Result<DesktopInfo, String> {
    update_config(&app, |cfg| cfg.foreground_sense_enabled = enabled)?;
    if !enabled {
        app.state::<ShellState>()
            .runtime
            .lock()
            .unwrap()
            .foreground_paused_until = None;
    }
    Ok(desktop_info(&app))
}

#[tauri::command]
fn pause_foreground_sense(app: AppHandle, minutes: u32) -> Result<DesktopInfo, String> {
    let until = if minutes == 0 {
        None
    } else {
        Some(now_unix() + minutes.min(480) as i64 * 60)
    };
    app.state::<ShellState>()
        .runtime
        .lock()
        .unwrap()
        .foreground_paused_until = until;
    Ok(desktop_info(&app))
}

#[tauri::command]
async fn get_foreground_snapshot(app: AppHandle) -> Result<ForegroundSnapshot, String> {
    let cfg = get_config(&app);
    let now = now_unix();
    if !cfg.foreground_sense_enabled {
        return Ok(ForegroundSnapshot {
            enabled: false,
            paused_until: String::new(),
            category: "disabled".to_string(),
            app_name: String::new(),
            safe_title: String::new(),
            blocked: false,
            updated_at: rfc3339_utc(now),
        });
    }
    let (paused_until, hidden) = {
        let state = app.state::<ShellState>();
        let rt = state.runtime.lock().unwrap();
        (rt.foreground_paused_until, rt.hidden_to_tray)
    };
    if let Some(until) = paused_until {
        if until > now {
            return Ok(ForegroundSnapshot {
                enabled: true,
                paused_until: rfc3339_utc(until),
                category: "idle".to_string(),
                app_name: String::new(),
                safe_title: "已暂停感知".to_string(),
                blocked: false,
                updated_at: rfc3339_utc(now),
            });
        }
    }
    if hidden {
        return Ok(ForegroundSnapshot {
            enabled: true,
            paused_until: String::new(),
            category: "idle".to_string(),
            app_name: String::new(),
            safe_title: "后台静默中".to_string(),
            blocked: false,
            updated_at: rfc3339_utc(now),
        });
    }
    let native = tauri::async_runtime::spawn_blocking(read_foreground_native)
        .await
        .map_err(|e| format!("前台感知任务失败：{e}"))?;
    match native {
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
    // arboard 在 Linux 主线程读剪贴板可能死锁，放阻塞线程池。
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
        // 无图片时对齐 Go 壳返回空串，不报错。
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
    handle_close_request(&app);
    Ok(())
}

#[tauri::command]
fn show_pet_menu(app: AppHandle) -> Result<(), String> {
    let menu = build_shell_menu(&app)?;
    // 桌宠窗可见时菜单挂桌宠窗，否则挂主窗。
    let target = app
        .get_webview_window("pet")
        .filter(|w| w.is_visible().unwrap_or(false))
        .or_else(|| app.get_webview_window("main"))
        .ok_or("无可用窗口弹出菜单".to_string())?;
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
            return Err(format!("安静时段{label}时间格式无效（应为 HH:MM）：{value}"));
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
        manager.enable().map_err(|e| format!("启用自启动失败：{e}"))?;
    } else {
        manager.disable().map_err(|e| format!("禁用自启动失败：{e}"))?;
    }
    manager
        .is_enabled()
        .map_err(|e| format!("读取自启动状态失败：{e}"))
}

#[tauri::command]
async fn test_remote_server(
    remote_url: String,
    remote_token: String,
) -> Result<RemoteProbeResult, String> {
    // 合并 TestRemoteServer / TestRemoteServerWithToken：token 空时用已存令牌。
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

async fn save_remote_connection_internal(
    app: &AppHandle,
    mode: &str,
    remote_url: &str,
    remote_token: &str,
    clear_token: bool,
) -> Result<DesktopInfo, String> {
    let next_mode = normalize_mode(mode);
    if next_mode == "remote" {
        let clean = normalize_http_base_url(remote_url)?;
        save_remote_token(app, remote_token, clear_token)?;
        let effective = load_remote_token().unwrap_or_default();
        let probe = probe_remote_server(&clean, &effective).await;
        update_config(app, |cfg| {
            cfg.mode = "remote".to_string();
            cfg.remote_url = clean.clone();
            if probe.ok {
                cfg.remote_edition = probe.edition.clone();
                cfg.pro_sync_contract = probe.pro_sync_contract.clone();
                cfg.remote_capabilities = probe.capabilities.clone();
            }
        })?;
        // 切云端后本地内核不再需要（对齐 Go 壳 stopActive）。
        kill_sidecar(app);
        apply_probe_result(app, &probe);
        // 探针失败仍保存模式（对齐 Go 壳），连接状态在 DesktopInfo 里如实呈现。
        return Ok(desktop_info(app));
    }
    // 切回本地：先尝试拉起 sidecar，失败明确记录但不阻断保存（无 sidecar
    // 文件的开发/云端版安装也能切回，错误经事件与日志上报）。
    save_remote_token(app, remote_token, clear_token)?;
    let clean_remote = if remote_url.trim().is_empty() {
        get_config(app).remote_url
    } else {
        normalize_http_base_url(remote_url).unwrap_or_else(|_| get_config(app).remote_url)
    };
    update_config(app, |cfg| {
        cfg.mode = "local".to_string();
        cfg.remote_url = clean_remote;
    })?;
    {
        let state = app.state::<ShellState>();
        let mut rt = state.runtime.lock().unwrap();
        rt.remote_connected = false;
        rt.remote_last_error = String::new();
        rt.auth_required = false;
        rt.auth_verified = false;
    }
    if let Err(e) = spawn_sidecar(app) {
        eprintln!("[nisoo-shell] {e}");
        *app.state::<ShellState>().sidecar_error.lock().unwrap() = Some(e.clone());
        let _ = app.emit("erdai:sidecar-error", serde_json::json!({ "message": e }));
    }
    let _ = app.emit("erdai:connection-status", desktop_info(app));
    Ok(desktop_info(app))
}

#[tauri::command]
async fn reconnect_remote_server(app: AppHandle) -> Result<DesktopInfo, String> {
    let cfg = get_config(&app);
    if cfg.mode != "remote" {
        // 本地模式重连 = 确保 sidecar 在跑。
        spawn_sidecar(&app)?;
        return Ok(desktop_info(&app));
    }
    if cfg.remote_url.trim().is_empty() {
        return Err("未配置远端 PRO 服务器地址".to_string());
    }
    let token = load_remote_token().unwrap_or_default();
    let probe = probe_remote_server(&cfg.remote_url, &token).await;
    apply_probe_result(&app, &probe);
    if !probe.ok {
        return Err(probe.message.clone());
    }
    Ok(desktop_info(&app))
}

// ---------------------------------------------------------------------------
// 入口：插件注册、托盘、热键（Alt+Space / Alt+Shift+S）、sidecar 拉起
// ---------------------------------------------------------------------------

fn main() {
    let quick_focus = Shortcut::new(Some(Modifiers::ALT), Code::Space);
    let quick_screenshot = Shortcut::new(Some(Modifiers::ALT | Modifiers::SHIFT), Code::KeyS);

    let app = tauri::Builder::default()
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
                    if event.state() != ShortcutState::Pressed {
                        return;
                    }
                    if shortcut == &quick_focus {
                        toggle_quick_chat(app);
                    } else if shortcut == &quick_screenshot {
                        trigger_quick_screenshot(app.clone());
                    }
                })
                .build(),
        )
        .manage(ShellState::default())
        .on_menu_event(|app, event| handle_menu_event(app, event.id.as_ref()))
        .on_window_event(|window, event| {
            if window.label() == "main" {
                if let WindowEvent::CloseRequested { api, .. } = event {
                    let app = window.app_handle().clone();
                    let quitting =
                        app.state::<ShellState>().runtime.lock().unwrap().quitting;
                    if !quitting {
                        api.prevent_close();
                        handle_close_request(&app);
                    }
                }
            }
        })
        .setup(move |app| {
            let handle = app.handle().clone();
            // Unix SIGTERM/SIGINT 时先杀 sidecar 再退出，避免 Go Core 孤儿进程。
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
            ensure_config_loaded(&handle);
            let cfg = get_config(&handle);

            // 注册全局热键（失败不阻断启动，状态如实进 DesktopInfo.hotkey）。
            let focus_ok = handle.global_shortcut().register(quick_focus).is_ok();
            let shot_ok = handle.global_shortcut().register(quick_screenshot).is_ok();
            {
                let state = handle.state::<ShellState>();
                let mut rt = state.runtime.lock().unwrap();
                rt.hotkey_focus_ok = focus_ok;
                rt.hotkey_screenshot_ok = shot_ok;
            }
            if !focus_ok || !shot_ok {
                eprintln!(
                    "[nisoo-shell] 全局热键注册结果：Alt+Space={focus_ok} Alt+Shift+S={shot_ok}（可能被其他程序占用）"
                );
            }

            // 托盘菜单（条目对齐 Go 壳）。
            match build_shell_menu(&handle) {
                Ok(menu) => {
                    let tray = TrayIconBuilder::new()
                        .menu(&menu)
                        .tooltip("Nisoo · Alt+Space 呼出 · Alt+Shift+S 截屏")
                        // 菜单事件统一走 Builder::on_menu_event，避免托盘+全局双触发。
                        .build(app);
                    match tray {
                        Ok(_) => {
                            handle.state::<ShellState>().runtime.lock().unwrap().tray_ready = true;
                        }
                        Err(e) => eprintln!("[nisoo-shell] 托盘创建失败：{e}"),
                    }
                }
                Err(e) => eprintln!("[nisoo-shell] 托盘菜单构建失败：{e}"),
            }

            // 启动形态：startInPetMode 进桌宠（存的形态优先），否则主窗
            // （miniMode 持久化时恢复迷你窗）；非桌宠启动清掉残留 pet 形态。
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
                if let Some(pet) = handle.get_webview_window("pet") {
                    let _ = pet.hide();
                }
                if cfg.mini_mode {
                    let _ = set_mini_mode_internal(&handle, true);
                } else {
                    show_main_window(&handle);
                }
            }

            // 连接模式：remote 只探活不拉本地内核；local 拉 sidecar，
            // 失败明确报错（日志+事件）但不阻断启动。
            if cfg.mode == "remote" && !cfg.remote_url.trim().is_empty() {
                let handle2 = handle.clone();
                let url = cfg.remote_url.clone();
                tauri::async_runtime::spawn(async move {
                    let token = load_remote_token().unwrap_or_default();
                    let probe = probe_remote_server(&url, &token).await;
                    apply_probe_result(&handle2, &probe);
                });
            } else if let Err(e) = spawn_sidecar(&handle) {
                eprintln!("[nisoo-shell] {e}");
                *handle.state::<ShellState>().sidecar_error.lock().unwrap() = Some(e.clone());
                let _ = handle.emit("erdai:sidecar-error", serde_json::json!({ "message": e }));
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
        .build(tauri::generate_context!())
        .expect("nisoo 桌面壳启动失败");

    app.run(|app, event| {
        if let RunEvent::Exit = event {
            kill_sidecar(app);
        }
    });
}

// 事件清单（壳 → 前端）：
// - erdai:quick-focus          Alt+Space 唤起，payload { mini }
// - erdai:quick-screenshot     快速截屏完成，payload { image: dataUri }
// - erdai:quick-screenshot-error 快速截屏失败，payload { message }
// - erdai:pet-mode             桌宠模式变化，payload { pet, displayMode }
// - erdai:desktop-notification 通知（安静时段不发），payload { title, body }
// - erdai:connection-status    连接状态变化，payload DesktopInfo
// - erdai:kernel-ready         sidecar 就绪行，payload { ready, adminUrl, coreUrl, bootPath, version, port }
// - erdai:sidecar-health       sidecar /healthz 探活结果，payload { ok, url }
// - erdai:sidecar-error        sidecar 拉起失败，payload { message }
// - erdai:sidecar-exited       sidecar 意外退出，payload { message }
// - erdai:care-nudge           护肝提醒（逻辑在 Go Core，壳不产生）

#[cfg(test)]
mod tests {
    use super::*;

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
        let line = r#"noise ERDAI_DESKTOP_READY:{"ready":true,"adminUrl":"http://127.0.0.1:43123","coreUrl":"http://127.0.0.1:43124","bootPath":"/chat?desktop=1","version":"1.4.0"}"#;
        let info = parse_ready_banner_line(line).expect("banner");
        assert_eq!(port_from_url(&info.admin_url), Some(43123));
        assert_eq!(
            extract_local_port("listening on http://127.0.0.1:8080/x"),
            Some(8080)
        );
        assert_eq!(extract_local_port("no port here"), None);
    }

    #[test]
    fn semver_and_url_normalize() {
        assert!(semver_less_than("1.4.0", "1.5.0"));
        assert!(!semver_less_than("v1.4.0", "1.4.0"));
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
}
