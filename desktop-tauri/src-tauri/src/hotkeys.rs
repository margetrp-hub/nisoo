//! 全局热键解析、规范化与热切换（持久化到 shell-config.json）。

use tauri::{AppHandle, Manager};
use tauri_plugin_global_shortcut::{Code, GlobalShortcutExt, Modifiers, Shortcut};

use crate::logging::log_shell;
use crate::state::{lock_unpoisoned, ShellState};

pub const DEFAULT_HOTKEY_FOCUS: &str = "Alt+Space";
pub const DEFAULT_HOTKEY_SCREENSHOT: &str = "Alt+Shift+S";

fn parse_key_code(token: &str) -> Option<(Code, &'static str)> {
    match token.to_ascii_uppercase().as_str() {
        "SPACE" => Some((Code::Space, "Space")),
        "ENTER" | "RETURN" => Some((Code::Enter, "Enter")),
        "TAB" => Some((Code::Tab, "Tab")),
        "BACKQUOTE" | "`" => Some((Code::Backquote, "Backquote")),
        "MINUS" | "-" => Some((Code::Minus, "Minus")),
        "EQUAL" | "=" => Some((Code::Equal, "Equal")),
        "A" => Some((Code::KeyA, "A")),
        "B" => Some((Code::KeyB, "B")),
        "C" => Some((Code::KeyC, "C")),
        "D" => Some((Code::KeyD, "D")),
        "E" => Some((Code::KeyE, "E")),
        "F" => Some((Code::KeyF, "F")),
        "G" => Some((Code::KeyG, "G")),
        "H" => Some((Code::KeyH, "H")),
        "I" => Some((Code::KeyI, "I")),
        "J" => Some((Code::KeyJ, "J")),
        "K" => Some((Code::KeyK, "K")),
        "L" => Some((Code::KeyL, "L")),
        "M" => Some((Code::KeyM, "M")),
        "N" => Some((Code::KeyN, "N")),
        "O" => Some((Code::KeyO, "O")),
        "P" => Some((Code::KeyP, "P")),
        "Q" => Some((Code::KeyQ, "Q")),
        "R" => Some((Code::KeyR, "R")),
        "S" => Some((Code::KeyS, "S")),
        "T" => Some((Code::KeyT, "T")),
        "U" => Some((Code::KeyU, "U")),
        "V" => Some((Code::KeyV, "V")),
        "W" => Some((Code::KeyW, "W")),
        "X" => Some((Code::KeyX, "X")),
        "Y" => Some((Code::KeyY, "Y")),
        "Z" => Some((Code::KeyZ, "Z")),
        "0" => Some((Code::Digit0, "0")),
        "1" => Some((Code::Digit1, "1")),
        "2" => Some((Code::Digit2, "2")),
        "3" => Some((Code::Digit3, "3")),
        "4" => Some((Code::Digit4, "4")),
        "5" => Some((Code::Digit5, "5")),
        "6" => Some((Code::Digit6, "6")),
        "7" => Some((Code::Digit7, "7")),
        "8" => Some((Code::Digit8, "8")),
        "9" => Some((Code::Digit9, "9")),
        "F1" => Some((Code::F1, "F1")),
        "F2" => Some((Code::F2, "F2")),
        "F3" => Some((Code::F3, "F3")),
        "F4" => Some((Code::F4, "F4")),
        "F5" => Some((Code::F5, "F5")),
        "F6" => Some((Code::F6, "F6")),
        "F7" => Some((Code::F7, "F7")),
        "F8" => Some((Code::F8, "F8")),
        "F9" => Some((Code::F9, "F9")),
        "F10" => Some((Code::F10, "F10")),
        "F11" => Some((Code::F11, "F11")),
        "F12" => Some((Code::F12, "F12")),
        _ => None,
    }
}

