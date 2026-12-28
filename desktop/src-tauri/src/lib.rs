#[cfg(target_os = "linux")]
mod admin_linux;
#[cfg(target_os = "windows")]
mod admin_windows;
mod attention;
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

use attention::{AttentionAction, AttentionState};
use panic_hotkey::HotkeyStatus;
use std::sync::Mutex;
use serde::Serialize;
use sidecar::Sidecar;
use tauri::{
    AppHandle, Emitter, Manager, RunEvent, State, UserAttentionType, WebviewWindow, WindowEvent,
};

const HT_LEFT: u32 = 10;
const HT_RIGHT: u32 = 11;
const HT_TOP: u32 = 12;
const HT_TOPLEFT: u32 = 13;
const HT_TOPRIGHT: u32 = 14;
const HT_BOTTOM: u32 = 15;
const HT_BOTTOMLEFT: u32 = 16;
const HT_BOTTOMRIGHT: u32 = 17;

#[derive(Clone, Serialize)]
struct WindowState {
    maximized: bool,
    focused: bool,
}

fn parse_resize_direction(direction: &str) -> Option<u32> {
    match direction {
        "North" => Some(HT_TOP),
        "South" => Some(HT_BOTTOM),
        "East" => Some(HT_RIGHT),
        "West" => Some(HT_LEFT),
        "NorthEast" => Some(HT_TOPRIGHT),
        "NorthWest" => Some(HT_TOPLEFT),
        "SouthEast" => Some(HT_BOTTOMRIGHT),
        "SouthWest" => Some(HT_BOTTOMLEFT),
        _ => None,
    }
}

#[cfg(target_os = "windows")]
fn apply_dark_frame_windows(window: &WebviewWindow) {
    use windows_sys::Win32::Graphics::Dwm::{
        DwmSetWindowAttribute, DWMWA_BORDER_COLOR, DWMWA_USE_IMMERSIVE_DARK_MODE,
    };

    let Ok(hwnd_tauri) = window.hwnd() else {
        return;
    };
    let hwnd = hwnd_tauri.0;
    let dark: i32 = 1;
    // Borda #242424 em formato COLORREF (0x00BBGGRR)
    let border: u32 = 0x0024_2424;
    unsafe {
        let _ = DwmSetWindowAttribute(
            hwnd,
            DWMWA_USE_IMMERSIVE_DARK_MODE as u32,
            &dark as *const i32 as *const _,
            std::mem::size_of::<i32>() as u32,
        );
        let _ = DwmSetWindowAttribute(
            hwnd,
            DWMWA_BORDER_COLOR as u32,
            &border as *const u32 as *const _,
            std::mem::size_of::<u32>() as u32,
        );
    }
}

#[cfg(not(target_os = "windows"))]
fn apply_dark_frame_windows(_window: &WebviewWindow) {}

#[tauri::command]
fn window_state(window: WebviewWindow) -> WindowState {
    WindowState {
        maximized: window.is_maximized().unwrap_or(false),
        focused: window.is_focused().unwrap_or(true),
    }
}

/// Applies the attention state machine's verdict to the real window.
/// Windows: `Critical` flashes the taskbar button until the window is
/// focused (FlashWindowEx with FLASHW_TIMERNOFG under the hood).
/// Linux: Tauri sets the window urgency hint; desktops that ignore it
/// simply show nothing. `None` stops/clears either one.
fn apply_attention(window: &WebviewWindow, action: AttentionAction) {
    match action {
        AttentionAction::Start => {
            let _ = window.request_user_attention(Some(UserAttentionType::Critical));
        }
        AttentionAction::Stop => {
            let _ = window.request_user_attention(None);
        }
        AttentionAction::None => {}
    }
}

/// The frontend reports how many approvals are waiting for a decision.
/// While at least one is pending and the window is minimized or
/// unfocused, the taskbar button flashes; deciding, expiring or
/// cancelling (count back to zero) stops it.
#[tauri::command]
fn set_pending_approvals(
    window: WebviewWindow,
    attention: State<'_, Mutex<AttentionState>>,
    count: usize,
) {
    let action = attention
        .lock()
        .map(|mut st| st.set_pending(count))
        .unwrap_or(AttentionAction::None);
    apply_attention(&window, action);
}

#[tauri::command]
fn window_minimize(window: WebviewWindow) {
    let _ = window.minimize();
}

#[tauri::command]
fn window_toggle_maximize(window: WebviewWindow) -> bool {
    let maximized = window.is_maximized().unwrap_or(false);
    if maximized {
        let _ = window.unmaximize();
    } else {
        let _ = window.maximize();
    }
    window.is_maximized().unwrap_or(!maximized)
}

#[tauri::command]
fn window_close(window: WebviewWindow) {
    let _ = window.close();
}

#[tauri::command]
fn window_start_dragging(window: WebviewWindow) {
    let _ = window.start_dragging();
}

