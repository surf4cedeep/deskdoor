import { useEffect, useMemo, useState } from "react";
import { invoke } from "@tauri-apps/api/core";
import { listen } from "@tauri-apps/api/event";
import { open } from "@tauri-apps/plugin-dialog";
import { sendCommand } from "./ipc/bridge";
import type { FreedomLevel } from "./ipc/types";
import { useDeskDoorStore } from "./state/store";
import "./styles.css";

const PT = (navigator.language||"en").toLowerCase().startsWith("pt");
const T = PT ? {settings:"Ajustes",back:"Voltar ao painel",tray:"Modo bandeja",trayDesc:"Mantém o DeskDoor acessível na bandeja do sistema ao fechar a janela.",code:"Código e apoio",codeDesc:"Repositório aberto e contribuição direta ao projeto.",wallet:"Apoiar com carteira",copied:"Carteira copiada",creator:"Fiz o DeskDoor porque eu precisava em um caso específico. E talvez te ajude. É aberto, é simples, e roda só quando você abre. Se te ajudar, apoia aí. Na raiz o caminho é livre.",cut:"{T.cut}",newSession:"{T.newSession}",sessions:"sessões",defaultFolder:"Pasta padrão",defaultLevel:"Nível padrão (L0–L3)"}
: {settings:"Settings",back:"Back to panel",tray:"Tray mode",trayDesc:"Keeps DeskDoor in the system tray when you close the window.",code:"Code and support",codeDesc:"Open repository and direct contribution to the project.",wallet:"Support with wallet",copied:"Wallet copied",creator:"I made DeskDoor because I needed it for a specific case. Maybe it helps you too. It's open, it's simple, and it only runs when you open it. If it helps, support it. At the root, the path is free.",cut:"CUT NETWORK",newSession:"+ New Session",sessions:"sessions",defaultFolder:"Default folder",defaultLevel:"Default level (L0–L3)"};
const WALLET = "0x4f4317c9F60CF49f233B181850424a4FF1A103D5";
const LEVELS: { value: FreedomLevel; short: string }[] = [
  { value: "L0_READ", short: "L0 READ" },
  { value: "L1_GUARDED", short: "L1 GUARDED" },
  { value: "L2_SCOPED", short: "L2 SCOPED" },
  { value: "L3_UNCHAINED", short: "L3 UNCHAINED" },
];

interface HotkeyStatus {
  armed: boolean;
  label: string;
  reason?: string | null;
}

function formatExpiry(expiresAt: string): string {
  if (!expiresAt) return "TTL ∞";
  const ms = Date.parse(expiresAt) - Date.now();
  if (Number.isNaN(ms) || ms <= 0) return "expirando";
  const mins = Math.ceil(ms / 60000);
  if (mins < 60) return `${mins}m`;
  const h = Math.floor(mins / 60);
  const m = mins % 60;
  return m > 0 ? `${h}h${m}m` : `${h}h`;
}

