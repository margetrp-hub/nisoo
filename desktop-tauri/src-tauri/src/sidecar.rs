use std::time::Duration;

use serde::Deserialize;
use tauri::{AppHandle, Emitter, Manager};
use tauri_plugin_shell::{process::CommandEvent, ShellExt};

use crate::state::{
    lock_unpoisoned, resolve_nisoo_data_dir, shared_http_client, ShellState, READY_BANNER_PREFIX,
};

/// Sidecar 崩溃自动自愈上限（指数退避 1s -> 3s）。
const MAX_AUTO_RESTARTS: u8 = 2;

// ---------------------------------------------------------------------------
// Windows Job Object：主壳意外终止/被强杀时由内核自动回收 Go sidecar（0 孤儿进程）
// ---------------------------------------------------------------------------

#[cfg(windows)]
mod win_job {
    use std::sync::OnceLock;
    use windows::core::PCWSTR;
    use windows::Win32::Foundation::{CloseHandle, HANDLE};
    use windows::Win32::System::JobObjects::{
        AssignProcessToJobObject, CreateJobObjectW, JobObjectExtendedLimitInformation,
        SetInformationJobObject, JOBOBJECT_EXTENDED_LIMIT_INFORMATION,
        JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE,
    };
    use windows::Win32::System::Threading::{OpenProcess, PROCESS_SET_QUOTA, PROCESS_TERMINATE};

    struct JobHandle(usize);
    unsafe impl Send for JobHandle {}
    unsafe impl Sync for JobHandle {}

    static JOB: OnceLock<Option<JobHandle>> = OnceLock::new();

    fn get_or_init_job() -> Option<HANDLE> {
        let holder = JOB.get_or_init(|| unsafe {
            let Ok(job) = CreateJobObjectW(None, PCWSTR::null()) else {
                return None;
            };
            let mut info = JOBOBJECT_EXTENDED_LIMIT_INFORMATION::default();
            info.BasicLimitInformation.LimitFlags = JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE;
            let ok = SetInformationJobObject(
                job,
                JobObjectExtendedLimitInformation,
                &info as *const _ as *const std::ffi::c_void,
                std::mem::size_of::<JOBOBJECT_EXTENDED_LIMIT_INFORMATION>() as u32,
            );
            if ok.is_err() {
                let _ = CloseHandle(job);
                return None;
            }
            Some(JobHandle(job.0 as usize))
        });
        holder
            .as_ref()
            .map(|h| HANDLE(h.0 as *mut std::ffi::c_void))
    }

    pub fn bind_child_pid(pid: u32) {
        if pid == 0 {
            return;
        }
        let Some(job) = get_or_init_job() else {
            return;
        };
        unsafe {
            if let Ok(proc_handle) = OpenProcess(PROCESS_SET_QUOTA | PROCESS_TERMINATE, false, pid)
            {
                if let Err(e) = AssignProcessToJobObject(job, proc_handle) {
                    eprintln!("[nisoo-shell] Job Object 绑定 sidecar(pid={pid}) 失败：{e}");
                }
                let _ = CloseHandle(proc_handle);
            }
        }
    }
}

#[cfg(not(windows))]
mod win_job {
    pub fn bind_child_pid(_pid: u32) {}
}

// ---------------------------------------------------------------------------
// Sidecar 生命周期：拉起、就绪行/端口解析、探活重试、自动自愈与退出清理
// ---------------------------------------------------------------------------

#[derive(Deserialize, Default)]
#[serde(rename_all = "camelCase")]
pub struct KernelReadyInfo {
    #[serde(default)]
    pub ready: bool,
    #[serde(default)]
    pub admin_url: String,
    #[serde(default)]
    pub core_url: String,
    #[serde(default)]
    pub boot_path: String,
    #[serde(default)]
    pub data_dir: String,
    #[serde(default)]
    pub version: String,
}

