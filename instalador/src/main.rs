#![windows_subsystem = "windows"]

// Instalador próprio do DeskDoor.
// Um binário, dois papéis: DeskDoor-Setup.exe instala; a cópia deixada na pasta
// instalada (Desinstalar.exe) desinstala relançando de %TEMP%.
// Per-user, sem admin: %LOCALAPPDATA%\Programs\DeskDoor.
// Silencioso: /S · destino: /D=<pasta> · desinstalar: --desinstalar [/S] [--apagar-dados]

use std::ffi::OsString;
use std::io::{Read, Write};
use std::os::windows::ffi::OsStrExt;
use std::os::windows::process::CommandExt;
use std::path::{Path, PathBuf};
use std::process::Command;
use std::sync::OnceLock;
use std::time::Duration;

use serde::Serialize;
use tauri::{AppHandle, Emitter, Manager, RunEvent, WebviewUrl, WebviewWindow, WebviewWindowBuilder};

const PAYLOAD_APP_ZLIB: &[u8] = include_bytes!(concat!(env!("OUT_DIR"), "/payload_app.zlib"));
const PAYLOAD_CORE_ZLIB: &[u8] = include_bytes!(concat!(env!("OUT_DIR"), "/payload_core.zlib"));
include!(concat!(env!("OUT_DIR"), "/payload_meta.rs"));

const NOME_APP: &str = "DeskDoor";
const EXE_APP: &str = "DeskDoor.exe";
const EXE_CORE: &str = "deskdoor-core.exe";
const EXE_DESINSTALAR: &str = "Desinstalar.exe";
const VERSAO: &str = env!("CARGO_PKG_VERSION");
const EDITORA: &str = "DeskDoor";
const CHAVE_REGISTRO: &str = r"Software\Microsoft\Windows\CurrentVersion\Uninstall\DeskDoor";
const PASTA_DADOS_LOCAL: &str = "app.deskdoor.desktop";
const PASTA_DADOS_CORE: &str = "deskdoor";
const CREATE_NO_WINDOW: u32 = 0x0800_0000;

static DESTINO_UI: OnceLock<PathBuf> = OnceLock::new();
static PASTA_WV2: OnceLock<PathBuf> = OnceLock::new();

#[derive(Clone, Serialize)]
struct Progresso {
    pct: u32,
    etapa: String,
}

fn emitir(app: &AppHandle, pct: u32, etapa: &str) {
    let _ = app.emit(
        "progresso",
        Progresso {
            pct,
            etapa: etapa.to_string(),
        },
    );
}

fn pasta_padrao() -> PathBuf {
    let local =
        std::env::var_os("LOCALAPPDATA").unwrap_or_else(|| OsString::from(r"C:\Users\Public"));
    PathBuf::from(local).join("Programs").join(NOME_APP)
}

fn destino_ativo() -> PathBuf {
    DESTINO_UI.get().cloned().unwrap_or_else(pasta_padrao)
}

fn pastas_dados_usuario() -> Vec<PathBuf> {
    let mut pastas = Vec::new();
    if let Some(local) = std::env::var_os("LOCALAPPDATA") {
        pastas.push(PathBuf::from(local).join(PASTA_DADOS_LOCAL));
    }
    if let Some(roaming) = std::env::var_os("APPDATA") {
        pastas.push(PathBuf::from(roaming).join(PASTA_DADOS_CORE));
    }
    pastas
}

// ---------- janela transparente com cantos arredondados reais ----------

