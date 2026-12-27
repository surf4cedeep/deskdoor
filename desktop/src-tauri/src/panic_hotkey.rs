use serde::Serialize;
use tauri::{AppHandle, Emitter, Manager};
use tauri_plugin_global_shortcut::{
    Code, GlobalShortcutExt, Modifiers, Shortcut, ShortcutState,
};

use crate::sidecar::Sidecar;

pub const PANIC_SHORTCUT_LABEL: &str = "Ctrl+Alt+Shift+K";

#[derive(Clone, Serialize)]
pub struct HotkeyStatus {
    pub armed: bool,
    pub label: String,
    pub reason: Option<String>,
}

pub fn panic_shortcut() -> Shortcut {
    Shortcut::new(
        Some(Modifiers::CONTROL | Modifiers::ALT | Modifiers::SHIFT),
        Code::KeyK,
    )
}

pub fn register(app: &AppHandle) -> HotkeyStatus {
    let target = panic_shortcut();

    let plugin = tauri_plugin_global_shortcut::Builder::new()
        .with_handler(move |handle, shortcut, event| {
            if shortcut == &target && event.state() == ShortcutState::Pressed {
                // 1. Corta tudo direto no sidecar Go (não depende do WebView).
                if let Some(sidecar) = handle.try_state::<Sidecar>() {
                    sidecar.panic_stop_all();
                }

                // 2. Traz a janela para frente para feedback imediato do dono.
                if let Some(win) = handle.get_webview_window("main") {
                    let _ = win.unminimize();
                    let _ = win.show();
                    let _ = win.set_focus();
                }

                // 3. Avisa a UI para feedback visual discreto.
                let _ = handle.emit("panic-triggered", PANIC_SHORTCUT_LABEL);
            }
        })
        .build();

    if let Err(err) = app.plugin(plugin) {
        return HotkeyStatus {
            armed: false,
            label: PANIC_SHORTCUT_LABEL.into(),
            reason: Some(format!("plugin global-shortcut indisponível: {err}")),
        };
    }

    match app.global_shortcut().register(target) {
        Ok(()) => HotkeyStatus {
            armed: true,
            label: PANIC_SHORTCUT_LABEL.into(),
            reason: None,
        },
        Err(err) => {
            eprintln!("[hotkey] falha registrando {PANIC_SHORTCUT_LABEL}: {err}");
            HotkeyStatus {
                armed: false,
                label: PANIC_SHORTCUT_LABEL.into(),
                reason: Some(format!("atalho indisponível ({err})")),
            }
        }
    }
}

pub fn unregister_all(app: &AppHandle) {
    let _ = app.global_shortcut().unregister_all();
}
