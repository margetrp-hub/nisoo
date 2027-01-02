const APP_COMMANDS: &[&str] = &[
    "get_desktop_info",
    "set_mini_mode",
    "set_pet_mode",
    "set_pet_display_mode",
    "set_start_in_pet_mode",
    "toggle_always_on_top",
    "set_foreground_sense",
    "pause_foreground_sense",
    "get_foreground_snapshot",
    "read_clipboard_text",
    "read_clipboard_image",
    "capture_screen_image",
    "open_data_dir",
    "hide_to_tray",
    "set_media_active",
    "minimise_window",
    "start_dragging",
    "toggle_maximise_window",
    "set_maximize_button_rect",
    "show_window_system_menu",
    "sync_window_appearance",
    "mark_window_ready",
    "close_window",
    "show_pet_menu",
    "get_close_action",
    "set_close_action",
    "quit_app",
    "show_notification",
    "set_quiet_hours",
    "set_autostart",
    "test_remote_server",
    "save_connection_mode",
    "save_remote_connection",
    "reconnect_remote_server",
];

fn main() {
    tauri_build::try_build(
        tauri_build::Attributes::new()
            .app_manifest(tauri_build::AppManifest::new().commands(APP_COMMANDS)),
    )
    .expect("failed to run tauri-build");
}