fn configurar_cantos_transparentes(janela: &WebviewWindow) {
    use windows::Win32::Foundation::HWND;
    use windows::Win32::Graphics::Dwm::{
        DwmSetWindowAttribute, DWMWCP_DONOTROUND, DWMWA_BORDER_COLOR, DWMWA_COLOR_NONE,
        DWMWA_WINDOW_CORNER_PREFERENCE,
    };
    let Ok(hwnd_tauri) = janela.hwnd() else {
        return;
    };
    let hwnd = HWND(hwnd_tauri.0);
    let sem_borda: u32 = DWMWA_COLOR_NONE;
    let sem_recorte_dwm = DWMWCP_DONOTROUND;
    unsafe {
        // Remove a borda retangular de 1 px do Windows 11 DWM em janelas frameless.
        let _ = DwmSetWindowAttribute(
            hwnd,
            DWMWA_BORDER_COLOR,
            (&raw const sem_borda).cast(),
            std::mem::size_of_val(&sem_borda) as u32,
        );
        // Deixa o raio real de 20 px do WebView2 compor com transparência alfa pura.
        let _ = DwmSetWindowAttribute(
            hwnd,
            DWMWA_WINDOW_CORNER_PREFERENCE,
            (&raw const sem_recorte_dwm).cast(),
            std::mem::size_of_val(&sem_recorte_dwm) as u32,
        );
    }
}

fn agendar_remocao_pasta_wv2() {
    if let Some(dir) = PASTA_WV2.get() {
        if dir.exists() {
            let caminho = dir.display().to_string();
            let _ = Command::new("cmd")
                .raw_arg(format!(
                    "/C for /L %i in (1,1,20) do (ping -n 2 127.0.0.1 >nul & rmdir /S /Q \"{caminho}\" >nul 2>&1 & if not exist \"{caminho}\" exit /b 0)"
                ))
                .creation_flags(CREATE_NO_WINDOW)
                .spawn();
        }
    }
}

// ---------- registro (Aplicativos Instalados do Windows, HKCU) ----------

fn wide(s: &str) -> Vec<u16> {
    std::ffi::OsStr::new(s).encode_wide().chain([0]).collect()
}

fn calcular_tamanho_kb(total_bytes: u64) -> u32 {
    total_bytes.div_ceil(1024).clamp(1, u32::MAX as u64) as u32
}

fn calcular_progresso_bytes(gravado: u64, total: u64) -> u32 {
    if total == 0 {
        return 90;
    }
    let fracao = ((gravado.min(total) as u128 * 86) / (total as u128)) as u32;
    4 + fracao.min(86)
}

fn registro_gravar(pasta: &Path, total_bytes: u64) -> Result<(), String> {
    use windows::core::PCWSTR;
    use windows::Win32::System::Registry::{
        RegCloseKey, RegCreateKeyExW, RegSetValueExW, HKEY, HKEY_CURRENT_USER, KEY_WRITE,
        REG_DWORD, REG_OPTION_NON_VOLATILE, REG_SZ,
    };
    unsafe {
        let mut chave = HKEY::default();
        let sub = wide(CHAVE_REGISTRO);
        RegCreateKeyExW(
            HKEY_CURRENT_USER,
            PCWSTR(sub.as_ptr()),
            None,
            PCWSTR::null(),
            REG_OPTION_NON_VOLATILE,
            KEY_WRITE,
            None,
            &mut chave,
            None,
        )
        .ok()
        .map_err(|e| format!("registro: {e}"))?;

        let texto = |nome: &str, valor: &str| -> Result<(), String> {
            let n = wide(nome);
            let v = wide(valor);
            let bytes = std::slice::from_raw_parts(v.as_ptr() as *const u8, v.len() * 2);
            RegSetValueExW(chave, PCWSTR(n.as_ptr()), None, REG_SZ, Some(bytes))
                .ok()
                .map_err(|e| format!("registro {nome}: {e}"))
        };

        let exe = pasta.join(EXE_APP);
        let des = pasta.join(EXE_DESINSTALAR);
        texto("DisplayName", NOME_APP)?;
        texto("DisplayVersion", VERSAO)?;
        texto("Publisher", EDITORA)?;
        texto("DisplayIcon", &format!("\"{}\"", exe.display()))?;
        texto("InstallLocation", &pasta.display().to_string())?;
        texto("UninstallString", &format!("\"{}\" --desinstalar", des.display()))?;
        texto(
            "QuietUninstallString",
            &format!("\"{}\" --desinstalar /S", des.display()),
        )?;

        let tamanho_kb = calcular_tamanho_kb(total_bytes);
        let n = wide("EstimatedSize");
        RegSetValueExW(
            chave,
            PCWSTR(n.as_ptr()),
            None,
            REG_DWORD,
            Some(&tamanho_kb.to_le_bytes()),
        )
        .ok()
        .map_err(|e| format!("registro EstimatedSize: {e}"))?;

        let um: u32 = 1;
        let n = wide("NoModify");
        let _ = RegSetValueExW(chave, PCWSTR(n.as_ptr()), None, REG_DWORD, Some(&um.to_le_bytes()));
        let n = wide("NoRepair");
        let _ = RegSetValueExW(chave, PCWSTR(n.as_ptr()), None, REG_DWORD, Some(&um.to_le_bytes()));
        let _ = RegCloseKey(chave);
    }
    Ok(())
}

