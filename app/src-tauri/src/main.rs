// BottomlessHole desktop app (Tauri v2).
//
// The Go DNS-sinkhole daemon ships as a Tauri "sidecar" binary
// (`binaries/bottomlesshole-<target-triple>`). In development you typically run
// the daemon yourself under sudo (it needs port 53); in a packaged build the app
// launches the bundled sidecar on startup. The UI talks to the daemon over its
// local HTTP API (127.0.0.1:8353) — see ../src/api.ts.
#![cfg_attr(not(debug_assertions), windows_subsystem = "windows")]

use tauri::Manager;
use tauri_plugin_shell::process::CommandChild;
use tauri_plugin_shell::ShellExt;

/// Holds the sidecar handle so it can be terminated when the app exits.
struct DaemonHandle(std::sync::Mutex<Option<CommandChild>>);

fn main() {
    tauri::Builder::default()
        .plugin(tauri_plugin_shell::init())
        .manage(DaemonHandle(std::sync::Mutex::new(None)))
        .setup(|app| {
            // Only auto-spawn the bundled daemon in release builds; during
            // development the daemon is run manually (see README).
            #[cfg(not(debug_assertions))]
            spawn_daemon(app.handle());
            let _ = app; // silence unused warning in debug builds
            Ok(())
        })
        .on_window_event(|window, event| {
            if let tauri::WindowEvent::Destroyed = event {
                if let Some(state) = window.app_handle().try_state::<DaemonHandle>() {
                    if let Some(child) = state.0.lock().unwrap().take() {
                        let _ = child.kill();
                    }
                }
            }
        })
        .run(tauri::generate_context!())
        .expect("error while running BottomlessHole");
}

#[cfg(not(debug_assertions))]
fn spawn_daemon(app: &tauri::AppHandle) {
    match app.shell().sidecar("bottomlesshole") {
        Ok(cmd) => match cmd.args(["--config", "config.yaml"]).spawn() {
            Ok((_rx, child)) => {
                if let Some(state) = app.try_state::<DaemonHandle>() {
                    *state.0.lock().unwrap() = Some(child);
                }
            }
            Err(e) => eprintln!("failed to spawn daemon sidecar: {e}"),
        },
        Err(e) => eprintln!("sidecar not found: {e}"),
    }
}