#[cfg(target_os = "windows")]
#[tauri::command]
fn window_start_resize(window: WebviewWindow, direction: String) {
    use windows_sys::Win32::Foundation::POINT;
    use windows_sys::Win32::UI::Input::KeyboardAndMouse::ReleaseCapture;
    use windows_sys::Win32::UI::WindowsAndMessaging::{GetCursorPos, PostMessageW, WM_NCLBUTTONDOWN};

    let Some(ht_code) = parse_resize_direction(&direction) else {
        return;
    };
    let w_clone = window.clone();
    let _ = window.run_on_main_thread(move || {
        let Ok(hwnd_tauri) = w_clone.hwnd() else {
            return;
        };
        let hwnd = hwnd_tauri.0;
        unsafe {
            let mut pt = POINT { x: 0, y: 0 };
            let _ = GetCursorPos(&mut pt);
            let coords = (pt.x as i16 as u16 as usize) | ((pt.y as i16 as u16 as usize) << 16);
            let _ = ReleaseCapture();
            let _ = PostMessageW(hwnd, WM_NCLBUTTONDOWN, ht_code as usize, coords as isize);
        }
    });
}

#[cfg(not(target_os = "windows"))]
#[tauri::command]
fn window_start_resize(_window: WebviewWindow, direction: String) {
    let _ = parse_resize_direction(&direction);
}

#[cfg(target_os = "windows")]
#[tauri::command]
fn window_system_menu(window: WebviewWindow) {
    use windows_sys::Win32::Foundation::POINT;
    use windows_sys::Win32::UI::WindowsAndMessaging::{
        EnableMenuItem, GetCursorPos, GetSystemMenu, PostMessageW, TrackPopupMenu, MF_BYCOMMAND,
        MF_ENABLED, MF_GRAYED, SC_CLOSE, SC_MAXIMIZE, SC_MINIMIZE, SC_MOVE, SC_RESTORE, SC_SIZE,
        TPM_LEFTALIGN, TPM_RETURNCMD, TPM_TOPALIGN, WM_SYSCOMMAND,
    };

    let Ok(hwnd_tauri) = window.hwnd() else {
        return;
    };
    let hwnd = hwnd_tauri.0;
    let maximized = window.is_maximized().unwrap_or(false);

    unsafe {
        let hmenu = GetSystemMenu(hwnd, 0);
        if hmenu.is_null() {
            return;
        }
        let _ = EnableMenuItem(
            hmenu,
            SC_RESTORE,
            MF_BYCOMMAND | if maximized { MF_ENABLED } else { MF_GRAYED },
        );
        let _ = EnableMenuItem(
            hmenu,
            SC_MOVE,
            MF_BYCOMMAND | if maximized { MF_GRAYED } else { MF_ENABLED },
        );
        let _ = EnableMenuItem(
            hmenu,
            SC_SIZE,
            MF_BYCOMMAND | if maximized { MF_GRAYED } else { MF_ENABLED },
        );
        let _ = EnableMenuItem(hmenu, SC_MINIMIZE, MF_BYCOMMAND | MF_ENABLED);
        let _ = EnableMenuItem(
            hmenu,
            SC_MAXIMIZE,
            MF_BYCOMMAND | if maximized { MF_GRAYED } else { MF_ENABLED },
        );
        let _ = EnableMenuItem(hmenu, SC_CLOSE, MF_BYCOMMAND | MF_ENABLED);

        let mut pt = POINT { x: 0, y: 0 };
        if GetCursorPos(&mut pt) != 0 {
            let cmd = TrackPopupMenu(
                hmenu,
                TPM_LEFTALIGN | TPM_TOPALIGN | TPM_RETURNCMD,
                pt.x,
                pt.y,
                0,
                hwnd,
                std::ptr::null(),
            );
            if cmd != 0 {
                let _ = PostMessageW(hwnd, WM_SYSCOMMAND, cmd as usize, 0);
            }
        }
    }
}

#[cfg(not(target_os = "windows"))]
#[tauri::command]
fn window_system_menu(_window: WebviewWindow) {}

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

fn validate_external_url(url: &str) -> Result<&str, String> {
    let trimmed = url.trim();
    if !trimmed.starts_with("https://") {
        return Err("apenas URLs https:// são permitidas".into());
    }
    if trimmed.len() <= "https://".len()
        || trimmed
            .chars()
            .any(|c| c.is_control() || c.is_whitespace() || c == '"' || c == '\'')
    {
        return Err("URL externa malformada".into());
    }
    Ok(trimmed)
}

#[cfg(target_os = "windows")]
fn open_url_in_os(url: &str) -> Result<(), String> {
    use std::ffi::OsStr;
    use std::os::windows::ffi::OsStrExt;
    use std::ptr;
    use windows_sys::Win32::UI::Shell::ShellExecuteW;
    use windows_sys::Win32::UI::WindowsAndMessaging::SW_SHOWNORMAL;

    let to_wide = |s: &str| -> Vec<u16> {
        OsStr::new(s)
            .encode_wide()
            .chain(std::iter::once(0))
            .collect()
    };
    let verb = to_wide("open");
    let target = to_wide(url);

    let res = unsafe {
        ShellExecuteW(
            ptr::null_mut(),
            verb.as_ptr(),
            target.as_ptr(),
            ptr::null(),
            ptr::null(),
            SW_SHOWNORMAL,
        )
    };
    if (res as isize) <= 32 {
        return Err(format!("falha ao abrir navegador (código {})", res as isize));
    }
    Ok(())
}