fn registro_ler_install_location() -> Option<PathBuf> {
    use windows::core::PCWSTR;
    use windows::Win32::System::Registry::{
        RegCloseKey, RegOpenKeyExW, RegQueryValueExW, HKEY, HKEY_CURRENT_USER, KEY_READ,
    };
    unsafe {
        let mut chave = HKEY::default();
        let sub = wide(CHAVE_REGISTRO);
        if RegOpenKeyExW(HKEY_CURRENT_USER, PCWSTR(sub.as_ptr()), None, KEY_READ, &mut chave)
            != windows::Win32::Foundation::ERROR_SUCCESS
        {
            return None;
        }
        let nome = wide("InstallLocation");
        let mut tam: u32 = 0;
        let _ = RegQueryValueExW(chave, PCWSTR(nome.as_ptr()), None, None, None, Some(&mut tam));
        if tam == 0 {
            let _ = RegCloseKey(chave);
            return None;
        }
        let mut buf = vec![0u8; tam as usize];
        let st = RegQueryValueExW(
            chave,
            PCWSTR(nome.as_ptr()),
            None,
            None,
            Some(buf.as_mut_ptr()),
            Some(&mut tam),
        );
        let _ = RegCloseKey(chave);
        if st != windows::Win32::Foundation::ERROR_SUCCESS {
            return None;
        }
        let unidades: Vec<u16> = buf[..tam as usize]
            .chunks_exact(2)
            .map(|c| u16::from_le_bytes([c[0], c[1]]))
            .take_while(|u| *u != 0)
            .collect();
        let s = String::from_utf16_lossy(&unidades);
        if s.trim().is_empty() {
            None
        } else {
            Some(PathBuf::from(s))
        }
    }
}

fn caminhos_iguais(a: &Path, b: &Path) -> bool {
    let norm = |p: &Path| {
        p.to_string_lossy()
            .trim_end_matches(['\\', '/'])
            .to_lowercase()
    };
    norm(a) == norm(b)
}

/// Guarda: só apaga a pasta registrada como instalação. Qualquer outra
/// (ex.: pasta do projeto contendo o Setup) é recusada sem apagar nada.
fn validar_pasta_instalacao(pasta: &Path) -> Result<PathBuf, String> {
    let registrada = registro_ler_install_location()
        .ok_or_else(|| "instalação não registrada; desinstalação recusada".to_string())?;
    let canon = |p: &Path| std::fs::canonicalize(p).unwrap_or_else(|_| p.to_path_buf());
    if caminhos_iguais(&canon(pasta), &canon(&registrada)) {
        Ok(registrada)
    } else {
        Err(format!(
            "pasta {} não é a instalação registrada ({}); nada foi apagado",
            pasta.display(),
            registrada.display()
        ))
    }
}

fn registro_apagar() {
    use windows::core::PCWSTR;
    use windows::Win32::System::Registry::{RegDeleteTreeW, HKEY_CURRENT_USER};
    unsafe {
        let sub = wide(CHAVE_REGISTRO);
        let _ = RegDeleteTreeW(HKEY_CURRENT_USER, PCWSTR(sub.as_ptr()));
    }
}

// ---------- atalhos (Área de Trabalho + Menu Iniciar) ----------

