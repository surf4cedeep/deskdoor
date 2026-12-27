use tauri::AppHandle;

pub fn relaunch_as_admin(_app: &AppHandle) -> Result<(), String> {
    Err("No Linux o Modo Admin usa sudo no mesmo usuário diretamente pelo painel.".into())
}

