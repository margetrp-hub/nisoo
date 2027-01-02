# Nisoo Desktop Shell (Rust + Tauri 2)

> **Baseline (`v2027.101.1`)**: Tauri 2 + Rust is the sole desktop shell for Nisoo (legacy `desktop/` Wails v2 and frontend Wails bridge branches have been retired). All `desktopBridge.ts` commands plus 3 Win32 native chrome commands (`set_maximize_button_rect`, `show_window_system_menu`, `sync_window_appearance`) and the zero-copy `nisoo-assets://` protocol are implemented across 9 focused Rust modules.

## Architecture

```
┌──────────────────────────────────────────────────────────┐
│ React 19 + Craft UI v1.45.4 Workspace (`go/webui`)       │
│   └─ desktopBridge.ts (Tauri 2 invoke/listen + fallback) │
├──────────────────────────────────────────────────────────┤
│ Tauri 2 Desktop Shell (`desktop-tauri/src-tauri`, Rust)  │
│   - Main window + transparent always-on-top Pet window   │
│   - Win32 DWM titlebar / Snap Layouts / System Menu      │
│   - Win32 Job Object orphan-process protection           │
│   - Tray, global shortcuts (Alt+Space / Alt+Shift+S)     │
│   - Keyring (Win DPAPI / macOS Keychain / Secret Service)│
│   - Clipboard, xcap screenshot, foreground sense, notify │
│   - Zero-copy `nisoo-assets://` local media protocol     │
├──────────────────────────────────────────────────────────┤
│ Pure-Go Core Sidecar (`nisoo-runtime`, externalBin)      │
│   - Shell spawns, reads ready-port banner, health-checks │
│   - Local HTTP + SSE streaming, SQLite WAL (Schema v90)  │
└──────────────────────────────────────────────────────────┘
```

## Module Layout (`src-tauri/src/`)

- `main.rs` — Tauri builder, plugin setup, 31 invoke commands, event wiring, and unit tests
- `config.rs` — Shell configuration persistence (`shell-config.json`), normalizers, and CalVer/semver checks
- `sidecar.rs` — Go Core sidecar spawn, ready-banner port parsing, `/healthz` probe, and Win32 Job Object binding (`KILL_ON_JOB_CLOSE`)
- `window.rs` — Main & pet window lifecycle, mini mode, tray menu, close action (`tray`/`quit`/`ask`), notifications + quiet hours
- `win32_chrome.rs` — DWM dark/light border sync, `WM_SYSCOMMAND` system menu, and non-blocking Snap Layouts hit-test helpers (maximize button click handled via DOM `toggle_maximise_window`)
- `foreground.rs` — Privacy-filtered active window snapshot (Win32 `GetForegroundWindow` / Linux `x11rb` / explicit unsupported message on macOS)
- `media.rs` — Clipboard text/image read (`RGBA -> PNG` data URI) and `xcap` primary display capture
- `remote.rs` — Local/remote connection switching, `keyring` token storage (`nisoo-desktop`), and remote `/healthz` compatibility gate
- `assets_protocol.rs` — Path-traversal-safe `nisoo-assets://` streaming responder for local 2.5D/expression assets

## Updater & Code Signing

- Unsigned dev/preview builds do **not** register `tauri-plugin-updater` (no placeholder pubkey in `tauri.conf.json`).
- Signed release builds supply the minisign public key at compile time via `NISOO_TAURI_UPDATER_PUBKEY`, which automatically enables `tauri_plugin_updater::Builder::new().pubkey(...)`.
- Windows SmartScreen and macOS Gatekeeper signing/notarization require platform certificates configured in release CI.

## Local Build & Verification

```powershell
# 1. Build WebUI desktop bundle first
npm --prefix go/webui run build:desktop

# 2. Verify Rust formatting, Clippy (warnings denied), and unit tests
cd desktop-tauri/src-tauri
cargo fmt --check
cargo clippy --all-targets -- -D warnings
cargo test
```

Verified on Windows (`v2027.101.1`):
- `cargo fmt --check` — pass
- `cargo clippy --all-targets -- -D warnings` — pass (0 warnings)
- `cargo test` — 9/9 unit tests pass (`assets_protocol`, `calver/semver`, `config`, `foreground` privacy filter, `lock_unpoisoned`, `quiet_hours`, `ready_banner`, `rfc3339`, `win32_chrome` hit-test & COLORREF)
- Note: live GUI smoke (tray, global hotkeys, transparent pet window, Win32 DWM/Snap Layouts, macOS build) requires native desktop/CI sessions.