fn pasta_conhecida(id: &windows::core::GUID) -> Option<PathBuf> {
    use windows::Win32::System::Com::CoTaskMemFree;
    use windows::Win32::UI::Shell::{SHGetKnownFolderPath, KF_FLAG_DEFAULT};
    unsafe {
        let pwstr = SHGetKnownFolderPath(id, KF_FLAG_DEFAULT, None).ok()?;
        let texto = pwstr.to_string().ok();
        CoTaskMemFree(Some(pwstr.0.cast()));
        texto.filter(|s| !s.is_empty()).map(PathBuf::from)
    }
}

fn pastas_atalho() -> Vec<PathBuf> {
    use windows::Win32::UI::Shell::{FOLDERID_Desktop, FOLDERID_Programs};
    let mut v = Vec::new();
    if let Some(desk) = pasta_conhecida(&FOLDERID_Desktop).or_else(|| {
        std::env::var_os("USERPROFILE").map(|p| PathBuf::from(p).join("Desktop"))
    }) {
        v.push(desk);
    }
    if let Some(menu) = pasta_conhecida(&FOLDERID_Programs).or_else(|| {
        std::env::var_os("APPDATA")
            .map(|p| PathBuf::from(p).join(r"Microsoft\Windows\Start Menu\Programs"))
    }) {
        v.push(menu);
    }
    v
}

fn atalho(destino_lnk: &Path, alvo: &Path, pasta_trabalho: &Path) -> Result<(), String> {
    use windows::core::{Interface, HSTRING};
    use windows::Win32::System::Com::{
        CoCreateInstance, CoInitializeEx, CoUninitialize, IPersistFile, CLSCTX_INPROC_SERVER,
        COINIT_APARTMENTTHREADED,
    };
    use windows::Win32::UI::Shell::{IShellLinkW, ShellLink};
    unsafe {
        let _ = CoInitializeEx(None, COINIT_APARTMENTTHREADED);
        let resultado = (|| -> Result<(), String> {
            let link: IShellLinkW = CoCreateInstance(&ShellLink, None, CLSCTX_INPROC_SERVER)
                .map_err(|e| format!("atalho: {e}"))?;
            link.SetPath(&HSTRING::from(alvo.as_os_str()))
                .map_err(|e| format!("atalho caminho: {e}"))?;
            link.SetWorkingDirectory(&HSTRING::from(pasta_trabalho.as_os_str()))
                .map_err(|e| format!("atalho pasta: {e}"))?;
            link.SetIconLocation(&HSTRING::from(alvo.as_os_str()), 0)
                .map_err(|e| format!("atalho ícone: {e}"))?;
            link.SetDescription(&HSTRING::from(
                "Gateway local MCP. Fechou a porta, parou tudo.",
            ))
            .map_err(|e| format!("atalho descrição: {e}"))?;
            let arquivo: IPersistFile = link.cast().map_err(|e| format!("atalho: {e}"))?;
            arquivo
                .Save(&HSTRING::from(destino_lnk.as_os_str()), true)
                .map_err(|e| format!("atalho salvar: {e}"))?;
            Ok(())
        })();
        CoUninitialize();
        resultado
    }
}

// ---------- extração, instalação e desinstalação ----------

