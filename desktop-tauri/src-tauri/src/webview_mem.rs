//! Nisoo `RichInteractive` 档位 WebView2 安全内存治理模块。
//!
//! 严格红线（面向语音通话、TTS、Three.js 家园、2.5D/Live2D、多图预览与长流式对话）：
//! - 绝不启用 `--mute-audio` / `--disable-speech-api`（保护语音通话、TTS 播报与语音输入）；
//! - 绝不启用 `--enable-low-end-device-mode` 或 `--js-flags=--max-old-space-size=64`（防止 Three.js / Live2D / 多图场景 OOM 白屏）；
//! - 仅在隐藏到托盘且「前端无活跃通话/媒体 + WebView2 文档未在播放音频（ICoreWebView2_8::IsDocumentPlayingAudio）」双重安全确认后，
//!   才触发 `ICoreWebView2_3::TrySuspend`，否则仅降内存水位与归还空闲物理页，确保后台语音/TTS 零中断。

use std::sync::atomic::{AtomicBool, Ordering};

use tauri::WebviewWindow;

/// 仅禁用 Edge 无害界面噪声与后台遥测，完整保留音频、语音 API、WebGL/Three.js 与默认 V8 堆空间。
pub const RICH_INTERACTIVE_WEBVIEW_ARGS: &str =
    "--disable-features=msWebOOUI,msEdgeMouseGestureDefaultEnabled,Translate,MediaRouter --disable-background-networking --disable-component-update --disable-domain-reliability";

static MEDIA_ACTIVE: AtomicBool = AtomicBool::new(false);

pub fn set_media_active(active: bool) {
    MEDIA_ACTIVE.store(active, Ordering::SeqCst);
}

pub fn is_media_active() -> bool {
    MEDIA_ACTIVE.load(Ordering::SeqCst)
}

/// 判断是否允许执行 WebView2 `TrySuspend`（语音通话、TTS 或任意音频活跃时坚决禁止挂起）
pub fn should_allow_suspend(media_active: bool, document_playing_audio: bool) -> bool {
    !media_active && !document_playing_audio
}

#[cfg(windows)]
pub fn configure_rich_interactive_profile() {
    if std::env::var_os("WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS").is_none() {
        std::env::set_var(
            "WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS",
            RICH_INTERACTIVE_WEBVIEW_ARGS,
        );
    }
}

#[cfg(not(windows))]
pub fn configure_rich_interactive_profile() {}

/// 微软官方 WebView2 内存水位控制（ICoreWebView2_19::SetMemoryUsageTargetLevel）
#[cfg(windows)]
pub fn set_webview_memory_low(win: &WebviewWindow, low: bool) {
    use webview2_com::Microsoft::Web::WebView2::Win32::{
        ICoreWebView2_19, COREWEBVIEW2_MEMORY_USAGE_TARGET_LEVEL_LOW,
        COREWEBVIEW2_MEMORY_USAGE_TARGET_LEVEL_NORMAL,
    };
    use windows::core::Interface;
    let _ = win.with_webview(move |wv| unsafe {
        if let Ok(core) = wv.controller().CoreWebView2() {
            if let Ok(wv19) = core.cast::<ICoreWebView2_19>() {
                let level = if low {
                    COREWEBVIEW2_MEMORY_USAGE_TARGET_LEVEL_LOW
                } else {
                    COREWEBVIEW2_MEMORY_USAGE_TARGET_LEVEL_NORMAL
                };
                let _ = wv19.SetMemoryUsageTargetLevel(level);
            }
        }
    });
}

#[cfg(not(windows))]
pub fn set_webview_memory_low(_win: &WebviewWindow, _low: bool) {}

/// 隐藏到托盘时的安全挂起：
/// 1. 始终下调 WebView2 内存目标水位至 Low（无副作用）；
/// 2. 仅当显式 `MEDIA_ACTIVE == false` 且原生 `ICoreWebView2_8::IsDocumentPlayingAudio == false` 时，
///    才调用 `TrySuspend`，彻底保护后台语音通话与 TTS 播报不被静音或卡死。
#[cfg(windows)]
pub fn suspend_webview_if_safe(win: &WebviewWindow) {
    use webview2_com::Microsoft::Web::WebView2::Win32::{ICoreWebView2_3, ICoreWebView2_8};
    use webview2_com::TrySuspendCompletedHandler;
    use windows::core::{Interface, BOOL};

    set_webview_memory_low(win, true);
    if is_media_active() {
        return;
    }
    let _ = win.with_webview(move |wv| unsafe {
        if let Ok(core) = wv.controller().CoreWebView2() {
            let mut playing = BOOL(0);
            if let Ok(wv8) = core.cast::<ICoreWebView2_8>() {
                let _ = wv8.IsDocumentPlayingAudio(&mut playing);
            }
            if !should_allow_suspend(is_media_active(), playing.as_bool()) {
                return;
            }
            if let Ok(wv3) = core.cast::<ICoreWebView2_3>() {
                let handler = TrySuspendCompletedHandler::create(Box::new(|_, _| Ok(())));
                let _ = wv3.TrySuspend(&handler);
            }
        }
    });
}

#[cfg(not(windows))]
pub fn suspend_webview_if_safe(_win: &WebviewWindow) {}

/// 窗口重新显示时立即恢复 WebView2 并切回正常内存水位
#[cfg(windows)]
pub fn resume_webview(win: &WebviewWindow) {
    use webview2_com::Microsoft::Web::WebView2::Win32::ICoreWebView2_3;
    use windows::core::Interface;
    set_webview_memory_low(win, false);
    let _ = win.with_webview(move |wv| unsafe {
        if let Ok(core) = wv.controller().CoreWebView2() {
            if let Ok(wv3) = core.cast::<ICoreWebView2_3>() {
                let _ = wv3.Resume();
            }
        }
    });
}

#[cfg(not(windows))]
pub fn resume_webview(_win: &WebviewWindow) {}

/// 隐藏到托盘或冷启稳定后主动归还壳进程空闲物理页
#[cfg(windows)]
pub fn trim_process_working_set() {
    use windows::Win32::System::ProcessStatus::K32EmptyWorkingSet;
    use windows::Win32::System::Threading::GetCurrentProcess;
    unsafe {
        let _ = K32EmptyWorkingSet(GetCurrentProcess());
    }
}

#[cfg(not(windows))]
pub fn trim_process_working_set() {}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn rich_interactive_profile_never_breaks_audio_speech_or_3d_heap() {
        for forbidden in [
            "--mute-audio",
            "--disable-speech-api",
            "--enable-low-end-device-mode",
            "--max-old-space-size=64",
            "--renderer-process-limit=1",
        ] {
            assert!(
                !RICH_INTERACTIVE_WEBVIEW_ARGS.contains(forbidden),
                "Nisoo RichInteractive profile must never include {forbidden}"
            );
        }
    }

    #[test]
    fn suspend_guard_blocks_when_call_or_audio_active() {
        assert!(should_allow_suspend(false, false));
        assert!(!should_allow_suspend(true, false));
        assert!(!should_allow_suspend(false, true));
        assert!(!should_allow_suspend(true, true));
    }
}
