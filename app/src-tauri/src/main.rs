// BottomlessHole desktop app (Tauri v2).
//
// The DNS-sinkhole daemon runs independently as a root LaunchDaemon (installed by
// scripts/install-daemon.sh from deploy/com.bottomlesshole.daemon.plist) so it can
// bind DNS on port 53 and start at boot. This app is purely the dashboard: it talks
// to the daemon over its local HTTP API (127.0.0.1:8353) — see ../src/api.ts.
#![cfg_attr(not(debug_assertions), windows_subsystem = "windows")]

fn main() {
    tauri::Builder::default()
        .run(tauri::generate_context!())
        .expect("error while running BottomlessHole");
}