fn extrair_zlib(
    comprimido: &[u8],
    destino_final: &Path,
    gravado_total: &mut u64,
    avisar: &dyn Fn(u32, &str),
) -> Result<u64, String> {
    let mut dec = flate2::read::ZlibDecoder::new(comprimido);
    let nome = destino_final
        .file_name()
        .map(|n| n.to_string_lossy().into_owned())
        .unwrap_or_else(|| "arquivo".into());
    let temporario = destino_final.with_extension("exe.novo");

    let mut escrito_arquivo: u64 = 0;
    {
        let mut saida =
            std::fs::File::create(&temporario).map_err(|e| format!("gravar {nome}: {e}"))?;
        let mut bloco = [0u8; 262_144];
        loop {
            let lidos = dec
                .read(&mut bloco)
                .map_err(|e| format!("descomprimir {nome}: {e}"))?;
            if lidos == 0 {
                break;
            }
            saida
                .write_all(&bloco[..lidos])
                .map_err(|e| format!("gravar {nome}: {e}"))?;
            escrito_arquivo += lidos as u64;
            *gravado_total += lidos as u64;
            let pct = calcular_progresso_bytes(*gravado_total, PAYLOAD_TOTAL_BYTES);
            avisar(pct, "Instalando");
        }
        saida.flush().map_err(|e| format!("gravar {nome}: {e}"))?;
    }

    if destino_final.exists() {
        let _ = std::fs::remove_file(destino_final);
    }
    std::fs::rename(&temporario, destino_final).map_err(|e| format!("finalizar {nome}: {e}"))?;
    Ok(escrito_arquivo)
}

fn instalar(destino: &Path, app: Option<&AppHandle>) -> Result<PathBuf, String> {
    let avisar = |pct: u32, etapa: &str| {
        if let Some(a) = app {
            emitir(a, pct, etapa);
        }
    };

    avisar(2, "Preparando");
    std::fs::create_dir_all(destino).map_err(|e| format!("criar pasta: {e}"))?;

    // Extração em blocos com progresso real por bytes (DeskDoor.exe + deskdoor-core.exe).
    let mut gravado_total: u64 = 0;
    let exe_app = destino.join(EXE_APP);
    let exe_core = destino.join(EXE_CORE);

    let bytes_app = extrair_zlib(PAYLOAD_APP_ZLIB, &exe_app, &mut gravado_total, &avisar)?;
    if bytes_app != PAYLOAD_APP_BYTES {
        return Err(format!(
            "tamanho inesperado em {EXE_APP}: {bytes_app} != {PAYLOAD_APP_BYTES}"
        ));
    }

    let bytes_core = extrair_zlib(PAYLOAD_CORE_ZLIB, &exe_core, &mut gravado_total, &avisar)?;
    if bytes_core != PAYLOAD_CORE_BYTES {
        return Err(format!(
            "tamanho inesperado em {EXE_CORE}: {bytes_core} != {PAYLOAD_CORE_BYTES}"
        ));
    }

    avisar(92, "Atalhos");
    // Desinstalador: cópia de si mesmo na pasta instalada.
    let mut bytes_des: u64 = 0;
    if let Ok(eu) = std::env::current_exe() {
        let des = destino.join(EXE_DESINSTALAR);
        if !caminhos_iguais(&eu, &des) {
            std::fs::copy(&eu, &des).map_err(|e| format!("desinstalador: {e}"))?;
        }
        if let Ok(meta) = std::fs::metadata(&des) {
            bytes_des = meta.len();
        }
    }

    for pasta in pastas_atalho() {
        let _ = std::fs::create_dir_all(&pasta);
        atalho(&pasta.join(format!("{NOME_APP}.lnk")), &exe_app, destino)?;
    }

    avisar(97, "Registrando");
    let total_instalado = bytes_app + bytes_core + bytes_des;
    registro_gravar(destino, total_instalado)?;

    avisar(100, "Tudo pronto.");
    Ok(exe_app)
}

fn remover_pasta_com_espera(pasta: &Path) -> Result<(), String> {
    if !pasta.exists() {
        return Ok(());
    }
    let mut ultimo_erro = String::new();
    for _ in 0..24 {
        match std::fs::remove_dir_all(pasta) {
            Ok(()) => return Ok(()),
            Err(e) => {
                ultimo_erro = e.to_string();
                std::thread::sleep(Duration::from_millis(150));
            }
        }
    }
    Err(format!("remover pasta: {ultimo_erro}"))
}

fn desinstalar_real(pasta: &Path, apagar_dados: bool) -> Result<(), String> {
    let pasta = validar_pasta_instalacao(pasta)?;
    for pasta_atalho in pastas_atalho() {
        let _ = std::fs::remove_file(pasta_atalho.join(format!("{NOME_APP}.lnk")));
    }
    registro_apagar();
    if apagar_dados {
        for dados in pastas_dados_usuario() {
            let _ = std::fs::remove_dir_all(dados);
        }
    }
    remover_pasta_com_espera(&pasta)?;
    Ok(())
}

