// BottomlessHole desktop app (Tauri v2).
//
// The DNS-sinkhole daemon runs independently as a root LaunchDaemon (installed by
// scripts/install-daemon.sh from deploy/com.bottomlesshole.daemon.plist) so it can
// bind DNS on port 53 and start at boot. This app is purely the dashboard: it talks
// to the daemon over its local HTTP API (127.0.0.1:8353) — see ../src/api.ts.
#![cfg_attr(not(debug_assertions), windows_subsystem = "windows")]

use tauri::{
    include_image,
    menu::{AboutMetadata, MenuBuilder, MenuItemBuilder, SubmenuBuilder},
    tray::{MouseButton, MouseButtonState, TrayIconBuilder, TrayIconEvent},
    Emitter, Manager,
};

/// Build the standard macOS menu bar. Without this, Tauri v2 ships no menu at all —
/// which also means the OS-level Cut/Copy/Paste/Select-All shortcuts never reach the
/// webview's text fields. App-specific actions live under the "Blocking" submenu and
/// emit events the React frontend listens for (see App.tsx).
fn build_menu(handle: &tauri::AppHandle) -> tauri::Result<tauri::menu::Menu<tauri::Wry>> {
    // App menu (macOS shows this first, under the bold app name).
    let app_menu = SubmenuBuilder::new(handle, "BottomlessHole")
        .about(Some(AboutMetadata::default()))
        .separator()
        .services()
        .separator()
        .hide()
        .hide_others()
        .show_all()
        .separator()
        .quit()
        .build()?;

    // Standard editing commands so Cmd+X/C/V/A work in the search and rule inputs.
    let edit_menu = SubmenuBuilder::new(handle, "Edit")
        .undo()
        .redo()
        .separator()
        .cut()
        .copy()
        .paste()
        .select_all()
        .separator()
        .item(
            &MenuItemBuilder::with_id("menu:focus-search", "Find Domain…")
                .accelerator("CmdOrCtrl+F")
                .build(handle)?,
        )
        .build()?;

    // App-specific actions, surfaced in the menu bar for discoverability.
    let blocking_menu = SubmenuBuilder::new(handle, "Blocking")
        .item(
            &MenuItemBuilder::with_id("menu:toggle-blocking", "Pause / Resume Blocking")
                .accelerator("CmdOrCtrl+Shift+B")
                .build(handle)?,
        )
        .item(
            &MenuItemBuilder::with_id("menu:refresh", "Refresh Now")
                .accelerator("CmdOrCtrl+R")
                .build(handle)?,
        )
        .build()?;

    let view_menu = SubmenuBuilder::new(handle, "View").fullscreen().build()?;

    let window_menu = SubmenuBuilder::new(handle, "Window")
        .minimize()
        .maximize()
        .separator()
        .close_window()
        .build()?;

    MenuBuilder::new(handle)
        .items(&[&app_menu, &edit_menu, &blocking_menu, &view_menu, &window_menu])
        .build()
}

fn main() {
    tauri::Builder::default()
        // Persist window size/position/state across launches.
        .plugin(tauri_plugin_window_state::Builder::default().build())
        .menu(build_menu)
        .on_menu_event(|app, event| {
            // Forward app-specific menu clicks to the frontend, which owns the state.
            match event.id().as_ref() {
                "menu:toggle-blocking" => {
                    let _ = app.emit("menu:toggle-blocking", ());
                }
                "menu:refresh" => {
                    let _ = app.emit("menu:refresh", ());
                }
                "menu:focus-search" => {
                    let _ = app.emit("menu:focus-search", ());
                }
                _ => {}
            }
        })
        .setup(|app| {
            // Hide from Dock and Cmd+Tab on macOS — this is a menubar-only app.
            #[cfg(target_os = "macos")]
            {
                use tauri::ActivationPolicy;
                app.set_activation_policy(ActivationPolicy::Accessory);
            }

            // Build the tray context menu.
            let show_i = tauri::menu::MenuItem::with_id(
                app.handle(),
                "tray:show",
                "Show Dashboard",
                true,
                None::<&str>,
            )?;
            let quit_i = tauri::menu::MenuItem::with_id(
                app.handle(),
                "tray:quit",
                "Quit",
                true,
                None::<&str>,
            )?;
            let tray_menu = tauri::menu::Menu::with_items(
                app.handle(),
                &[&show_i, &tauri::menu::PredefinedMenuItem::separator(app.handle())?, &quit_i],
            )?;

            // Create the tray icon. Use a small PNG embedded at compile time.
            let tray_icon = include_image!("icons/32x32.png");
            let _tray = TrayIconBuilder::with_id("main-tray")
                .icon(tray_icon)
                .icon_as_template(true)
                .menu(&tray_menu)
                .on_menu_event(|app, event| match event.id.as_ref() {
                    "tray:show" => {
                        if let Some(window) = app.get_webview_window("main") {
                            let _ = window.center();
                            let _ = window.show();
                            let _ = window.set_focus();
                        }
                    }
                    "tray:quit" => {
                        app.exit(0);
                    }
                    _ => {}
                })
                .on_tray_icon_event(|tray, event| {
                    if let TrayIconEvent::Click {
                        button: MouseButton::Left,
                        button_state: MouseButtonState::Up,
                        ..
                    } = event
                    {
                        let app = tray.app_handle();
                        if let Some(window) = app.get_webview_window("main") {
                            if window.is_visible().unwrap_or(false) {
                                let _ = window.hide();
                            } else {
                                let _ = window.center();
                                let _ = window.show();
                                let _ = window.set_focus();
                            }
                        }
                    }
                })
                .build(app.handle())?;

            Ok(())
        })
        .run(tauri::generate_context!())
        .expect("error while running BottomlessHole");
}