export default function App() {
  const s = useDeskDoorStore();
  const sessionList = useMemo(() => Object.values(s.sessions), [s.sessions]);
  const [selectedId, setSelectedId] = useState<string | null>(null);
  const [filter, setFilter] = useState("");
  const [showNew, setShowNew] = useState(false);
  const [showSettings, setShowSettings] = useState(false);
  const [trayMode, setTrayMode] = useState(localStorage.getItem("dd-tray")==="1");
  const [walletCopied, setWalletCopied] = useState(false);

  // Form {T.newSession} (0 = sem limite até fechar)
  const [label, setLabel] = useState("");
  const [workspace, setWorkspace] = useState("");
  const [level, setLevel] = useState<FreedomLevel>("L1_GUARDED");
  const [ttl, setTtl] = useState(0);
  const [newAdminMode, setNewAdminMode] = useState(false);
  const [authKey, setAuthKey] = useState("");
  const [uiError, setUiError] = useState("");

  // Prompt sudo inline no Linux
  const [showSudoPrompt, setShowSudoPrompt] = useState(false);
  const [sudoPassword, setSudoPassword] = useState("");

  // Atalho global STOP ALL
  const [hotkey, setHotkey] = useState<HotkeyStatus | null>(null);
  const [panicFlash, setPanicFlash] = useState(false);

  useEffect(()=>{ localStorage.setItem("dd-tray", trayMode?"1":"0"); void invoke("set_tray_mode",{enabled:trayMode}).catch(()=>{}); },[trayMode]);
  const activeApproval = s.approvals[0] ?? null;
  const totalProcs = sessionList.reduce((acc, x) => acc + x.active_procs, 0);

  // Sincroniza checkbox de admin no Windows quando já elevado via UAC
  useEffect(() => {
    if (s.os === "windows" && s.isElevated) {
      setNewAdminMode(true);
    }
  }, [s.os, s.isElevated]);

  useEffect(() => {
    invoke<HotkeyStatus>("get_panic_hotkey_status")
      .then(setHotkey)
      .catch(() => {});

    const unlistenPromise = listen("panic-triggered", () => {
      setPanicFlash(true);
      setTimeout(() => setPanicFlash(false), 1200);
    });

    const onLocalPanic = (e: KeyboardEvent) => {
      if (e.ctrlKey && e.altKey && e.shiftKey && e.code === "KeyK") {
        e.preventDefault();
        void invoke("trigger_panic_stop_all");
      }
    };
    window.addEventListener("keydown", onLocalPanic);

    return () => {
      window.removeEventListener("keydown", onLocalPanic);
      unlistenPromise.then((fn) => fn());
    };
  }, []);

  useEffect(() => {
    if (!activeApproval) return;
    const onKey = (e: KeyboardEvent) => {
      if ((e.target as HTMLElement)?.tagName === "INPUT") return;
      if (e.key === "Enter") {
        e.preventDefault();
        void sendCommand("approval.decide", {
          approval_id: activeApproval.id,
          decision: "allow_once",
        });
      } else if (e.key === "Escape") {
        e.preventDefault();
        void sendCommand("approval.decide", {
          approval_id: activeApproval.id,
          decision: "deny",
        });
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [activeApproval]);

  const visibleStream = useMemo(() => {
    return s.stream.filter((e) => {
      if (selectedId && e.session_id && e.session_id !== selectedId) return false;
      if (!filter.trim()) return true;
      const q = filter.toLowerCase();
      return (
        e.summary.toLowerCase().includes(q) ||
        (e.command ?? "").toLowerCase().includes(q) ||
        (e.path ?? "").toLowerCase().includes(q)
      );
    });
  }, [s.stream, selectedId, filter]);

  async function enableAdmin() {
    setUiError("");
    if (s.os === "windows") {
      try {
        await invoke("relaunch_as_admin");
      } catch (err) {
        setUiError(String(err));
      }
      return;
    }

    // Linux: tenta NOPASSWD primeiro; se exigir senha, abre barra inline.
    try {
      await sendCommand("admin.unlock", {});
      setShowSudoPrompt(false);
    } catch (err) {
      const msg = (err as Error).message;
      if (msg.includes("PASSWORD_REQUIRED")) {
        setShowSudoPrompt(true);
      } else {
        setUiError(msg);
      }
    }
  }

  async function submitSudoPassword() {
    setUiError("");
    const pw = sudoPassword;
    setSudoPassword("");
    try {
      await sendCommand("admin.unlock", { password: pw });
      setShowSudoPrompt(false);
    } catch (err) {
      setUiError((err as Error).message);
    }
  }

  async function pickWorkspace() {
    try {
      const selected = await open({
        directory: true,
        multiple: false,
        defaultPath: workspace.trim() || undefined,
        title: "Selecionar workspace da sessão",
      });

      if (typeof selected === "string" && selected.length > 0) {
        setWorkspace(selected);
        if (!label.trim()) {
          const folderName = selected
            .replace(/[\\/]+$/, "")
            .split(/[\\/]/)
            .pop();
          if (folderName) setLabel(folderName);
        }
      }
    } catch (err) {
      setUiError(`Falha ao abrir seletor de pasta: ${(err as Error).message}`);
    }
  }

  async function createSession() {
    setUiError("");
    try {
      const created = await sendCommand<{ id: string; mcp_url: string }>(
        "session.create",
        {
          label: label.trim() || "Sessão MCP",
          workspace_root: workspace.trim(),
          freedom_level: level,
          ttl_minutes: Math.max(0, Math.floor(ttl || 0)),
          protected_paths_locked: true,
          admin_mode: s.os === "windows" ? s.isElevated : newAdminMode,
        }
      );
      if (created?.mcp_url) {
        await navigator.clipboard.writeText(created.mcp_url).catch(() => {});
      }
      setSelectedId(created.id);
      setShowNew(false);
      setLabel("");
    } catch (err) {
      setUiError((err as Error).message);
    }
  }

  async function changeLevel(sessionId: string, next: FreedomLevel) {
    if (next === "L3_UNCHAINED") {
      const ok = window.confirm(
        "Ativar L3 UNCHAINED? Execução direta sem aprovação."
      );
      if (!ok) return;
    }
    try {
      await sendCommand("session.update", {
        session_id: sessionId,
        freedom_level: next,
        confirm_unchained: next === "L3_UNCHAINED",
      });
    } catch (err) {
      setUiError((err as Error).message);
    }
  }

  async function toggleSessionAdmin(sessionId: string, current: boolean) {
    setUiError("");
    if (!current && !s.adminReady) {
      await enableAdmin();
      return;
    }
    try {
      await sendCommand("session.update", {
        session_id: sessionId,
        admin_mode: !current,
      });
    } catch (err) {
      setUiError((err as Error).message);
    }
  }

  const displayEndpoint = s.publicURL
    ? s.publicURL.replace(/^https?:\/\//, "")
    : "túnel desligado";

  return (
    <div className="dd-shell">
      {/* 1. TOPO FIXO: ESTADO, ADMIN E PÂNICO (sem repetir nome DeskDoor) */}
      <header className="dd-topbar">
        <div className="dd-status-group">
          <span className={`dd-pill dd-pill-${s.ingressStatus.toLowerCase()}`}>
            ● {s.ingressStatus === "ONLINE" ? "ONLINE · PÚBLICO" : s.ingressStatus}
          </span>
          <span
            className={`dd-mono dd-muted ${s.publicURL ? "dd-clickable" : ""}`}
            title={s.publicURL ? "Clique para copiar URL base" : undefined}
            onClick={() => {
              if (s.publicURL) {
                void navigator.clipboard.writeText(s.publicURL).catch(() => {});
              }
            }}
          >
            {displayEndpoint}
          </span>
          <span className="dd-sep">|</span>
          <span className="dd-muted">
            {sessionList.length} {T.sessions} · {totalProcs} procs
          </span>
        </div>

        <div className="dd-actions">
          {/* Modo Admin (UAC no Windows / sudo no Linux) */}
          {s.adminReady ? (
            <>
              <span className="dd-pill dd-pill-admin">
                ● ADMIN ({s.adminMethod.toUpperCase()})
              </span>
              {s.os === "linux" && !s.isElevated && (
                <button
                  className="dd-btn"
                  title="Zera credencial sudo da memória"
                  onClick={() => void sendCommand("admin.lock")}
                >
                  Bloquear sudo
                </button>
              )}
            </>
          ) : (
            <button
              className="dd-btn"
              title={
                s.os === "windows"
                  ? "Reinicia elevado via UAC no mesmo usuário"
                  : "Desbloqueia sudo em RAM no mesmo usuário"
              }
              onClick={() => void enableAdmin()}
            >
              {s.os === "windows" ? "Admin (UAC)" : "Admin (sudo)"}
            </button>
          )}

          {s.ingressStatus === "ONLINE" && (
            <button
              className="dd-btn"
              onClick={() => void sendCommand("ingress.cut")}
            >
              {T.cut}
            </button>
          )}
          <button className="dd-btn" onClick={()=>setShowSettings(true)}>{T.settings}</button>
          <button
            className={`dd-btn dd-btn-danger ${panicFlash ? "dd-panic-flash" : ""}`}
            title={
              hotkey?.armed
                ? `Atalho global armado: ${hotkey.label}`
                : hotkey?.reason ||
                  "Atalho global indisponível (use Ctrl+Alt+Shift+K na janela ou clique)"
            }
            onClick={() => void invoke("trigger_panic_stop_all")}
          >
            STOP ALL {hotkey?.armed ? `[${hotkey.label}]` : ""}
          </button>
        </div>
      </header>

      {showSettings && (<div className="dd-modal-backdrop" onClick={()=>setShowSettings(false)}><div className="dd-modal" onClick={e=>e.stopPropagation()}>
<h2>{T.settings}</h2>
<label className="dd-row"><span><b>{T.tray}</b><br/><span className="dd-muted">{T.trayDesc}</span></span><input type="checkbox" checked={trayMode} onChange={e=>setTrayMode(e.target.checked)}/></label>
<h3>{T.code}</h3><p className="dd-muted">{T.codeDesc}</p>
<div className="dd-row"><a className="dd-btn" href="https://github.com/surf4cedeep/deskdoor" target="_blank" rel="noreferrer">GitHub</a>
<button className="dd-btn" onClick={()=>{void navigator.clipboard.writeText(WALLET); setWalletCopied(true);}}>{walletCopied?T.copied:T.wallet}</button></div>
<p className="dd-mono dd-muted" style={{wordBreak:"break-all"}}>{WALLET} · USDT (BNB Smart Chain / BEP20)</p>
<p>{T.creator}</p>
<button className="dd-btn" onClick={()=>setShowSettings(false)}>{T.back}</button>
</div></div>)}
{/* Prompt sudo inline (Linux, mantido apenas em RAM) */}
      {showSudoPrompt && (
        <div className="dd-sudo-strip">
          <span className="dd-mono">sudo (somente RAM · mesmo usuário):</span>
          <input
            className="dd-input dd-mono"
            type="password"
            autoFocus
            placeholder="Senha sudo do usuário"
            value={sudoPassword}
            onChange={(e) => setSudoPassword(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === "Enter") void submitSudoPassword();
              if (e.key === "Escape") {
                setSudoPassword("");
                setShowSudoPrompt(false);
              }
            }}
          />
          <button
            className="dd-btn dd-btn-primary"
            onClick={() => void submitSudoPassword()}
          >
            Desbloquear
          </button>
          <button
            className="dd-btn"
            onClick={() => {
              setSudoPassword("");
              setShowSudoPrompt(false);
            }}
          >
            Cancelar
          </button>
        </div>
      )}

      {s.ingressError && (
        <div className="dd-error-strip">
          <span>{s.ingressError}</span>
        </div>
      )}
      {uiError && (
        <div className="dd-error-strip">
          <span>{uiError}</span>
          <button className="dd-link" onClick={() => setUiError("")}>
            ×
          </button>
        </div>
      )}

      {/* PRIMEIRO BOOT: CARTÃO ÚNICO DE AUTH TAILSCALE */}
      {s.ready && !s.tsnetAuthenticated && s.ingressStatus !== "ONLINE" ? (
        <main className="dd-auth-wrap">
          <div className="dd-auth-card">
            <h2>Conectar nó Tailscale</h2>
            <p className="dd-muted">
              O nó <code className="dd-mono">{s.tsnetHostname}</code> roda embutido.
              Sem daemon, sem serviço no sistema.
            </p>
            <button
              className="dd-btn dd-btn-primary"
              onClick={() => void sendCommand("ingress.auth_start")}
            >
              Autenticar no navegador
            </button>

            {s.authURL && (
              <div className="dd-auth-url">
                <span className="dd-muted">Abra esta URL para aprovar o nó:</span>
                <div className="dd-row-between">
                  <a
                    href={s.authURL}
                    target="_blank"
                    rel="noreferrer"
                    className="dd-mono"
                  >
                    {s.authURL}
                  </a>
                  <button
                    className="dd-btn"
                    onClick={() =>
                      void navigator.clipboard.writeText(s.authURL).catch(() => {})
                    }
                  >
                    Copiar
                  </button>
                </div>
              </div>
            )}

            <div className="dd-auth-key-row">
              <input
                className="dd-input dd-mono"
                type="password"
                placeholder="Ou cole uma Auth Key (tskey-auth-...)"
                value={authKey}
                onChange={(e) => setAuthKey(e.target.value)}
              />
              <button
                className="dd-btn"
                disabled={!authKey.trim()}
                onClick={() =>
                  void sendCommand("ingress.auth_key", { auth_key: authKey })
                }
              >
                Usar Key
              </button>
            </div>
          </div>
        </main>
      ) : (
        <div className="dd-body">
          {/* 2. COLUNA ESQUERDA: SESSÕES */}
          <aside className="dd-sidebar">
            <div className="dd-sidebar-list">
              <button
                className={`dd-session-all ${selectedId === null ? "active" : ""}`}
                onClick={() => setSelectedId(null)}
              >
                Todas as sessões ({sessionList.length})
              </button>

              {sessionList.map((sess) => {
                const isL3 = sess.freedom_level === "L3_UNCHAINED";
                return (
                  <div
                    key={sess.id}
                    className={`dd-session-card ${selectedId === sess.id ? "active" : ""} ${isL3 ? "l3" : ""}`}
                    onClick={() => setSelectedId(sess.id)}
                  >
                    <div className="dd-row-between">
                      <strong>{sess.label}</strong>
                      <div className="dd-actions">
                        <span className="dd-mono dd-muted dd-ttl-badge">
                          {formatExpiry(sess.expires_at)}
                        </span>
                        <button
                          className="dd-icon-btn"
                          title="Encerrar sessão"
                          onClick={(e) => {
                            e.stopPropagation();
                            void sendCommand("session.kill", {
                              session_id: sess.id,
                            });
                          }}
                        >
                          ×
                        </button>
                      </div>
                    </div>

                    <div className="dd-mono dd-path" title={sess.workspace_root}>
                      {sess.workspace_root}
                    </div>

                    <div className="dd-row-between dd-meta">
                      <select
                        className="dd-select"
                        value={sess.freedom_level}
                        onClick={(e) => e.stopPropagation()}
                        onChange={(e) =>
                          void changeLevel(sess.id, e.target.value as FreedomLevel)
                        }
                      >
                        {LEVELS.map((l) => (
                          <option key={l.value} value={l.value}>
                            {l.short}
                          </option>
                        ))}
                      </select>

                      {s.os === "linux" ? (
                        <button
                          className={`dd-chip ${sess.admin_mode ? "dd-chip-admin" : ""}`}
                          title="Alternar sudo nesta sessão"
                          onClick={(e) => {
                            e.stopPropagation();
                            void toggleSessionAdmin(sess.id, sess.admin_mode);
                          }}
                        >
                          {sess.admin_mode ? "sudo ON" : "sudo OFF"}
                        </button>
                      ) : (
                        sess.admin_mode && (
                          <span className="dd-chip dd-chip-admin">UAC</span>
                        )
                      )}
                    </div>

                    <div className="dd-row-between dd-meta">
                      <span className="dd-muted">
                        {sess.connection_state === "CONNECTED"
                          ? "● conectado"
                          : "aguardando"}{" "}
                        · {sess.active_procs}p · {sess.rejected_requests}x
                      </span>
                      {sess.mcp_url && (
                        <button
                          className="dd-link"
                          onClick={(e) => {
                            e.stopPropagation();
                            void navigator.clipboard.writeText(sess.mcp_url);
                          }}
                        >
                          Copiar URL
                        </button>
                      )}
                    </div>
                  </div>
                );
              })}
            </div>

            {showNew ? (
              <div className="dd-new-form">
                <input
                  className="dd-input"
                  placeholder="Rótulo (ex: Gemini · Repo)"
                  value={label}
                  onChange={(e) => setLabel(e.target.value)}
                />
                <div className="dd-picker-row">
                  <input
                    className="dd-input dd-mono"
                    placeholder="Caminho da pasta (workspace)"
                    value={workspace}
                    onChange={(e) => setWorkspace(e.target.value)}
                  />
                  <button
                    type="button"
                    className="dd-btn"
                    onClick={() => void pickWorkspace()}
                  >
                    Pasta...
                  </button>
                </div>
                <div className="dd-row-between">
                  <select
                    className="dd-select"
                    value={level}
                    onChange={(e) => setLevel(e.target.value as FreedomLevel)}
                  >
                    {LEVELS.map((l) => (
                      <option key={l.value} value={l.value}>
                        {l.short}
                      </option>
                    ))}
                  </select>
                  <div className="dd-ttl-wrap">
                    <input
                      className="dd-input dd-ttl"
                      type="number"
                      min={0}
                      value={ttl}
                      title="0 = sem limite (dura até fechar o app)"
                      onChange={(e) => setTtl(Number(e.target.value))}
                    />
                    <span className="dd-muted">min (0=∞)</span>
                  </div>
                </div>

                <label className="dd-checkbox-row">
                  <input
                    type="checkbox"
                    checked={s.os === "windows" ? s.isElevated : newAdminMode}
                    disabled={s.os === "windows"}
                    onChange={(e) => {
                      const next = e.target.checked;
                      setNewAdminMode(next);
                      if (next && !s.adminReady) {
                        void enableAdmin();
                      }
                    }}
                  />
                  <span className="dd-muted">
                    {s.os === "windows"
                      ? s.isElevated
                        ? "Modo Admin ativo (UAC)"
                        : "Modo Admin: clique em Admin (UAC) no topo"
                      : "Permitir sudo nesta sessão"}
                  </span>
                </label>

                <div className="dd-row-between">
                  <button className="dd-btn" onClick={() => setShowNew(false)}>
                    Cancelar
                  </button>
                  <button
                    className="dd-btn dd-btn-primary"
                    onClick={() => void createSession()}
                  >
                    Criar
                  </button>
                </div>
              </div>
            ) : (
              <button
                className="dd-btn dd-btn-primary dd-new-btn"
                onClick={() => setShowNew(true)}
              >
                {T.newSession}
              </button>
            )}
          </aside>

          {/* 3. ÁREA PRINCIPAL: APROVAÇÃO + STREAM */}
          <main className="dd-main">
            {activeApproval && (
              <section className="dd-approval">
                <div className="dd-row-between">
                  <div>
                    <span className="dd-badge-warn">
                      APROVAÇÃO ({s.approvals.length})
                    </span>
                    <strong className="dd-mono"> {activeApproval.tool}</strong>
                    {activeApproval.outside_workspace && (
                      <span className="dd-badge-danger"> FORA DO WORKSPACE</span>
                    )}
                  </div>
                  <span className="dd-muted dd-mono">
                    {activeApproval.cwd || activeApproval.path}
                  </span>
                </div>

                {activeApproval.command && (
                  <pre className="dd-code">{activeApproval.command}</pre>
                )}
                {activeApproval.diff && (
                  <pre className="dd-code dd-diff">{activeApproval.diff}</pre>
                )}

                <div className="dd-actions">
                  <button
                    className="dd-btn dd-btn-primary"
                    onClick={() =>
                      void sendCommand("approval.decide", {
                        approval_id: activeApproval.id,
                        decision: "allow_once",
                      })
                    }
                  >
                    Permitir 1x [Enter]
                  </button>

                  {activeApproval.suggested_pattern && (
                    <button
                      className="dd-btn"
                      onClick={() =>
                        void sendCommand("approval.decide", {
                          approval_id: activeApproval.id,
                          decision: "allow_pattern",
                          pattern: activeApproval.suggested_pattern,
                        })
                      }
                    >
                      Permitir "{activeApproval.suggested_pattern}" na sessão
                    </button>
                  )}

                  <button
                    className="dd-btn dd-btn-danger"
                    onClick={() =>
                      void sendCommand("approval.decide", {
                        approval_id: activeApproval.id,
                        decision: "deny",
                      })
                    }
                  >
                    Negar [Esc]
                  </button>
                </div>
              </section>
            )}

            <div className="dd-stream-bar">
              <input
                className="dd-input dd-mono"
                placeholder="Filtrar stream por comando, caminho ou tool..."
                value={filter}
                onChange={(e) => setFilter(e.target.value)}
              />
            </div>

            <div className="dd-stream">
              {visibleStream.length === 0 ? (
                <div className="dd-empty dd-muted">
                  Nenhuma atividade registrada. Crie uma sessão e cole a URL MCP
                  na IA web.
                </div>
              ) : (
                visibleStream.map((entry) => (
                  <details
                    key={entry.id}
                    className={`dd-entry dd-st-${entry.status}`}
                  >
                    <summary className="dd-entry-head">
                      <span className="dd-mono dd-tag">
                        {entry.tool || entry.kind}
                      </span>
                      <span className="dd-mono dd-summary">{entry.summary}</span>
                      <span className="dd-entry-right">
                        {entry.exit_code !== undefined && (
                          <span className="dd-mono dd-muted">
                            exit {entry.exit_code}
                          </span>
                        )}
                        {entry.duration_ms !== undefined && (
                          <span className="dd-mono dd-muted">
                            {entry.duration_ms}ms
                          </span>
                        )}
                        {entry.reversible && !entry.reverted && entry.session_id && (
                          <button
                            className="dd-link"
                            onClick={(e) => {
                              e.preventDefault();
                              void sendCommand("undo.revert", {
                                session_id: entry.session_id,
                                entry_id: entry.id,
                              });
                            }}
                          >
                            Reverter
                          </button>
                        )}
                        {entry.reverted && (
                          <span className="dd-muted">revertido</span>
                        )}
                      </span>
                    </summary>

                    <div className="dd-entry-body">
                      {entry.cwd && (
                        <div className="dd-mono dd-muted">cwd: {entry.cwd}</div>
                      )}
                      {entry.diff && (
                        <pre className="dd-code dd-diff">{entry.diff}</pre>
                      )}
                      {entry.stdout && <pre className="dd-code">{entry.stdout}</pre>}
                      {entry.stderr && (
                        <pre className="dd-code dd-err">{entry.stderr}</pre>
                      )}
                    </div>
                  </details>
                ))
              )}
            </div>
          </main>
        </div>
      )}
    </div>
  );
}