/// O desinstalador mora dentro da pasta que ele apaga: relança cópia de %TEMP%.
fn desinstalar_via_temp(pasta: &Path, apagar_dados: bool, silencioso: bool) -> Result<(), String> {
    validar_pasta_instalacao(pasta)?;
    let eu = std::env::current_exe().map_err(|e| e.to_string())?;
    let temp = std::env::temp_dir().join("deskdoor-desinstalar.exe");
    std::fs::copy(&eu, &temp).map_err(|e| format!("cópia temporária: {e}"))?;
    let mut cmd = Command::new(&temp);
    cmd.arg("--desinstalar-real").arg(pasta);
    if apagar_dados {
        cmd.arg("--apagar-dados");
    }
    if silencioso {
        cmd.arg("/S");
    }
    cmd.creation_flags(CREATE_NO_WINDOW);
    cmd.spawn().map_err(|e| format!("relançar: {e}"))?;
    Ok(())
}

fn apagar_a_si_mesmo() {
    if let Ok(eu) = std::env::current_exe() {
        let caminho = eu.display().to_string();
        let _ = Command::new("cmd")
            .raw_arg(format!(
                "/C for /L %i in (1,1,20) do (ping -n 2 127.0.0.1 >nul & del /F /Q \"{caminho}\" >nul 2>&1 & if not exist \"{caminho}\" exit /b 0)"
            ))
            .creation_flags(CREATE_NO_WINDOW)
            .spawn();
    }
}

// ---------- comandos da janela ----------

#[tauri::command]
fn modo() -> String {
    if eh_desinstalador() {
        "desinstalar".into()
    } else {
        "instalar".into()
    }
}

#[tauri::command]
fn versao() -> String {
    VERSAO.into()
}

#[tauri::command]
async fn comecar_instalacao(app: AppHandle) -> Result<(), String> {
    let destino = destino_ativo();
    let app2 = app.clone();
    tauri::async_runtime::spawn_blocking(move || instalar(&destino, Some(&app2)))
        .await
        .map_err(|e| e.to_string())??;
    Ok(())
}

#[tauri::command]
async fn comecar_desinstalacao(app: AppHandle, apagar_dados: bool) -> Result<(), String> {
    let pasta = std::env::current_exe()
        .ok()
        .and_then(|p| p.parent().map(|d| d.to_path_buf()))
        .unwrap_or_else(destino_ativo);
    desinstalar_via_temp(&pasta, apagar_dados, false)?;
    agendar_remocao_pasta_wv2();
    app.exit(0);
    Ok(())
}

#[tauri::command]
fn abrir_app(app: AppHandle) -> Result<(), String> {
    let destino = destino_ativo();
    let exe = destino.join(EXE_APP);
    Command::new(&exe)
        .current_dir(&destino)
        .spawn()
        .map_err(|e| format!("abrir: {e}"))?;
    agendar_remocao_pasta_wv2();
    app.exit(0);
    Ok(())
}

#[tauri::command]
fn fechar(app: AppHandle) {
    agendar_remocao_pasta_wv2();
    app.exit(0);
}

// ---------- parsing de linha de comando ----------

fn eh_flag_conhecida(arg: &str) -> bool {
    matches!(
        arg.to_ascii_lowercase().as_str(),
        "/s" | "-s"
            | "--silencioso"
            | "--desinstalar"
            | "--desinstalar-real"
            | "--apagar-dados"
            | "--previa"
    )
}

