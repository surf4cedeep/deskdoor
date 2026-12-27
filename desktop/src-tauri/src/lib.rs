#[cfg(target_os = "linux")]
mod admin_linux;
#[cfg(target_os = "windows")]
mod admin_windows;
mod panic_hotkey;
mod sidecar;
#[cfg(target_os = "linux")]
mod supervisor_linux;
#[cfg(target_os = "windows")]
mod supervisor_windows;

#[cfg(target_os = "linux")]
use admin_linux as admin_os;
#[cfg(target_os = "windows")]
use admin_windows as admin_os;

use panic_hotkey::HotkeyStatus;
use sidecar::Sidecar;
use tauri::{AppHandle, Manager, RunEvent, State};

#[tauri::command]
fn send_core_command(sidecar: State<'_, Sidecar>, line: String) -> Result<(), String> {
    sidecar.send_line(&line)
}

#[tauri::command]
fn trigger_panic_stop_all(sidecar: State<'_, Sidecar>) {
    sidecar.panic_stop_all();
}

#[tauri::command]
fn get_panic_hotkey_status(status: State<'_, HotkeyStatus>) -> HotkeyStatus {
    status.inner().clone()
}

#[tauri::command]
fn relaunch_as_admin(app: AppHandle) -> Result<(), String> {
    admin_os::relaunch_as_admin(&app)
}

#[cfg_attr(mobile, tauri::mobile_entry_point)]
pub fn run() {
    let app = tauri::Builder::default()
        .plugin(tauri_plugin_dialog::init())
        .setup(|app| {
            let sidecar = Sidecar::spawn(app.handle().clone())
                .map_err(|e| std::io::Error::new(std::io::ErrorKind::Other, e))?;
            app.manage(sidecar);

            let hotkey_status = panic_hotkey::register(app.handle());
            app.manage(hotkey_status);
            Ok(())
        })
        .invoke_handler(tauri::generate_handler![
            send_core_command,
            trigger_panic_stop_all,
            get_panic_hotkey_status,
            relaunch_as_admin
        ])
        .build(tauri::generate_context!())
        .expect("erro ao construir aplicação Tauri");

    app.run(|app_handle, event| {
        if let RunEvent::Exit = event {
            panic_hotkey::unregister_all(app_handle);
            if let Some(sidecar) = app_handle.try_state::<Sidecar>() {
                sidecar.shutdown();
            }
        }
    });
}