/// 解析并规范化全局热键字符串（至少需要一个修饰键，避免劫持普通单键输入）。
pub fn parse_shortcut_str(raw: &str) -> Result<(Shortcut, String), String> {
    let trimmed = raw.trim();
    if trimmed.is_empty() {
        return Err("热键不能为空".to_string());
    }
    let mut mods = Modifiers::empty();
    let mut key_code: Option<(Code, &'static str)> = None;
    for part in trimmed.split('+') {
        let token = part.trim();
        if token.is_empty() {
            continue;
        }
        match token.to_ascii_uppercase().as_str() {
            "CTRL" | "CONTROL" => mods |= Modifiers::CONTROL,
            "ALT" | "OPTION" | "OPT" => mods |= Modifiers::ALT,
            "SHIFT" => mods |= Modifiers::SHIFT,
            "SUPER" | "CMD" | "COMMAND" | "META" | "WIN" => mods |= Modifiers::SUPER,
            _ => {
                if key_code.is_some() {
                    return Err(format!("热键「{trimmed}」包含多个主键"));
                }
                key_code = parse_key_code(token);
                if key_code.is_none() {
                    return Err(format!("不支持的按键：{token}"));
                }
            }
        }
    }
    let (code, canonical_key) = key_code.ok_or_else(|| format!("热键「{trimmed}」缺少主键"))?;
    if mods.is_empty() {
        return Err("全局热键至少需要包含 Ctrl / Alt / Shift / Cmd 之一".to_string());
    }
    let mut canonical_parts: Vec<&'static str> = Vec::with_capacity(5);
    if mods.contains(Modifiers::CONTROL) {
        canonical_parts.push("Ctrl");
    }
    if mods.contains(Modifiers::ALT) {
        canonical_parts.push("Alt");
    }
    if mods.contains(Modifiers::SHIFT) {
        canonical_parts.push("Shift");
    }
    if mods.contains(Modifiers::SUPER) {
        canonical_parts.push("Super");
    }
    canonical_parts.push(canonical_key);
    Ok((Shortcut::new(Some(mods), code), canonical_parts.join("+")))
}

/// 热注册两组全局热键（先注销旧热键再注册新热键，记录运行时状态供事件处理器动态匹配）。
pub fn apply_global_hotkeys(
    app: &AppHandle,
    focus_raw: &str,
    shot_raw: &str,
) -> Result<(String, String, bool, bool), String> {
    let focus_input = if focus_raw.trim().is_empty() {
        DEFAULT_HOTKEY_FOCUS
    } else {
        focus_raw.trim()
    };
    let shot_input = if shot_raw.trim().is_empty() {
        DEFAULT_HOTKEY_SCREENSHOT
    } else {
        shot_raw.trim()
    };
    let (focus_sc, focus_norm) = parse_shortcut_str(focus_input)?;
    let (shot_sc, shot_norm) = parse_shortcut_str(shot_input)?;
    if focus_sc == shot_sc {
        return Err("呼出迷你窗热键与全局截屏热键不能相同".to_string());
    }

    let gs = app.global_shortcut();
    let _ = gs.unregister_all();
    let focus_ok = gs.register(focus_sc).is_ok();
    let shot_ok = gs.register(shot_sc).is_ok();

    {
        let state = app.state::<ShellState>();
        let mut rt = lock_unpoisoned(&state.runtime);
        rt.active_focus_shortcut = if focus_ok { Some(focus_sc) } else { None };
        rt.active_screenshot_shortcut = if shot_ok { Some(shot_sc) } else { None };
        rt.hotkey_focus_ok = focus_ok;
        rt.hotkey_screenshot_ok = shot_ok;
    }

    if !focus_ok || !shot_ok {
        log_shell(
            "WARN",
            &format!(
                "global hotkeys partial/failed: {focus_norm}={focus_ok}, {shot_norm}={shot_ok}"
            ),
        );
    } else {
        log_shell(
            "INFO",
            &format!("global hotkeys registered: focus={focus_norm}, screenshot={shot_norm}"),
        );
    }

    Ok((focus_norm, shot_norm, focus_ok, shot_ok))
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn parse_shortcut_normalizes_valid_combos() {
        let (sc, norm) = parse_shortcut_str("shift + alt + s").expect("valid");
        assert_eq!(norm, "Alt+Shift+S");
        assert_eq!(
            sc,
            Shortcut::new(Some(Modifiers::ALT | Modifiers::SHIFT), Code::KeyS)
        );

        let (_, norm2) = parse_shortcut_str("ctrl+alt+space").expect("valid");
        assert_eq!(norm2, "Ctrl+Alt+Space");
    }

    #[test]
    fn parse_shortcut_rejects_unmodified_key() {
        assert!(parse_shortcut_str("S").is_err());
        assert!(parse_shortcut_str("").is_err());
        assert!(parse_shortcut_str("Alt+UnknownKey").is_err());
    }
}