/// /D=<pasta> aceita caminho com espaços mesmo sem aspas (convenção NSIS),
/// parando antes de outras flags conhecidas.
fn destino_arg(args: &[String]) -> Option<PathBuf> {
    let pos = args
        .iter()
        .position(|a| a.starts_with("/D=") || a.starts_with("/d="))?;
    let primeiro = args[pos][3..].trim_matches('"');
    let mut caminho = primeiro.to_string();
    for resto in &args[pos + 1..] {
        if eh_flag_conhecida(resto) {
            break;
        }
        caminho.push(' ');
        caminho.push_str(resto.trim_matches('"'));
    }
    let limpo = caminho.trim();
    if limpo.is_empty() {
        None
    } else {
        Some(PathBuf::from(limpo))
    }
}

fn previa_arg(args: &[String]) -> Option<String> {
    let pos = args.iter().position(|a| a == "--previa")?;
    let valor = args.get(pos + 1)?.trim();
    match valor {
        "instalar" | "instalando" | "pronto" | "desinstalar" | "termos" => Some(valor.to_string()),
        _ => None,
    }
}

fn eh_desinstalador_por_args_ou_nome(args: &[String], exe_nome: Option<&str>) -> bool {
    if args.iter().any(|a| a == "--desinstalar") {
        return true;
    }
    exe_nome
        .map(|n| n.to_lowercase().contains("desinstalar"))
        .unwrap_or(false)
}

fn eh_desinstalador() -> bool {
    let args: Vec<String> = std::env::args().collect();
    let exe_nome = std::env::current_exe()
        .ok()
        .and_then(|p| p.file_name().map(|n| n.to_string_lossy().into_owned()));
    eh_desinstalador_por_args_ou_nome(&args, exe_nome.as_deref())
}

fn main() {
    let args: Vec<String> = std::env::args().collect();
    let silencioso = args
        .iter()
        .any(|a| a.eq_ignore_ascii_case("/S") || a == "-s" || a == "--silencioso");
    let apagar_dados = args.iter().any(|a| a == "--apagar-dados");

    // Cópia temporária do desinstalador em %TEMP%: remove instalação e se apaga.
    if let Some(pos) = args.iter().position(|a| a == "--desinstalar-real") {
        let pasta = args
            .get(pos + 1)
            .map(PathBuf::from)
            .unwrap_or_else(pasta_padrao);
        std::thread::sleep(Duration::from_millis(500));
        let resultado = desinstalar_real(&pasta, apagar_dados);
        apagar_a_si_mesmo();
        std::process::exit(if resultado.is_ok() { 0 } else { 1 });
    }

    if silencioso {
        if eh_desinstalador() {
            let pasta = destino_arg(&args)
                .or_else(|| {
                    std::env::current_exe()
                        .ok()
                        .and_then(|p| p.parent().map(|d| d.to_path_buf()))
                })
                .unwrap_or_else(pasta_padrao);
            let eu = std::env::current_exe().unwrap_or_default();
            let dentro = eu.starts_with(&pasta);
            let resultado = if dentro {
                desinstalar_via_temp(&pasta, apagar_dados, true)
            } else {
                desinstalar_real(&pasta, apagar_dados)
            };
            std::process::exit(if resultado.is_ok() { 0 } else { 1 });
        }

        let destino = destino_arg(&args).unwrap_or_else(pasta_padrao);
        let resultado = instalar(&destino, None);
        std::process::exit(if resultado.is_ok() { 0 } else { 1 });
    }

    if let Some(destino_custom) = destino_arg(&args) {
        let _ = DESTINO_UI.set(destino_custom);
    }

    let url_inicial = match previa_arg(&args) {
        Some(estado) => format!("index.html?estado={estado}"),
        None => "index.html".to_string(),
    };

    let wv2_dir = std::env::temp_dir().join(format!("deskdoor-setup-wv2-{}", std::process::id()));
    let _ = PASTA_WV2.set(wv2_dir.clone());

    let app = tauri::Builder::default()
        .invoke_handler(tauri::generate_handler![
            modo,
            versao,
            comecar_instalacao,
            comecar_desinstalacao,
            abrir_app,
            fechar
        ])
        .setup(move |app| {
            let janela = WebviewWindowBuilder::new(
                app,
                "principal",
                WebviewUrl::App(url_inicial.clone().into()),
            )
            .title(NOME_APP)
            .inner_size(520.0, 620.0)
            .resizable(false)
            .maximizable(false)
            .decorations(false)
            .transparent(true)
            .shadow(false)
            .data_directory(wv2_dir.clone())
            .center()
            .build()?;

            configurar_cantos_transparentes(&janela);
            Ok(())
        })
        .build(tauri::generate_context!())
        .expect("janela do instalador");

    app.run(|app_handle, event| {
        if let RunEvent::Exit = event {
            if let Some(w) = app_handle.get_webview_window("principal") {
                let _ = w.destroy();
            }
            agendar_remocao_pasta_wv2();
        }
    });
}