#[cfg(target_os = "linux")]
fn open_url_in_os(url: &str) -> Result<(), String> {
    std::process::Command::new("xdg-open")
        .arg(url)
        .spawn()
        .map(|_| ())
        .map_err(|e| format!("falha ao executar xdg-open: {e}"))
}

#[cfg(not(any(target_os = "windows", target_os = "linux")))]
fn open_url_in_os(_url: &str) -> Result<(), String> {
    Err("abertura externa de URL não suportada nesta plataforma".into())
}

#[tauri::command]
fn open_external_url(url: String) -> Result<(), String> {
    let valid = validate_external_url(&url)?;
    open_url_in_os(valid)
}

#[cfg_attr(mobile, tauri::mobile_entry_point)]
pub fn run() {
    let app = tauri::Builder::default()
        .plugin(tauri_plugin_dialog::init())
        .setup(|app| {
            app.manage(Mutex::new(AttentionState::new(true)));
            if let Some(win) = app.get_webview_window("main") {
                apply_dark_frame_windows(&win);
                if let Some(attention) = app.try_state::<Mutex<AttentionState>>() {
                    if let Ok(mut st) = attention.lock() {
                        let _ = st.set_focused(win.is_focused().unwrap_or(true));
                    }
                }
                let win_clone = win.clone();
                let app_handle = app.handle().clone();
                win.on_window_event(move |event| match event {
                    WindowEvent::Resized(_) | WindowEvent::Focused(_) => {
                        let focused = win_clone.is_focused().unwrap_or(true)
                            && !win_clone.is_minimized().unwrap_or(false);
                        if let Some(attention) =
                            app_handle.try_state::<Mutex<AttentionState>>()
                        {
                            let action = attention
                                .lock()
                                .map(|mut st| st.set_focused(focused))
                                .unwrap_or(AttentionAction::None);
                            apply_attention(&win_clone, action);
                        }
                        let st = WindowState {
                            maximized: win_clone.is_maximized().unwrap_or(false),
                            focused: win_clone.is_focused().unwrap_or(true),
                        };
                        let _ = win_clone.emit("window-state-changed", st);
                    }
                    _ => {}
                });
            }

            let sidecar = Sidecar::spawn(app.handle().clone())
                .map_err(|e| std::io::Error::new(std::io::ErrorKind::Other, e))?;
            app.manage(sidecar);

            let hotkey_status = panic_hotkey::register(app.handle());
            app.manage(hotkey_status);
            Ok(())
        })
        .invoke_handler(tauri::generate_handler![
            window_state,
            set_pending_approvals,
            window_minimize,
            window_toggle_maximize,
            window_close,
            window_start_dragging,
            window_start_resize,
            window_system_menu,
            send_core_command,
            trigger_panic_stop_all,
            get_panic_hotkey_status,
            relaunch_as_admin,
            open_external_url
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

#[cfg(test)]
mod tests {
    use super::{
        parse_resize_direction, validate_external_url, HT_BOTTOM, HT_BOTTOMLEFT, HT_BOTTOMRIGHT,
        HT_LEFT, HT_RIGHT, HT_TOP, HT_TOPLEFT, HT_TOPRIGHT,
    };

    #[test]
    fn external_url_validation_allows_https_github_only_clean() {
        assert_eq!(
            validate_external_url("https://github.com/surf4cedeep/deskdoor").unwrap(),
            "https://github.com/surf4cedeep/deskdoor"
        );
        assert!(validate_external_url("http://github.com/surf4cedeep/deskdoor").is_err());
        assert!(validate_external_url("file:///C:/Windows/win.ini").is_err());
        assert!(validate_external_url("javascript:alert(1)").is_err());
        assert!(validate_external_url("https://example.com/a b").is_err());
        assert!(validate_external_url("https://").is_err());
    }

    #[test]
    fn resize_direction_parses_all_edges_and_rejects_invalid() {
        assert_eq!(parse_resize_direction("North"), Some(HT_TOP));
        assert_eq!(parse_resize_direction("South"), Some(HT_BOTTOM));
        assert_eq!(parse_resize_direction("East"), Some(HT_RIGHT));
        assert_eq!(parse_resize_direction("West"), Some(HT_LEFT));
        assert_eq!(parse_resize_direction("NorthWest"), Some(HT_TOPLEFT));
        assert_eq!(parse_resize_direction("NorthEast"), Some(HT_TOPRIGHT));
        assert_eq!(parse_resize_direction("SouthWest"), Some(HT_BOTTOMLEFT));
        assert_eq!(parse_resize_direction("SouthEast"), Some(HT_BOTTOMRIGHT));
        assert_eq!(parse_resize_direction("Invalid"), None);
        assert_eq!(parse_resize_direction(""), None);
    }
}