pub fn parse_ready_banner_line(line: &str) -> Option<KernelReadyInfo> {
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
pub fn extract_local_port(line: &str) -> Option<u16> {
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

pub fn port_from_url(url: &str) -> Option<u16> {
    reqwest::Url::parse(url).ok()?.port()
}

/// 探活重试：GET {base}/healthz，复用全局 HTTP 客户端，约 30s 内成功即返回 true。
async fn wait_healthz(base_url: &str) -> bool {
    let client = shared_http_client();
    let url = format!("{}/healthz", base_url.trim_end_matches('/'));
    for _ in 0..60 {
        if let Ok(resp) = client
            .get(&url)
            .timeout(Duration::from_secs(2))
            .send()
            .await
        {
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
    *lock_unpoisoned(&state.sidecar_url) = Some(base_url.clone());
    *lock_unpoisoned(&state.sidecar_port) = port_from_url(&base_url);
    *lock_unpoisoned(&state.sidecar_error) = None;
    let _ = app.emit("nisoo:kernel-ready", payload.clone());

    if let Some(boot) = payload.get("bootPath").and_then(|v| v.as_str()) {
        let url = format!("{}{}", base_url.trim_end_matches('/'), boot);
        if let (Some(win), Ok(parsed)) = (app.get_webview_window("main"), url.parse::<tauri::Url>())
        {
            let _ = win.navigate(parsed);
        }
    }

    let should_probe = {
        let mut rt = lock_unpoisoned(&state.runtime);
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
            {
                let mut rt = lock_unpoisoned(&state.runtime);
                rt.sidecar_healthy = ok;
                if ok {
                    rt.sidecar_restart_attempts = 0;
                }
            }
            if !ok {
                *lock_unpoisoned(&state.sidecar_error) =
                    Some(format!("sidecar 已拉起但 /healthz 探活超时：{base_url}"));
            }
            let _ = app2.emit(
                "nisoo:sidecar-health",
                serde_json::json!({ "ok": ok, "url": base_url }),
            );
        });
    }
}

/// 拉起 Go Core sidecar（--desktop --lite --port 0 --data-dir <app_data_dir>）。
pub fn spawn_sidecar(app: &AppHandle) -> Result<(), String> {
    {
        let state = app.state::<ShellState>();
        if lock_unpoisoned(&state.sidecar).is_some() {
            return Ok(());
        }
    }
    let data_dir = resolve_nisoo_data_dir(app)?;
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
    // 立即绑定进 Windows Job Object，壳被强杀或崩溃时自动终止 Go 内核，杜绝孤儿进程。
    win_job::bind_child_pid(child.pid());
    {
        let state = app.state::<ShellState>();
        *lock_unpoisoned(&state.sidecar) = Some(child);
        *lock_unpoisoned(&state.sidecar_error) = None;
        *lock_unpoisoned(&state.sidecar_url) = None;
        *lock_unpoisoned(&state.sidecar_port) = None;
        let mut rt = lock_unpoisoned(&state.runtime);
        rt.sidecar_health_started = false;
        rt.sidecar_healthy = false;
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
                    } else if lock_unpoisoned(&app2.state::<ShellState>().sidecar_url).is_none() {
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
                        let mut tail = lock_unpoisoned(&state.sidecar_stderr_tail);
                        tail.push_back(line);
                        while tail.len() > 16 {
                            tail.pop_front();
                        }
                    }
                }
                CommandEvent::Error(e) => {
                    eprintln!("[nisoo-shell] sidecar 输出错误：{e}");
                }
                CommandEvent::Terminated(payload) => {
                    let (quitting, attempt_next) = {
                        let state = app2.state::<ShellState>();
                        *lock_unpoisoned(&state.sidecar) = None;
                        let mut rt = lock_unpoisoned(&state.runtime);
                        rt.sidecar_healthy = false;
                        if rt.quitting {
                            (true, None)
                        } else if rt.sidecar_restart_attempts < MAX_AUTO_RESTARTS {
                            rt.sidecar_restart_attempts += 1;
                            (false, Some(rt.sidecar_restart_attempts))
                        } else {
                            (false, None)
                        }
                    };
                    if quitting {
                        break;
                    }
                    if let Some(attempt) = attempt_next {
                        let backoff_secs = if attempt == 1 { 1 } else { 3 };
                        eprintln!(
                            "[nisoo-shell] sidecar 意外退出（code={:?}），{backoff_secs}s 后尝试第 {attempt}/{MAX_AUTO_RESTARTS} 次自动拉起",
                            payload.code
                        );
                        let retry_app = app2.clone();
                        tauri::async_runtime::spawn(async move {
                            tokio::time::sleep(Duration::from_secs(backoff_secs)).await;
                            let quitting_now =
                                lock_unpoisoned(&retry_app.state::<ShellState>().runtime).quitting;
                            if !quitting_now {
                                if let Err(err) = spawn_sidecar(&retry_app) {
                                    eprintln!("[nisoo-shell] sidecar 自动拉起失败：{err}");
                                }
                            }
                        });
                        break;
                    }
                    let state = app2.state::<ShellState>();
                    let tail: Vec<String> = lock_unpoisoned(&state.sidecar_stderr_tail)
                        .iter()
                        .cloned()
                        .collect();
                    let msg = format!(
                        "sidecar 进程已退出（code={:?} signal={:?}，已重试 {MAX_AUTO_RESTARTS} 次）{}",
                        payload.code,
                        payload.signal,
                        if tail.is_empty() {
                            String::new()
                        } else {
                            format!("：{}", tail.join(" | "))
                        }
                    );
                    eprintln!("[nisoo-shell] {msg}");
                    *lock_unpoisoned(&state.sidecar_error) = Some(msg.clone());
                    let _ = app2.emit(
                        "nisoo:sidecar-exited",
                        serde_json::json!({ "message": msg }),
                    );
                    break;
                }
                _ => {}
            }
        }
    });
    Ok(())
}

pub fn kill_sidecar(app: &AppHandle) {
    let state = app.state::<ShellState>();
    let child = lock_unpoisoned(&state.sidecar).take();
    if let Some(child) = child {
        let _ = child.kill();
    }
    lock_unpoisoned(&state.runtime).sidecar_healthy = false;
}
