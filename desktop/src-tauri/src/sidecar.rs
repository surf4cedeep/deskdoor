use std::io::{BufRead, BufReader, Write};
use std::path::PathBuf;
use std::process::{Child, ChildStdin, Command, Stdio};
use std::sync::Mutex;
use std::thread;
use std::time::{Duration, Instant};

use tauri::{AppHandle, Emitter};

#[cfg(target_os = "linux")]
use crate::supervisor_linux as supervisor;
#[cfg(target_os = "windows")]
use crate::supervisor_windows as supervisor;

struct SidecarInner {
    child: Child,
    stdin: Option<ChildStdin>,
    _guard: supervisor::SupervisorGuard,
}

pub struct Sidecar {
    inner: Mutex<Option<SidecarInner>>,
}

impl Sidecar {
    pub fn spawn(app: AppHandle) -> Result<Self, String> {
        let bin_path = resolve_sidecar_path()?;

        let mut cmd = Command::new(&bin_path);
        cmd.stdin(Stdio::piped())
            .stdout(Stdio::piped())
            .stderr(Stdio::piped());

        supervisor::configure_command(&mut cmd);

        let mut child = cmd
            .spawn()
            .map_err(|e| format!("falha ao iniciar sidecar ({}): {e}", bin_path.display()))?;

        let guard = supervisor::attach_child(&child)
            .map_err(|e| format!("falha ao anexar supervisor do SO: {e}"))?;

        let stdin = child.stdin.take().ok_or("sidecar sem stdin")?;
        let stdout = child.stdout.take().ok_or("sidecar sem stdout")?;
        let stderr = child.stderr.take().ok_or("sidecar sem stderr")?;

        // Thread leitora de eventos NDJSON (Go -> WebView)
        let app_out = app.clone();
        thread::spawn(move || {
            let reader = BufReader::new(stdout);
            for line in reader.lines() {
                match line {
                    Ok(raw) if !raw.trim().is_empty() => {
                        let _ = app_out.emit("core-event", raw);
                    }
                    Ok(_) => {}
                    Err(err) => {
                        eprintln!("[sidecar:stdout] leitura encerrada: {err}");
                        break;
                    }
                }
            }
            let _ = app_out.emit("core-exited", ());
        });

        // Thread de logs de diagnóstico do Go (nunca mistura com NDJSON)
        thread::spawn(move || {
            let reader = BufReader::new(stderr);
            for line in reader.lines().map_while(Result::ok) {
                eprintln!("[deskdoor-core] {line}");
            }
        });

        Ok(Self {
            inner: Mutex::new(Some(SidecarInner {
                child,
                stdin: Some(stdin),
                _guard: guard,
            })),
        })
    }

    pub fn send_line(&self, line: &str) -> Result<(), String> {
        if line.contains('\n') || line.contains('\r') {
            return Err("comando NDJSON não pode conter quebra de linha".into());
        }

        let mut lock = self.inner.lock().map_err(|_| "mutex envenenado")?;
        let inner = lock.as_mut().ok_or("sidecar já encerrado")?;
        let stdin = inner.stdin.as_mut().ok_or("stdin do sidecar fechado")?;

        stdin
            .write_all(line.as_bytes())
            .and_then(|_| stdin.write_all(b"\n"))
            .and_then(|_| stdin.flush())
            .map_err(|e| format!("falha escrevendo no stdin do sidecar: {e}"))
    }

    pub fn panic_stop_all(&self) {
        let _ = self.send_line(r#"{"id":"sys_panic","type":"panic.stop_all"}"#);
    }

    pub fn shutdown(&self) {
        let _ = self.send_line(r#"{"id":"sys_exit","type":"core.shutdown"}"#);

        let mut lock = match self.inner.lock() {
            Ok(g) => g,
            Err(_) => return,
        };

        if let Some(mut inner) = lock.take() {
            // Fechar stdin dispara EOF no Go imediatamente.
            drop(inner.stdin.take());

            let deadline = Instant::now() + Duration::from_millis(1500);
            while Instant::now() < deadline {
                match inner.child.try_wait() {
                    Ok(Some(_)) => return,
                    Ok(None) => thread::sleep(Duration::from_millis(25)),
                    Err(_) => break,
                }
            }

            let _ = inner.child.kill();
            let _ = inner.child.wait();
            // _guard (Job Object no Windows) é dropado aqui ao sair do escopo.
        }
    }
}

fn resolve_sidecar_path() -> Result<PathBuf, String> {
    let exe = std::env::current_exe().map_err(|e| e.to_string())?;
    let dir = exe.parent().ok_or("diretório do executável inválido")?;

    let bin_name = if cfg!(target_os = "windows") {
        "deskdoor-core.exe"
    } else {
        "deskdoor-core"
    };

    // Caminho padrão usado pelo Tauri (tanto em tauri dev quanto no bundle final)
    let bundled = dir.join(bin_name);
    if bundled.exists() {
        return Ok(bundled);
    }

    // Fallback só em build debug (cargo/tauri dev): em release, o
    // sidecar é o bundled ao lado do exe e nada mais — caminho
    // relativo gravável não pode trocar o core (DD-16).
    #[cfg(debug_assertions)]
    {
        let triple_bin = if cfg!(target_os = "windows") {
            "deskdoor-core-x86_64-pc-windows-msvc.exe"
        } else {
            "deskdoor-core-x86_64-unknown-linux-gnu"
        };
        for candidate in [
            dir.join(triple_bin),
            dir.join("../../binaries").join(triple_bin),
        ] {
            if candidate.exists() {
                return Ok(candidate);
            }
        }
    }

    Err(format!(
        "binário sidecar não encontrado em {}",
        bundled.display()
    ))
}
