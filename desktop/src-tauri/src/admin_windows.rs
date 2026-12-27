use std::ffi::OsStr;
use std::os::windows::ffi::OsStrExt;
use std::ptr;

use tauri::{AppHandle, Manager};
use windows_sys::Win32::UI::Shell::ShellExecuteW;
use windows_sys::Win32::UI::WindowsAndMessaging::SW_SHOWNORMAL;

use crate::panic_hotkey;
use crate::sidecar::Sidecar;

fn to_wide(s: &OsStr) -> Vec<u16> {
    s.encode_wide().chain(std::iter::once(0)).collect()
}

pub fn relaunch_as_admin(app: &AppHandle) -> Result<(), String> {
    let exe = std::env::current_exe().map_err(|e| e.to_string())?;
    let cwd = exe.parent().map(|p| to_wide(p.as_os_str()));

    let verb = to_wide(OsStr::new("runas"));
    let file = to_wide(exe.as_os_str());
    let dir_ptr = cwd.as_ref().map_or(ptr::null(), |v| v.as_ptr());

    // Dispara prompt UAC mantendo o mesmo usuário com token elevado de Administrador.
    let res = unsafe {
        ShellExecuteW(
            ptr::null_mut(),
            verb.as_ptr(),
            file.as_ptr(),
            ptr::null(),
            dir_ptr,
            SW_SHOWNORMAL,
        )
    };

    if (res as isize) <= 32 {
        return Err("Elevação UAC cancelada ou recusada".into());
    }

    // Encerra a instância normal apenas após a instância elevada ter sido aceita.
    panic_hotkey::unregister_all(app);
    if let Some(sidecar) = app.try_state::<Sidecar>() {
        sidecar.shutdown();
    }
    app.exit(0);
    Ok(())
}