#[cfg(test)]
mod testes {
    use super::*;

    #[test]
    fn caminhos_iguais_ignora_caixa_e_barra_final() {
        assert!(caminhos_iguais(
            Path::new(r"C:\Users\B\AppData\Local\Programs\DeskDoor"),
            Path::new(r"c:\users\b\appdata\local\programs\deskdoor\")
        ));
        assert!(!caminhos_iguais(
            Path::new(r"C:\Users\B\Projetos\DeskDoor"),
            Path::new(r"C:\Users\B\AppData\Local\Programs\DeskDoor")
        ));
    }

    #[test]
    fn destino_arg_aceita_espacos_e_flags() {
        let a = vec![
            "DeskDoor-Setup.exe".into(),
            "/S".into(),
            "/D=C:\\Teste".into(),
            "Com".into(),
            "Espacos\\DeskDoor".into(),
        ];
        assert_eq!(
            destino_arg(&a),
            Some(PathBuf::from(r"C:\Teste Com Espacos\DeskDoor"))
        );

        let b = vec![
            "DeskDoor-Setup.exe".into(),
            r#"/D="C:\Pasta Limpa\DeskDoor""#.into(),
            "/S".into(),
        ];
        assert_eq!(
            destino_arg(&b),
            Some(PathBuf::from(r"C:\Pasta Limpa\DeskDoor"))
        );

        let c = vec!["DeskDoor-Setup.exe".into(), "/S".into()];
        assert_eq!(destino_arg(&c), None);
    }

    #[test]
    fn progresso_bytes_e_monotonico_e_real() {
        assert_eq!(calcular_progresso_bytes(0, 1000), 4);
        assert_eq!(calcular_progresso_bytes(500, 1000), 47);
        assert_eq!(calcular_progresso_bytes(1000, 1000), 90);
        assert_eq!(calcular_progresso_bytes(2000, 1000), 90);
    }

    #[test]
    fn tamanho_kb_arredonda_para_cima() {
        assert_eq!(calcular_tamanho_kb(0), 1);
        assert_eq!(calcular_tamanho_kb(1024), 1);
        assert_eq!(calcular_tamanho_kb(1025), 2);
        assert_eq!(calcular_tamanho_kb(31_760_384), 31_016);
    }

    #[test]
    fn deteccao_modo_desinstalador() {
        assert!(eh_desinstalador_por_args_ou_nome(
            &["DeskDoor-Setup.exe".into(), "--desinstalar".into()],
            Some("DeskDoor-Setup.exe")
        ));
        assert!(eh_desinstalador_por_args_ou_nome(
            &["Desinstalar.exe".into()],
            Some("Desinstalar.exe")
        ));
        assert!(!eh_desinstalador_por_args_ou_nome(
            &["DeskDoor-Setup.exe".into(), "/S".into()],
            Some("DeskDoor-Setup.exe")
        ));
    }

    #[test]
    fn payloads_embutidos_validos_e_nao_vazios() {
        assert!(PAYLOAD_APP_BYTES > 1_000_000);
        assert!(PAYLOAD_CORE_BYTES > 1_000_000);
        assert_eq!(PAYLOAD_TOTAL_BYTES, PAYLOAD_APP_BYTES + PAYLOAD_CORE_BYTES);
        assert!(!PAYLOAD_APP_ZLIB.is_empty());
        assert!(!PAYLOAD_CORE_ZLIB.is_empty());
    }
}
