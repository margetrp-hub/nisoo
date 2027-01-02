use serde::Serialize;

use crate::state::{now_unix, rfc3339_utc};

#[derive(Serialize, Clone)]
#[serde(rename_all = "camelCase")]
pub struct ForegroundSnapshot {
    pub enabled: bool,
    #[serde(skip_serializing_if = "String::is_empty")]
    pub paused_until: String,
    /// coding | writing | browsing | media | idle | privacy_shielded | disabled
    pub category: String,
    #[serde(skip_serializing_if = "String::is_empty")]
    pub app_name: String,
    #[serde(skip_serializing_if = "String::is_empty")]
    pub safe_title: String,
    pub blocked: bool,
    pub updated_at: String,
}

const FOREGROUND_PRIVACY_KEYWORDS: &[&str] = &[
    "1password",
    "bitwarden",
    "keepass",
    "lastpass",
    "dashlane",
    "enpass",
    "nordpass",
    "authenticator",
    "authy",
    "inprivate",
    "incognito",
    "private browsing",
    "无痕",
    "隐私浏览",
    "隐身窗口",
    "alipay",
    "支付宝",
    "wechat pay",
    "微信支付",
    "网银",
    "银行",
    "paypal",
    "stripe checkout",
    "checkout",
    "付款",
    "支付",
    "收银台",
    "login",
    "sign in",
    "log in",
    "登录",
    "密码",
    "password",
    "passkey",
    "otp",
    "验证码",
    "metamask",
    "ledger live",
    "trezor",
    "seed phrase",
    "助记词",
    "私钥",
    "private key",
    "keychain",
    "credential manager",
    "凭据管理器",
    "windows 安全中心",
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
pub fn sanitize_foreground_window(raw_title: &str, proc_path: &str) -> ForegroundSnapshot {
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

// Variants are constructed selectively across Windows, Linux, and macOS cfg targets.
#[allow(dead_code)]
pub enum ForegroundError {
    Unavailable(String),
    Fatal(String),
}

#[cfg(target_os = "linux")]
pub fn read_foreground_native() -> Result<(String, String), ForegroundError> {
    use x11rb::connection::Connection as _;
    use x11rb::protocol::xproto::{AtomEnum, ConnectionExt as _};
    use x11rb::rust_connection::RustConnection;

    if std::env::var_os("DISPLAY")
        .map(|v| v.is_empty())
        .unwrap_or(true)
    {
        return Err(ForegroundError::Unavailable(
            "无 DISPLAY（Wayland 或无图形会话），前台感知不可用".to_string(),
        ));
    }
    let (conn, screen_num) = RustConnection::connect(None)
        .map_err(|e| ForegroundError::Unavailable(format!("X11 连接失败，前台感知不可用：{e}")))?;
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
    let win = reply.value32().and_then(|mut it| it.next()).unwrap_or(0);
    if win == 0 {
        return Ok((String::new(), String::new()));
    }
    let get_text = |atom: u32, type_atom: AtomEnum| -> String {
        conn.get_property(false, win, atom, type_atom, 0, 1024)
            .ok()
            .and_then(|c| c.reply().ok())
            .map(|r| {
                String::from_utf8_lossy(&r.value)
                    .trim_end_matches('\0')
                    .to_string()
            })
            .unwrap_or_default()
    };
    let mut title = String::new();
    if let (Ok(name_atom), Ok(utf8_atom)) = (intern(b"_NET_WM_NAME"), intern(b"UTF8_STRING")) {
        title = conn
            .get_property(false, win, name_atom, utf8_atom, 0, 1024)
            .ok()
            .and_then(|c| c.reply().ok())
            .map(|r| {
                String::from_utf8_lossy(&r.value)
                    .trim_end_matches('\0')
                    .to_string()
            })
            .unwrap_or_default();
    }
    if title.trim().is_empty() {
        title = get_text(AtomEnum::WM_NAME.into(), AtomEnum::STRING);
    }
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
pub fn read_foreground_native() -> Result<(String, String), ForegroundError> {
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
pub fn read_foreground_native() -> Result<(String, String), ForegroundError> {
    Err(ForegroundError::Fatal(
        "macOS 前台感知尚未接入（NSWorkspace 实现待 CI 真机验证）".to_string(),
    ))
}

#[cfg(not(any(target_os = "linux", windows, target_os = "macos")))]
pub fn read_foreground_native() -> Result<(String, String), ForegroundError> {
    Err(ForegroundError::Fatal("当前平台不支持前台感知".to_string()))
}
