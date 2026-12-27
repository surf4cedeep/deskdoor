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
use std::sync::atomic::{AtomicBool, Ordering};
use tauri::{menu::{Menu, MenuItem}, tray::TrayIconBuilder, AppHandle, Manager, RunEvent, State, WindowEvent};
static TRAY_MODE: AtomicBool = AtomicBool::new(false);
#[tauri::command]
fn set_tray_mode(enabled: bool) { TRAY_MODE.store(enabled, Ordering::Relaxed); }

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
            let open = MenuItem::with_id(app, "open", "Abrir / Open", true, None::<&str>)?;
            let quit = MenuItem::with_id(app, "quit", "Sair / Quit", true, None::<&str>)?;
            let menu = Menu::with_items(app, &[&open, &quit])?;
            let _tray = TrayIconBuilder::new().menu(&menu).tooltip("DeskDoor")
                .on_menu_event(|app, e| match e.id.as_ref() {
                    "open" => { if let Some(w)=app.get_webview_window("main"){ let _=w.show(); let _=w.set_focus(); } }
                    "quit" => app.exit(0),
                    _ => {}
                }).build(app)?;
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
            relaunch_as_admin,
            set_tray_mode
        ])
        .on_window_event(|window, event| {
            if let WindowEvent::CloseRequested { api, .. } = event {
                if TRAY_MODE.load(Ordering::Relaxed) { api.prevent_close(); let _ = window.hide(); }
            }
        })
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

