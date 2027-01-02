use std::time::{Duration, Instant};

use serde::Serialize;
use tauri::{AppHandle, Emitter, Manager};

use crate::sidecar::{kill_sidecar, spawn_sidecar};
use crate::state::{
    desktop_info, get_config, is_zero_i64, lock_unpoisoned, normalize_mode, now_unix,
    shared_http_client, update_config, DesktopInfo, ShellState, API_COMPAT_VERSION,
    KEYRING_SERVICE, KEYRING_USER,
};

// ---------------------------------------------------------------------------
// keyring：remote token
// ---------------------------------------------------------------------------

pub fn load_remote_token() -> Option<String> {
    let entry = keyring::Entry::new(KEYRING_SERVICE, KEYRING_USER).ok()?;
    match entry.get_password() {
        Ok(pw) if !pw.trim().is_empty() => Some(pw),
        _ => None,
    }
}

/// 保存/清除 token，返回保存后是否持有 token。keyring 不可用时明确报错，不静默落明文。
pub fn save_remote_token(app: &AppHandle, token: &str, clear: bool) -> Result<bool, String> {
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
    lock_unpoisoned(&app.state::<ShellState>().runtime).has_remote_token = Some(has);
    Ok(has)
}

pub fn has_remote_token(app: &AppHandle) -> bool {
    let state = app.state::<ShellState>();
    if let Some(has) = lock_unpoisoned(&state.runtime).has_remote_token {
        return has;
    }
    let has = load_remote_token().is_some();
    lock_unpoisoned(&state.runtime).has_remote_token = Some(has);
    has
}

// ---------------------------------------------------------------------------
// RemoteProbeResult & 版本门禁 / 鉴权探活
// ---------------------------------------------------------------------------

#[derive(Serialize, Clone, Default)]
#[serde(rename_all = "camelCase")]
pub struct RemoteProbeResult {
    pub ok: bool,
    #[serde(skip_serializing_if = "String::is_empty")]
    pub version: String,
    #[serde(skip_serializing_if = "String::is_empty")]
    pub min_client_version: String,
    #[serde(skip_serializing_if = "is_zero_i64")]
    pub api_compat_version: i64,
    #[serde(skip_serializing_if = "std::ops::Not::not")]
    pub version_incompatible: bool,
    #[serde(skip_serializing_if = "is_zero_i64")]
    pub schema_version: i64,
    #[serde(skip_serializing_if = "String::is_empty")]
    pub edition: String,
    #[serde(skip_serializing_if = "String::is_empty")]
    pub deployment_mode: String,
    #[serde(skip_serializing_if = "String::is_empty")]
    pub pro_sync_contract: String,
    #[serde(skip_serializing_if = "Vec::is_empty")]
    pub capabilities: Vec<String>,
    #[serde(skip_serializing_if = "is_zero_i64")]
    pub latency_ms: i64,
    pub has_remote_token: bool,
    pub auth_required: bool,
    pub auth_verified: bool,
    pub message: String,
}

pub fn normalize_http_base_url(raw: &str) -> Result<String, String> {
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

pub fn parse_semver(raw: &str) -> Option<[i64; 3]> {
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

pub fn semver_less_than(a: &str, b: &str) -> bool {
    match (parse_semver(a), parse_semver(b)) {
        (Some(pa), Some(pb)) => pa < pb,
        _ => false,
    }
}

pub async fn probe_remote_server(raw_url: &str, token: &str) -> RemoteProbeResult {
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
    let client = shared_http_client();
    let started = Instant::now();
    let mut req = client
        .get(format!("{base}/healthz"))
        .timeout(Duration::from_secs(4))
        .header("Accept", "application/json");
    if has_token {
        req = req
            .header("Authorization", format!("Bearer {token}"))
            .header("X-Nisoo-Admin-Token", &token)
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
    let data = payload
        .get("data")
        .cloned()
        .unwrap_or(serde_json::Value::Null);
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

    let mut auth_req = client
        .get(format!("{base}/api/v1/companion/voice-mode"))
        .timeout(Duration::from_secs(4))
        .header("Accept", "application/json");
    if has_token {
        auth_req = auth_req
            .header("Authorization", format!("Bearer {token}"))
            .header("X-Nisoo-Admin-Token", &token)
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

pub fn apply_probe_result(app: &AppHandle, probe: &RemoteProbeResult) {
    {
        let state = app.state::<ShellState>();
        let mut rt = lock_unpoisoned(&state.runtime);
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
    let _ = app.emit("nisoo:connection-status", desktop_info(app));
}

pub async fn save_remote_connection_internal(
    app: &AppHandle,
    mode: &str,
    remote_url: &str,
    remote_token: &str,
    clear_token: bool,
) -> Result<DesktopInfo, String> {
    let normalized = normalize_mode(mode);
    if normalized == "remote" {
        let base = normalize_http_base_url(remote_url)?;
        let effective_token = if clear_token {
            String::new()
        } else if !remote_token.trim().is_empty() {
            remote_token.trim().to_string()
        } else {
            load_remote_token().unwrap_or_default()
        };
        let probe = probe_remote_server(&base, &effective_token).await;
        if !probe.ok {
            return Err(probe.message);
        }
        let _ = save_remote_token(app, remote_token, clear_token)?;
        update_config(app, |cfg| {
            cfg.mode = "remote".to_string();
            cfg.remote_url = base.clone();
            cfg.remote_edition = probe.edition.clone();
            cfg.pro_sync_contract = probe.pro_sync_contract.clone();
            cfg.remote_capabilities = probe.capabilities.clone();
        })?;
        kill_sidecar(app);
        apply_probe_result(app, &probe);
        if let (Some(win), Ok(parsed)) = (
            app.get_webview_window("main"),
            format!("{base}/chat?desktop=1").parse::<tauri::Url>(),
        ) {
            let _ = win.navigate(parsed);
        }
    } else {
        if clear_token || !remote_token.trim().is_empty() {
            let _ = save_remote_token(app, remote_token, clear_token)?;
        }
        update_config(app, |cfg| {
            cfg.mode = "local".to_string();
        })?;
        {
            let state = app.state::<ShellState>();
            let mut rt = lock_unpoisoned(&state.runtime);
            rt.remote_connected = false;
            rt.remote_last_error = String::new();
            rt.auth_required = false;
            rt.auth_verified = false;
        }
        if let Err(e) = spawn_sidecar(app) {
            eprintln!("[nisoo-shell] 切换本机模式拉起 sidecar 失败：{e}");
        }
        let _ = app.emit("nisoo:connection-status", desktop_info(app));
    }
    Ok(desktop_info(app))
}

pub async fn reconnect_remote_server_internal(app: &AppHandle) -> Result<DesktopInfo, String> {
    let cfg = get_config(app);
    if cfg.mode != "remote" {
        return Ok(desktop_info(app));
    }
    let token = load_remote_token().unwrap_or_default();
    let probe = probe_remote_server(&cfg.remote_url, &token).await;
    apply_probe_result(app, &probe);
    if !probe.ok {
        return Err(probe.message);
    }
    Ok(desktop_info(app))
}
