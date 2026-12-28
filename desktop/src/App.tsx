import { FormEvent, useEffect, useMemo, useState } from "react";
import { invoke } from "@tauri-apps/api/core";
import { listen } from "@tauri-apps/api/event";
import { open } from "@tauri-apps/plugin-dialog";
import deskdoorMark from "./assets/deskdoor-mark.png";
import { UpstreamsView } from "./components/UpstreamsView";
import {
  handleTitlebarContextMenu,
  handleTitlebarMouseDown,
  ResizeHandles,
  WindowControls,
} from "./components/WindowControls";
import {
  detectLocale,
  formatIngressError,
  getMessages,
  type Messages,
} from "./i18n";
import { sendCommand } from "./ipc/bridge";
import type {
  ApprovalRequest,
  FreedomLevel,
  IngressState,
  PinDriftPayload,
  SessionView,
  StreamEntry,
} from "./ipc/types";
import { useDeskDoorStore } from "./state/store";
import "./styles.css";

const LEVELS: { value: FreedomLevel; code: string; short: string }[] = [
  { value: "L0_READ", code: "L0", short: "L0 READ" },
  { value: "L1_GUARDED", code: "L1", short: "L1 GUARDED" },
  { value: "L2_SCOPED", code: "L2", short: "L2 SCOPED" },
  { value: "L3_UNCHAINED", code: "L3", short: "L3 UNCHAINED" },
];

const GITHUB_URL = "https://github.com/surf4cedeep/deskdoor";
const SUPPORT_WALLET = "0x4f4317c9F60CF49f233B181850424a4FF1A103D5";

function IconPlug() {
  return (
    <svg
      width="14"
      height="14"
      viewBox="0 0 16 16"
      fill="none"
      aria-hidden="true"
      className="dd-svg-icon"
    >
      <path
        d="M6 2.5v3M10 2.5v3M4 5.5h8v2a4 4 0 0 1-8 0v-2ZM8 11.5v2.5"
        stroke="currentColor"
        strokeWidth="1.4"
        strokeLinecap="square"
      />
    </svg>
  );
}

function IconSettings() {
  return (
    <svg
      width="14"
      height="14"
      viewBox="0 0 16 16"
      fill="none"
      aria-hidden="true"
      className="dd-svg-icon"
    >
      <circle cx="8" cy="8" r="2.2" stroke="currentColor" strokeWidth="1.4" />
      <path
        d="M8 1.75v1.5M8 12.75v1.5M1.75 8h1.5M12.75 8h1.5M3.58 3.58l1.06 1.06M11.36 11.36l1.06 1.06M12.42 3.58l-1.06 1.06M4.64 11.36l-1.06 1.06"
        stroke="currentColor"
        strokeWidth="1.4"
        strokeLinecap="square"
      />
    </svg>
  );
}

function IconArrowLeft() {
  return (
    <svg
      width="14"
      height="14"
      viewBox="0 0 16 16"
      fill="none"
      aria-hidden="true"
      className="dd-svg-icon"
    >
      <path
        d="M13 8H3.5M7 4.25L3.25 8 7 11.75"
        stroke="currentColor"
        strokeWidth="1.5"
        strokeLinecap="square"
      />
    </svg>
  );
}

function IconCopy() {
  return (
    <svg
      width="14"
      height="14"
      viewBox="0 0 16 16"
      fill="none"
      aria-hidden="true"
      className="dd-svg-icon"
    >
      <rect
        x="5.5"
        y="5.5"
        width="8"
        height="8"
        stroke="currentColor"
        strokeWidth="1.4"
      />
      <path
        d="M10.5 5.5V2.5h-8v8h3"
        stroke="currentColor"
        strokeWidth="1.4"
      />
    </svg>
  );
}

function IconCheck() {
  return (
    <svg
      width="14"
      height="14"
      viewBox="0 0 16 16"
      fill="none"
      aria-hidden="true"
      className="dd-svg-icon"
    >
      <path
        d="M3 8.5l3.2 3.2L13 4.8"
        stroke="currentColor"
        strokeWidth="1.6"
        strokeLinecap="square"
      />
    </svg>
  );
}

function parseTtlInput(
  raw: string,
  t: Messages
): { ok: true; value: number } | { ok: false; error: string } {
  const trimmed = raw.trim();
  if (!trimmed) {
    return { ok: false, error: t.ttlInvalidError };
  }
  if (/^-\d+(\.\d+)?$/.test(trimmed)) {
    return { ok: false, error: t.ttlNegativeError };
  }
  if (!/^\d+$/.test(trimmed)) {
    return { ok: false, error: t.ttlInvalidError };
  }
  const parsed = Number(trimmed);
  if (!Number.isSafeInteger(parsed) || parsed < 0) {
    return { ok: false, error: t.ttlInvalidError };
  }
  return { ok: true, value: parsed };
}

async function copyTextWithFallback(text: string): Promise<boolean> {
  if (typeof navigator !== "undefined" && navigator.clipboard?.writeText) {
    try {
      await navigator.clipboard.writeText(text);
      return true;
    } catch {
      // cai para fallback via textarea abaixo
    }
  }
  try {
    const area = document.createElement("textarea");
    area.value = text;
    area.setAttribute("readonly", "");
    area.style.position = "fixed";
    area.style.left = "-9999px";
    document.body.appendChild(area);
    area.select();
    const ok = document.execCommand("copy");
    document.body.removeChild(area);
    return ok;
  } catch {
    return false;
  }
}

interface HotkeyStatus {
  armed: boolean;
  label: string;
  reason?: string | null;
}

function levelCode(lv: FreedomLevel): string {
  switch (lv) {
    case "L0_READ":
      return "L0";
    case "L1_GUARDED":
      return "L1";
    case "L2_SCOPED":
      return "L2";
    case "L3_UNCHAINED":
      return "L3";
  }
}

function formatClock(iso?: string): string {
  if (!iso) return "--:--:--";
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return "--:--:--";
  return d.toTimeString().slice(0, 8);
}

function formatRemaining(
  expiresIso: string,
  nowMs: number,
  t: Messages
): string {
  if (!expiresIso) return t.noTimeLimit;
  const exp = new Date(expiresIso).getTime();
  if (Number.isNaN(exp)) return t.noTimeLimit;
  const diffSec = Math.max(0, Math.floor((exp - nowMs) / 1000));
  const mins = Math.floor(diffSec / 60);
  const secs = diffSec % 60;
  return t.remainingTime(mins, secs);
}

function statusBadgeMeta(
  status: IngressState,
  t: Messages
): { cls: string; label: string } {
  switch (status) {
    case "ONLINE":
      return { cls: "dd-status-online", label: t.statusOnline };
    case "CONNECTING":
      return { cls: "dd-status-connecting", label: t.statusConnecting };
    case "ERROR":
      return { cls: "dd-status-error", label: t.statusError };
    case "OFFLINE":
    default:
      return { cls: "dd-status-offline", label: t.statusOffline };
  }
}

function approvalKindMeta(
  appr: ApprovalRequest,
  t: Messages
): { label: string; isDiff: boolean; isMcp: boolean } {
  if (appr.upstream_alias) {
    return {
      label: t.kindMcpTool(appr.upstream_alias),
      isDiff: false,
      isMcp: true,
    };
  }
  if (appr.tool === "shell_exec") {
    return { label: t.kindShellCommand, isDiff: false, isMcp: false };
  }
  if (appr.tool === "fs_write") {
    return { label: t.kindFileDiff, isDiff: true, isMcp: false };
  }
  return { label: appr.tool, isDiff: false, isMcp: false };
}

function streamHeadline(entry: StreamEntry, t: Messages): string {
  if (entry.kind === "security_alert") {
    return entry.upstream_alias ? entry.summary : t.streamSecAlert;
  }
  if (entry.kind === "undo") {
    return t.streamUndo;
  }
  if (entry.status === "denied") {
    return t.streamDenied(entry.tool ?? entry.kind);
  }
  if (entry.upstream_alias) {
    const toolName = entry.upstream_tool || entry.tool || "tool";
    return entry.status === "running"
      ? t.streamMcpRunning(entry.upstream_alias, toolName)
      : t.streamMcpDone(entry.upstream_alias, toolName);
  }
  switch (entry.tool) {
    case "fs_write":
      return t.streamFsWrite;
    case "fs_read":
      return t.streamFsRead;
    case "fs_list":
      return t.streamFsList;
    case "shell_exec":
      return entry.status === "running"
        ? t.streamShellRunning
        : t.streamShellDone;
    default:
      return entry.summary;
  }
}

function streamDetailLine(entry: StreamEntry): string {
  const parts: string[] = [];
  if (entry.command) {
    parts.push(`$ ${entry.command}`);
  } else if (entry.path) {
    parts.push(entry.path);
  } else {
    parts.push(entry.summary);
  }
  if (entry.exit_code !== undefined) {
    parts.push(`exit ${entry.exit_code}`);
  }
  if (entry.duration_ms !== undefined) {
    parts.push(`${entry.duration_ms}ms`);
  }
  if (entry.status === "denied" && entry.stderr) {
    parts.push(entry.stderr);
  }
  return parts.join(" · ");
}

function renderDiffLines(diff: string) {
  const lines = diff.replace(/\n$/, "").split("\n");
  return lines.map((line, i) => {
    let cls = "dd-code-line t-mono-sm dd-diff-ctx";
    if (line.startsWith("-") && !line.startsWith("---")) {
      cls = "dd-code-line t-mono-sm dd-diff-del";
    } else if (line.startsWith("+") && !line.startsWith("+++")) {
      cls = "dd-code-line t-mono-sm dd-diff-add";
    }
    return (
      <code key={i} className={cls}>
        {line}
      </code>
    );
  });
}

export default function App() {
  const locale = useMemo(() => detectLocale(), []);
  const t = useMemo(() => getMessages(locale), [locale]);

  const s = useDeskDoorStore();
  const sessionList = useMemo(() => Object.values(s.sessions), [s.sessions]);
  const hasTimedSession = useMemo(
    () => sessionList.some((sess) => Boolean(sess.expires_at)),
    [sessionList]
  );
  const [selectedId, setSelectedId] = useState<string | null>(null);
  const [showNew, setShowNew] = useState(false);
  const [activeView, setActiveView] = useState<"panel" | "mcps" | "settings">(
    "panel"
  );
  const [winMaximized, setWinMaximized] = useState(false);
  const [reapprovingKey, setReapprovingKey] = useState<string | null>(null);
  const [confirmResetNode, setConfirmResetNode] = useState(false);
  const [resettingNode, setResettingNode] = useState(false);
  const [nodeResetBanner, setNodeResetBanner] = useState("");
  const [walletCopyState, setWalletCopyState] = useState<
    "idle" | "copied" | "failed"
  >("idle");
  const [settingsError, setSettingsError] = useState("");
  const [checkingUpdate, setCheckingUpdate] = useState(false);
  const [downloadingUpdate, setDownloadingUpdate] = useState(false);
  const [updateCheck, setUpdateCheck] = useState<{
    current_version: string;
    latest_version?: string;
    available: boolean;
    notes?: string;
    artifact_sha256?: string;
  } | null>(null);
  const [updateDownloaded, setUpdateDownloaded] = useState<{
    version: string;
    path: string;
  } | null>(null);
  const [expandedEntries, setExpandedEntries] = useState<
    Record<string, boolean>
  >({});
  const [copiedId, setCopiedId] = useState<string | null>(null);
  const [copiedAuthUrl, setCopiedAuthUrl] = useState(false);
  const [nowMs, setNowMs] = useState(() => Date.now());

  // Conectar nó (Auth Key / Relay recolhíveis)
  const [authKeyExpanded, setAuthKeyExpanded] = useState(false);
  const [authKey, setAuthKey] = useState("");
  const [relayExpanded, setRelayExpanded] = useState(false);
  const [relayUrl, setRelayUrl] = useState("");

  // Modal Nova Sessão
  const [label, setLabel] = useState("");
  const [workspace, setWorkspace] = useState("");
  const [level, setLevel] = useState<FreedomLevel>("L1_GUARDED");
  const [ttlInput, setTtlInput] = useState("30");
  const [ttlError, setTtlError] = useState("");
  const [modalError, setModalError] = useState("");
  const [protectedLocked, setProtectedLocked] = useState(true);
  const [gitStaging, setGitStaging] = useState(false);
  const [compactTools, setCompactTools] = useState(false);
  const [multiAi, setMultiAi] = useState(false);
  const [selectedUpstreamIds, setSelectedUpstreamIds] = useState<string[]>([]);
  const [allowAutoWithRemoteMCP, setAllowAutoWithRemoteMCP] = useState(false);
  const [creating, setCreating] = useState(false);
  const [uiError, setUiError] = useState("");

  // Atalho global STOP ALL
  const [hotkey, setHotkey] = useState<HotkeyStatus | null>(null);
  const [panicFlash, setPanicFlash] = useState(false);

  const activeApproval = s.approvals[0] ?? null;
  const totalProcs = sessionList.reduce((acc, x) => acc + x.active_procs, 0);
  const badge = statusBadgeMeta(s.ingressStatus, t);
  const isStaleNodeError =
    s.ingressErrorCode === "NODE_STATE_STALE" ||
    s.ingressErrorCode === "NODE_NEEDS_MACHINE_AUTH";
  const ingressErrorDisplay = formatIngressError(
    s.ingressErrorCode,
    s.ingressError,
    t
  );
  const modalErrorDisplay =
    modalError && s.ingressStatus === "ERROR" && s.ingressErrorCode
      ? formatIngressError(s.ingressErrorCode, modalError, t)
      : modalError;

  async function decideApproval(
    approvalId: string,
    decision: "allow_once" | "allow_pattern" | "deny",
    pattern?: string
  ) {
    setUiError("");
    try {
      await sendCommand("approval.decide", {
        approval_id: approvalId,
        decision,
        ...(pattern ? { pattern } : {}),
      });
    } catch (err) {
      // Aprovação expirada ou cliente desistiu: mostrar, nunca engolir.
      setUiError(
        t.approvalDecideError(err instanceof Error ? err.message : String(err))
      );
    }
  }

  function openResetNodeFlow() {
    setShowNew(false);
    setModalError("");
    setTtlError("");
    setSettingsError("");
    setActiveView("settings");
    setConfirmResetNode(true);
  }

  useEffect(() => {
    document.documentElement.lang = locale === "pt" ? "pt-BR" : "en";
  }, [locale]);

  // Aprovacao pendente com a janela minimizada/sem foco pisca na barra
  // de tarefas; o Rust para ao focar e ao decidir/expirar/cancelar.
  useEffect(() => {
    void invoke("set_pending_approvals", { count: s.approvals.length }).catch(
      () => {}
    );
  }, [s.approvals.length]);

  // Relógio de 1s apenas quando houver sessão com tempo limite definido
  useEffect(() => {
    if (!hasTimedSession) return;
    setNowMs(Date.now());
    const timer = window.setInterval(() => setNowMs(Date.now()), 1000);
    return () => window.clearInterval(timer);
  }, [hasTimedSession]);

  // Limpa filtro se a sessão selecionada foi encerrada
  useEffect(() => {
    if (selectedId && !s.sessions[selectedId]) {
      setSelectedId(null);
    }
  }, [s.sessions, selectedId]);

  useEffect(() => {
    const isTauri =
      typeof window !== "undefined" && "__TAURI_INTERNALS__" in window;
    if (isTauri) {
      invoke<{ maximized: boolean; focused: boolean }>("window_state")
        .then((st) => setWinMaximized(Boolean(st?.maximized)))
        .catch(() => {});
    }
    const unlistenWinPromise = isTauri
      ? listen<{ maximized: boolean; focused: boolean }>(
          "window-state-changed",
          (ev) => {
            setWinMaximized(Boolean(ev.payload?.maximized));
          }
        )
      : Promise.resolve(() => {});

    invoke<HotkeyStatus>("get_panic_hotkey_status")
      .then(setHotkey)
      .catch(() => {});

    const unlistenPromise = listen("panic-triggered", () => {
      setPanicFlash(true);
      setTimeout(() => setPanicFlash(false), 900);
    });

    // Fallback local quando a janela está focada (ex.: Wayland sem grab global)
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
      unlistenWinPromise.then((fn) => fn());
    };
  }, []);

  // Atalhos de teclado: Esc fecha modal, MCPs ou Ajustes; fora deles Enter = Permitir 1x, Esc = Negar
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (showNew) {
        if (e.key === "Escape") {
          e.preventDefault();
          setShowNew(false);
          setTtlError("");
          setModalError("");
        }
        return;
      }
      if (activeView !== "panel") {
        if (e.key === "Escape") {
          e.preventDefault();
          if (confirmResetNode) {
            setConfirmResetNode(false);
          } else {
            setActiveView("panel");
          }
        }
        return;
      }
      if (!activeApproval) return;
      const tag = (e.target as HTMLElement)?.tagName;
      if (tag === "INPUT" || tag === "SELECT" || tag === "TEXTAREA") return;

      if (e.key === "Enter") {
        e.preventDefault();
        void decideApproval(activeApproval.id, "allow_once");
      } else if (e.key === "Escape") {
        e.preventDefault();
        void decideApproval(activeApproval.id, "deny");
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [activeApproval, showNew, activeView, confirmResetNode]);

  const visibleStream = useMemo(() => {
    if (!selectedId) return s.stream;
    return s.stream.filter(
      (e) => !e.session_id || e.session_id === selectedId
    );
  }, [s.stream, selectedId]);

  const visibleDrifts = useMemo(() => {
    if (!selectedId) return s.pinDrifts;
    return s.pinDrifts.filter(
      (d) => !d.session_id || d.session_id === selectedId
    );
  }, [s.pinDrifts, selectedId]);

  const selectedHasRemoteMCP = useMemo(
    () =>
      selectedUpstreamIds.some(
        (id) => s.upstreams.find((u) => u.id === id)?.transport === "http"
      ),
    [selectedUpstreamIds, s.upstreams]
  );

  async function reapprovePinDrift(drift: PinDriftPayload) {
    if (!drift.session_id) return;
    const key = `${drift.session_id}:${drift.upstream_id}:${drift.tool_name}`;
    setReapprovingKey(key);
    setUiError("");
    try {
      await sendCommand("upstream.reapprove_pin", {
        session_id: drift.session_id,
        upstream_id: drift.upstream_id,
        tool_name: drift.tool_name,
        expected_sha256: drift.live_sha256,
      });
    } catch (err) {
      setUiError(err instanceof Error ? err.message : String(err));
    } finally {
      setReapprovingKey(null);
    }
  }

  function selectModalLevel(next: FreedomLevel) {
    setLevel(next);
  }

  function closeNewModal() {
    setShowNew(false);
    setTtlError("");
    setModalError("");
  }

  async function openExternalUrl(url: string) {
    setSettingsError("");
    try {
      if (typeof window !== "undefined" && "__TAURI_INTERNALS__" in window) {
        await invoke("open_external_url", { url });
      } else {
        window.open(url, "_blank", "noopener,noreferrer");
      }
    } catch (err) {
      const msg = err instanceof Error ? err.message : String(err);
      setSettingsError(t.openGithubError(msg));
    }
  }

  async function copySupportWallet() {
    const ok = await copyTextWithFallback(SUPPORT_WALLET);
    setWalletCopyState(ok ? "copied" : "failed");
    window.setTimeout(() => {
      setWalletCopyState((cur) => (cur === (ok ? "copied" : "failed") ? "idle" : cur));
    }, 2600);
  }

  async function confirmCreateNewNode() {
    setSettingsError("");
    setResettingNode(true);
    try {
      const res = await sendCommand<{
        old_hostname: string;
        new_hostname: string;
        logged_out: boolean;
        logout_error?: string;
      }>("ingress.reset_node", { confirm: true });
      setConfirmResetNode(false);
      setActiveView("panel");
      setSelectedId(null);
      if (res?.new_hostname) {
        const oldName = res.old_hostname || s.tsnetHostname || "tsnet";
        setNodeResetBanner(
          res.logout_error
            ? t.nodeResetDoneOfflineBanner(oldName, res.new_hostname)
            : t.nodeResetDoneBanner(oldName, res.new_hostname)
        );
      }
    } catch (err) {
      const msg = err instanceof Error ? err.message : String(err);
      setSettingsError(t.nodeResetError(msg));
    } finally {
      setResettingNode(false);
    }
  }

  async function pickWorkspace() {
    try {
      const selected = await open({
        directory: true,
        multiple: false,
        defaultPath: workspace.trim() || undefined,
        title: t.pickFolderDialogTitle,
      });

      if (typeof selected === "string" && selected.length > 0) {
        setWorkspace(selected);
        setModalError("");
        if (!label.trim()) {
          const folderName = selected
            .replace(/[\\/]+$/, "")
            .split(/[\\/]/)
            .pop();
          if (folderName) setLabel(folderName);
        }
      }
    } catch (err) {
      setModalError(t.pickFolderError((err as Error).message));
    }
  }

  async function createSession(e?: FormEvent) {
    e?.preventDefault();
    setUiError("");
    setModalError("");
    setTtlError("");

    if (!workspace.trim()) {
      setModalError(t.workspaceMissingError);
      return;
    }

    const ttlCheck = parseTtlInput(ttlInput, t);
    if (!ttlCheck.ok) {
      setTtlError(ttlCheck.error);
      return;
    }

    setCreating(true);
    try {
      const created = await sendCommand<{ id: string; mcp_url: string }>(
        "session.create",
        {
          label: label.trim() || t.defaultSessionLabel,
          workspace_root: workspace.trim(),
          freedom_level: level,
          ttl_minutes: ttlCheck.value,
          ttl_unlimited: ttlCheck.value === 0,
          protected_paths_locked: protectedLocked,
          admin_mode: false,
          upstream_ids:
            selectedUpstreamIds.length > 0 ? selectedUpstreamIds : undefined,
          allow_auto_with_remote_mcp: selectedHasRemoteMCP
            ? allowAutoWithRemoteMCP
            : false,
          git_staging: gitStaging,
          compact_tools: compactTools,
          multi_ai: multiAi,
        }
      );
      if (created?.mcp_url) {
        await copyTextWithFallback(created.mcp_url);
        setCopiedId(created.id);
        setTimeout(() => setCopiedId(null), 2000);
      }
      setSelectedId(created.id);
      closeNewModal();
      setLabel("");
      setGitStaging(false);
      setCompactTools(false);
      setMultiAi(false);
      setSelectedUpstreamIds([]);
      setAllowAutoWithRemoteMCP(false);
    } catch (err) {
      setModalError((err as Error).message);
    } finally {
      setCreating(false);
    }
  }

  async function changeLevel(sessionId: string, next: FreedomLevel) {
    if (next === "L3_UNCHAINED") {
      const ok = window.confirm(t.l3ConfirmPrompt);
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

  function copySessionUrl(sess: SessionView) {
    if (!sess.mcp_url) return;
    void navigator.clipboard.writeText(sess.mcp_url).then(() => {
      setCopiedId(sess.id);
      setTimeout(() => setCopiedId(null), 1800);
    });
  }

  function toggleEntry(id: string) {
    setExpandedEntries((prev) => ({ ...prev, [id]: !prev[id] }));
  }

  const showConnectNode =
    s.ready && !s.tsnetAuthenticated && s.ingressStatus !== "ONLINE";

  const renderSettingsMain = (backLabel: string) => {
    const currentNodeName = s.tsnetHostname || "tsnet · stdio";
    return (
      <main className="dd-settings-main">
        <section aria-labelledby="settings-title" className="dd-settings-card">
          <header className="dd-settings-header">
            <h1 id="settings-title" className="t-headline-md">
              {t.settingsTitle}
            </h1>

            <button
              type="button"
              className="dd-btn dd-btn-high t-label-lg"
              onClick={() => {
                setConfirmResetNode(false);
                setActiveView("panel");
              }}
            >
              <IconArrowLeft />
              <span>{backLabel}</span>
            </button>
          </header>

          <div className="dd-settings-body">
            <div className="dd-settings-note">
              <span className="t-label-sm uppercase tracking-wider dd-text-subtle">
                {t.creatorNoteHeading}
              </span>
              <p className="t-body-md dd-creator-message">{t.creatorMessage}</p>
            </div>

            <div className="dd-github-box">
              <div className="dd-github-meta">
                <span className="t-label-sm dd-node-label">{t.githubHint}</span>
                <code className="t-mono-sm dd-wallet-address">{GITHUB_URL}</code>
              </div>
              <button
                type="button"
                className="dd-btn dd-btn-primary dd-btn-shrink0 t-label-lg"
                onClick={() => void openExternalUrl(GITHUB_URL)}
              >
                <span className="ms-icon" aria-hidden="true">
                  open_in_new
                </span>
                <span>{t.githubBtn}</span>
              </button>
            </div>

            <div className="dd-support-panel">
              <div className="dd-row-between">
                <span className="t-label-sm uppercase tracking-wider dd-text-subtle">
                  {t.supportHeading}
                </span>
                <span className="t-mono-sm dd-support-network">
                  {t.supportAssetValue}
                </span>
              </div>

              <div className="dd-field">
                <span className="t-label-sm dd-node-label">
                  {t.supportWalletLabel}
                </span>
                <div className="dd-wallet-row">
                  <code className="t-mono-sm dd-wallet-address">
                    {SUPPORT_WALLET}
                  </code>
                  <button
                    type="button"
                    className={`dd-btn dd-btn-high dd-btn-shrink0 t-label-sm ${
                      walletCopyState === "copied" ? "dd-btn-copied" : ""
                    }`}
                    onClick={() => void copySupportWallet()}
                  >
                    {walletCopyState === "copied" ? <IconCheck /> : <IconCopy />}
                    <span>
                      {walletCopyState === "copied"
                        ? t.supportCopied
                        : t.supportCopy}
                    </span>
                  </button>
                </div>
              </div>

              {walletCopyState === "copied" && (
                <div role="status" className="dd-copy-feedback is-ok t-mono-sm">
                  {t.supportCopiedNotice}
                </div>
              )}
              {walletCopyState === "failed" && (
                <div role="alert" className="dd-copy-feedback is-err t-mono-sm">
                  {t.supportCopyFailedNotice}
                </div>
              )}
            </div>

            <div className="dd-node-panel">
              <div className="dd-row-between">
                <span className="t-label-sm uppercase tracking-wider dd-text-subtle">
                  {t.nodeSectionHeading}
                </span>
                <span className="t-mono-sm dd-support-network">
                  {s.tsnetAuthenticated
                    ? t.nodeStatusSaved
                    : t.nodeStatusPending}
                </span>
              </div>

              <p className="t-body-sm dd-connect-desc">
                {t.nodePersistenceDesc}
              </p>

              <div className="dd-wallet-row">
                <code className="t-mono-sm dd-wallet-address">
                  {currentNodeName}
                </code>
                {!confirmResetNode && (
                  <button
                    type="button"
                    className="dd-btn dd-btn-danger-subtle dd-btn-shrink0 t-label-sm"
                    disabled={resettingNode}
                    onClick={() => {
                      setSettingsError("");
                      setConfirmResetNode(true);
                    }}
                  >
                    {t.createNewNodeBtn}
                  </button>
                )}
              </div>

              {confirmResetNode && (
                <div role="alertdialog" className="dd-node-confirm">
                  <div className="dd-node-confirm-msg">
                    <span className="ms-icon" aria-hidden="true">
                      warning
                    </span>
                    <span className="t-body-sm">
                      {t.confirmNewNodePrompt(currentNodeName)}
                    </span>
                  </div>
                  <div className="dd-node-confirm-actions">
                    <button
                      type="button"
                      className="dd-btn t-label-sm"
                      disabled={resettingNode}
                      onClick={() => setConfirmResetNode(false)}
                    >
                      {t.cancel}
                    </button>
                    <button
                      type="button"
                      className="dd-btn dd-btn-danger-solid t-label-sm"
                      disabled={resettingNode}
                      onClick={() => void confirmCreateNewNode()}
                    >
                      {resettingNode
                        ? t.creatingNewNodeBtn
                        : t.confirmNewNodeBtn}
                    </button>
                  </div>
                </div>
              )}
            </div>

            {settingsError && (
              <div role="alert" className="dd-l3-alert">
                <span className="ms-icon" aria-hidden="true">
                  warning
                </span>
                <span className="t-body-sm">{settingsError}</span>
              </div>
            )}

            <div className="dd-node-panel">
              <div className="dd-row-between">
                <span className="t-label-sm uppercase tracking-wider dd-text-subtle">
                  {t.updatesSectionHeading}
                </span>
                <span className="t-mono-sm dd-support-network">v0.1.2</span>
              </div>

              <p className="t-body-sm dd-connect-desc">{t.updatesPolicyDesc}</p>

              <div className="dd-wallet-row">
                <button
                  type="button"
                  className="dd-btn dd-btn-high t-label-sm"
                  disabled={checkingUpdate || downloadingUpdate}
                  onClick={() => {
                    setSettingsError("");
                    setUpdateDownloaded(null);
                    setCheckingUpdate(true);
                    void sendCommand<{
                      current_version: string;
                      latest_version?: string;
                      available: boolean;
                      notes?: string;
                      artifact_sha256?: string;
                    }>("update.check")
                      .then((res) => setUpdateCheck(res))
                      .catch((err: Error) => setSettingsError(err.message))
                      .finally(() => setCheckingUpdate(false));
                  }}
                >
                  {checkingUpdate ? t.updatesCheckingBtn : t.updatesCheckBtn}
                </button>

                {updateCheck?.available && updateCheck.latest_version && (
                  <button
                    type="button"
                    className="dd-btn dd-btn-primary t-label-sm"
                    disabled={downloadingUpdate}
                    onClick={() => {
                      setSettingsError("");
                      setDownloadingUpdate(true);
                      void sendCommand<{ version: string; path: string }>(
                        "update.download",
                        { approved: true }
                      )
                        .then((res) => setUpdateDownloaded(res))
                        .catch((err: Error) => setSettingsError(err.message))
                        .finally(() => setDownloadingUpdate(false));
                    }}
                  >
                    {downloadingUpdate
                      ? t.updatesDownloadingBtn
                      : t.updatesApproveDownloadBtn}
                  </button>
                )}
              </div>

              {updateCheck && !updateCheck.available && (
                <div role="status" className="dd-copy-feedback is-ok t-mono-sm">
                  {t.updatesUpToDate(updateCheck.current_version)}
                </div>
              )}

              {updateCheck?.available && updateCheck.latest_version && (
                <div role="status" className="dd-copy-feedback is-ok t-mono-sm">
                  {t.updatesAvailableTitle(updateCheck.latest_version)}
                  {updateCheck.artifact_sha256
                    ? ` · SHA-256 ${updateCheck.artifact_sha256.slice(0, 12)}…`
                    : ""}
                </div>
              )}

              {updateDownloaded && (
                <div role="status" className="dd-copy-feedback is-ok t-mono-sm">
                  {t.updatesVerifiedNotice(
                    updateDownloaded.version,
                    updateDownloaded.path
                  )}
                </div>
              )}
            </div>
          </div>

          <footer className="dd-settings-footer">
            <span className="t-mono-sm dd-text-subtle">v0.1.2</span>
          </footer>
        </section>
      </main>
    );
  };

  // --- TELA 1: CONECTAR NÓ (Stitch deskdoor_conectar_n) ---
  if (showConnectNode) {
    const localNodeText = s.tsnetHostname || "tsnet · stdio";
    const endpointText =
      s.publicURL ||
      (s.tsnetHostname
        ? `https://${s.tsnetHostname}.ts.net`
        : "tsnet · Funnel");

    return (
      <div className="dd-app" data-maximized={String(winMaximized)}>
        <header
          className="dd-topbar"
          onMouseDown={(e) => handleTitlebarMouseDown(e, setWinMaximized)}
          onContextMenu={handleTitlebarContextMenu}
        >
          <ResizeHandles />
          <div className="dd-topbar-left">
            <div className="dd-brand">
              <img
                src={deskdoorMark}
                alt={t.brandAlt}
                title="DeskDoor"
                className="dd-brand-icon"
              />
              <span className="t-headline-sm uppercase tracking-wider dd-brand-name">
                DESKDOOR
              </span>
            </div>

            <div className="dd-vdiv" aria-hidden="true" />

            <span
              role="status"
              className={`dd-status-badge t-label-sm ${badge.cls}`}
            >
              {badge.label}
            </span>
          </div>

          <div className="dd-topbar-right">
            <div className="dd-node-address">
              <span className="t-label-sm dd-node-label">
                {t.localNodeLabel}
              </span>
              <code className="t-mono-sm dd-node-code-muted">
                {localNodeText}
              </code>
            </div>

            <div className="dd-topbar-actions">
              <button
                type="button"
                className={`dd-btn dd-btn-discrete t-label-lg ${
                  activeView === "mcps" ? "is-active" : ""
                }`}
                aria-label={t.mcpsAria}
                onClick={() => {
                  setConfirmResetNode(false);
                  setActiveView((v) => (v === "mcps" ? "panel" : "mcps"));
                }}
              >
                <IconPlug />
                <span>{t.mcpsBtn}</span>
                {s.upstreams.length > 0 && (
                  <span className="dd-nav-count t-mono-sm tabular-nums">
                    {s.upstreams.length}
                  </span>
                )}
              </button>

              <button
                type="button"
                className={`dd-btn dd-btn-discrete t-label-lg ${
                  activeView === "settings" ? "is-active" : ""
                }`}
                aria-label={t.settingsAria}
                onClick={() => {
                  setSettingsError("");
                  setConfirmResetNode(false);
                  setActiveView((v) =>
                    v === "settings" ? "panel" : "settings"
                  );
                }}
              >
                <IconSettings />
                <span>{t.settingsBtn}</span>
              </button>
            </div>

            <div className="dd-vdiv" aria-hidden="true" />

            <WindowControls
              maximized={winMaximized}
              onMaximizedChange={setWinMaximized}
              t={t}
            />
          </div>
        </header>

        {ingressErrorDisplay && (
          <div role="alert" className="dd-error-strip t-mono-sm">
            <span>{ingressErrorDisplay}</span>
            {isStaleNodeError && (
              <div className="dd-error-strip-actions">
                <button
                  type="button"
                  className="dd-btn dd-btn-danger-solid dd-btn-shrink0 t-label-sm"
                  onClick={openResetNodeFlow}
                >
                  {t.staleNodeActionBtn}
                </button>
              </div>
            )}
          </div>
        )}
        {uiError && (
          <div className="dd-error-strip t-mono-sm">
            <span>{uiError}</span>
            <button
              type="button"
              className="dd-strip-close t-mono-sm"
              onClick={() => setUiError("")}
            >
              ×
            </button>
          </div>
        )}

        {activeView === "settings" ? (
          renderSettingsMain(t.backToConnect)
        ) : activeView === "mcps" ? (
          <UpstreamsView
            t={t}
            backLabel={t.backToConnect}
            upstreams={s.upstreams}
            pinDrifts={s.pinDrifts}
            vaultBackend={s.vaultBackend}
            vaultAvailable={s.vaultAvailable}
            vaultError={s.vaultError}
            isElevated={s.isElevated}
            onBack={() => setActiveView("panel")}
            onReapproveDrift={reapprovePinDrift}
            reapprovingKey={reapprovingKey}
          />
        ) : (
        <main className="dd-connect-main">
          <section aria-labelledby="connect-title" className="dd-connect-card">
            <header className="dd-connect-header">
              <div className="dd-row-between">
                <h1 id="connect-title" className="t-headline-md">
                  {t.connectTitle}
                </h1>
                <span className="t-mono-sm dd-text-subtle">
                  {t.embeddedVersionTag}
                </span>
              </div>
              <p className="t-body-md dd-connect-desc">{t.connectDesc}</p>
            </header>

            <div className="dd-endpoint-box">
              <span className="t-label-sm dd-node-label">
                {t.endpointLabel}
              </span>
              <code className="t-mono-sm">{endpointText}</code>
            </div>

            {nodeResetBanner && (
              <div role="status" className="dd-reset-notice t-body-sm">
                {nodeResetBanner}
              </div>
            )}

            <div className="dd-connect-actions">
              <button
                type="button"
                className="dd-btn dd-btn-primary dd-btn-browser-auth t-label-lg"
                disabled={s.ingressStatus === "CONNECTING"}
                onClick={() => {
                  setUiError("");
                  setNodeResetBanner("");
                  void sendCommand("ingress.auth_start").catch((err: Error) =>
                    setUiError(err.message)
                  );
                }}
              >
                <span className="ms-icon" aria-hidden="true">
                  open_in_new
                </span>
                <span>
                  {s.ingressStatus === "CONNECTING"
                    ? t.authWaiting
                    : t.authInBrowser}
                </span>
              </button>

              {s.authURL && (
                <div className="dd-auth-url-box">
                  <span className="t-label-sm dd-node-label">
                    {t.approvalUrlLabel}
                  </span>
                  <div className="dd-row-between">
                    <a
                      href={s.authURL}
                      target="_blank"
                      rel="noreferrer"
                      className="t-mono-sm"
                    >
                      {s.authURL}
                    </a>
                    <button
                      type="button"
                      className="dd-btn dd-btn-high t-label-sm"
                      onClick={() => {
                        void navigator.clipboard
                          .writeText(s.authURL)
                          .then(() => {
                            setCopiedAuthUrl(true);
                            setTimeout(() => setCopiedAuthUrl(false), 1800);
                          })
                          .catch(() => {});
                      }}
                    >
                      {copiedAuthUrl ? t.copied : t.copy}
                    </button>
                  </div>
                </div>
              )}

              <div className="dd-authkey-section">
                <button
                  type="button"
                  aria-expanded={authKeyExpanded}
                  className="dd-authkey-toggle t-label-lg"
                  onClick={() => setAuthKeyExpanded((v) => !v)}
                >
                  <span>{t.useAuthKey}</span>
                  <span className="ms-icon" aria-hidden="true">
                    {authKeyExpanded ? "expand_less" : "expand_more"}
                  </span>
                </button>

                {authKeyExpanded && (
                  <div className="dd-authkey-panel">
                    <label
                      htmlFor="auth-key-input"
                      className="t-label-sm dd-node-label"
                    >
                      {t.authKeyLabel}
                    </label>
                    <div className="dd-input-row">
                      <input
                        id="auth-key-input"
                        type="password"
                        placeholder={t.authKeyPlaceholder}
                        className="dd-input t-mono-md"
                        value={authKey}
                        onChange={(e) => setAuthKey(e.target.value)}
                      />
                      <button
                        type="button"
                        disabled={!authKey.trim()}
                        className="dd-btn dd-btn-high t-label-lg"
                        onClick={() => {
                          setUiError("");
                          setNodeResetBanner("");
                          void sendCommand("ingress.auth_key", {
                            auth_key: authKey.trim(),
                          }).catch((err: Error) => setUiError(err.message));
                        }}
                      >
                        {t.connectBtn}
                      </button>
                    </div>
                  </div>
                )}
              </div>

              <div className="dd-authkey-section">
                <button
                  type="button"
                  aria-expanded={relayExpanded}
                  className="dd-authkey-toggle t-label-lg"
                  onClick={() => setRelayExpanded((v) => !v)}
                >
                  <span>{t.useRelayZeroConfig}</span>
                  <span className="ms-icon" aria-hidden="true">
                    {relayExpanded ? "expand_less" : "expand_more"}
                  </span>
                </button>

                {relayExpanded && (
                  <div className="dd-authkey-panel">
                    <label
                      htmlFor="relay-url-input"
                      className="t-label-sm dd-node-label"
                    >
                      {t.relayUrlLabel}
                    </label>
                    <div className="dd-input-row">
                      <input
                        id="relay-url-input"
                        type="url"
                        placeholder={t.relayUrlPlaceholder}
                        className="dd-input t-mono-md"
                        value={relayUrl}
                        onChange={(e) => setRelayUrl(e.target.value)}
                      />
                      <button
                        type="button"
                        disabled={!relayUrl.trim()}
                        className="dd-btn dd-btn-high t-label-lg"
                        onClick={() => {
                          setUiError("");
                          setNodeResetBanner("");
                          void sendCommand("ingress.set_relay", {
                            url: relayUrl.trim(),
                          }).catch((err: Error) => setUiError(err.message));
                        }}
                      >
                        {t.enableRelayBtn}
                      </button>
                    </div>
                  </div>
                )}
              </div>
            </div>
          </section>
        </main>
        )}
      </div>
    );
  }

  // --- TELA 2: PAINEL DE CONTROLE + TELA 3: MODAL NOVA SESSÃO ---
  const nodeDisplay = s.publicURL || t.tunnelOff;

  return (
    <div className="dd-app" data-maximized={String(winMaximized)}>
      {/* TOPO FIXO (BARRA PRÓPRIA) */}
      <header
        className="dd-topbar"
        onMouseDown={(e) => handleTitlebarMouseDown(e, setWinMaximized)}
        onContextMenu={handleTitlebarContextMenu}
      >
        <ResizeHandles />
        <div className="dd-topbar-left">
          <div className="dd-brand">
            <img
              src={deskdoorMark}
              alt={t.brandAlt}
              title="DeskDoor"
              className="dd-brand-icon"
            />
            <span className="t-headline-sm uppercase tracking-wider dd-brand-name">
              DESKDOOR
            </span>
          </div>

          <div className="dd-vdiv" aria-hidden="true" />

          <span
            role="status"
            className={`dd-status-badge t-label-sm ${badge.cls}`}
          >
            {badge.label}
          </span>

          <div className="dd-vdiv" aria-hidden="true" />

          <div className="dd-node-address">
            <span className="t-label-sm dd-node-label">{t.nodeLabel}</span>
            <code
              className={`t-mono-sm dd-node-code ${
                s.publicURL ? "dd-node-copyable" : "dd-node-code-muted"
              }`}
              title={s.publicURL ? t.copyBaseUrlTitle : nodeDisplay}
              onClick={() => {
                if (s.publicURL) {
                  void navigator.clipboard
                    .writeText(s.publicURL)
                    .catch(() => {});
                }
              }}
            >
              {nodeDisplay}
            </code>
          </div>
        </div>

        <div className="dd-topbar-right">
          <div className="dd-telemetry-box">
            <div className="dd-telemetry-metric">
              <span className="t-label-sm dd-node-label">
                {t.sessionsLabel}
              </span>
              <span className="t-mono-md tabular-nums">
                {sessionList.length}
              </span>
            </div>
            <div className="dd-vdiv-sm" aria-hidden="true" />
            <div className="dd-telemetry-metric">
              <span className="t-label-sm dd-node-label">
                {t.processesLabel}
              </span>
              <span className="t-mono-md tabular-nums">{totalProcs}</span>
            </div>
          </div>

          <div className="dd-topbar-actions">
            <button
              type="button"
              className={`dd-btn dd-btn-discrete t-label-lg ${
                activeView === "mcps" ? "is-active" : ""
              }`}
              aria-label={t.mcpsAria}
              title={t.mcpsBtn}
              onClick={() => {
                setConfirmResetNode(false);
                setActiveView((v) => (v === "mcps" ? "panel" : "mcps"));
              }}
            >
              <IconPlug />
              <span>{t.mcpsBtn}</span>
              {s.upstreams.length > 0 && (
                <span className="dd-nav-count t-mono-sm tabular-nums">
                  {s.upstreams.length}
                </span>
              )}
              {s.pinDrifts.length > 0 && (
                <span className="dd-drift-dot" aria-hidden="true" />
              )}
            </button>

            <button
              type="button"
              className={`dd-btn dd-btn-discrete t-label-lg ${
                activeView === "settings" ? "is-active" : ""
              }`}
              aria-label={t.settingsAria}
              title={t.settingsBtn}
              onClick={() => {
                setSettingsError("");
                setConfirmResetNode(false);
                setActiveView((v) => (v === "settings" ? "panel" : "settings"));
              }}
            >
              <IconSettings />
              <span>{t.settingsBtn}</span>
            </button>

            <button
              type="button"
              className="dd-btn t-label-lg"
              disabled={s.ingressStatus !== "ONLINE"}
              title={
                s.ingressStatus === "ONLINE"
                  ? t.cutNetworkActiveTitle
                  : t.cutNetworkOfflineTitle
              }
              onClick={() => void sendCommand("ingress.cut")}
            >
              <span className="ms-icon" aria-hidden="true">
                wifi_off
              </span>
              <span>{t.cutNetwork}</span>
            </button>

            <button
              type="button"
              className={`dd-btn dd-btn-danger-solid t-label-lg ${
                panicFlash ? "dd-panic-flash" : ""
              }`}
              title={
                hotkey?.armed
                  ? t.hotkeyArmedTitle(hotkey.label)
                  : hotkey?.reason || t.hotkeyFallbackTitle
              }
              onClick={() => void invoke("trigger_panic_stop_all")}
            >
              <span className="ms-icon" aria-hidden="true">
                emergency_home
              </span>
              <span>{t.stopAll}</span>
            </button>
          </div>

          <div className="dd-vdiv" aria-hidden="true" />

          <WindowControls
            maximized={winMaximized}
            onMaximizedChange={setWinMaximized}
            t={t}
          />
        </div>
      </header>

      {ingressErrorDisplay && (
        <div role="alert" className="dd-error-strip t-mono-sm">
          <span>{ingressErrorDisplay}</span>
          {isStaleNodeError && (
            <div className="dd-error-strip-actions">
              <button
                type="button"
                className="dd-btn dd-btn-danger-solid dd-btn-shrink0 t-label-sm"
                onClick={openResetNodeFlow}
              >
                {t.staleNodeActionBtn}
              </button>
            </div>
          )}
        </div>
      )}
      {uiError && (
        <div className="dd-error-strip t-mono-sm">
          <span>{uiError}</span>
          <button
            type="button"
            className="dd-strip-close t-mono-sm"
            onClick={() => setUiError("")}
          >
            ×
          </button>
        </div>
      )}

      {/* CORPO PRINCIPAL */}
      {activeView === "settings" ? (
        renderSettingsMain(t.backToPanel)
      ) : activeView === "mcps" ? (
        <UpstreamsView
          t={t}
          backLabel={t.backToPanel}
          upstreams={s.upstreams}
          pinDrifts={s.pinDrifts}
          vaultBackend={s.vaultBackend}
          vaultAvailable={s.vaultAvailable}
          vaultError={s.vaultError}
          isElevated={s.isElevated}
          onBack={() => setActiveView("panel")}
          onReapproveDrift={reapprovePinDrift}
          reapprovingKey={reapprovingKey}
        />
      ) : (
      <div className="dd-workspace-grid">
        {/* COLUNA ESQUERDA: SESSÕES ATIVAS */}
        <aside className="dd-sidebar">
          <div className="dd-sidebar-top">
            <div className="dd-sidebar-head">
              <h2 className="t-label-sm uppercase tracking-wider dd-sidebar-title">
                {t.activeSessions}
              </h2>
              <div className="dd-sidebar-head-right">
                {selectedId && (
                  <button
                    type="button"
                    className="dd-filter-reset t-mono-sm"
                    onClick={() => setSelectedId(null)}
                  >
                    {t.allFilter}
                  </button>
                )}
                <span className="t-mono-sm tabular-nums dd-text-muted">
                  {sessionList.length}
                </span>
              </div>
            </div>

            <ul className="dd-sessions-list">
              {sessionList.length === 0 ? (
                <li className="dd-session-empty t-body-sm">
                  {t.sessionsEmpty}
                </li>
              ) : (
                sessionList.map((sess) => {
                  const isSelected = selectedId === sess.id;
                  const isL3 = sess.freedom_level === "L3_UNCHAINED";
                  const isLow =
                    sess.freedom_level === "L0_READ" ||
                    sess.freedom_level === "L1_GUARDED";

                  return (
                    <li
                      key={sess.id}
                      className={`dd-session-item ${
                        isSelected ? "is-selected" : ""
                      }`}
                      onClick={() =>
                        setSelectedId((cur) =>
                          cur === sess.id ? null : sess.id
                        )
                      }
                    >
                      <div className="dd-session-info">
                        <div className="dd-session-title-row">
                          <span
                            className="t-headline-sm dd-session-name"
                            title={sess.label}
                          >
                            {sess.label}
                          </span>
                          <select
                            aria-label={t.sessionLevelAria(sess.label)}
                            title={t.sessionLevelTitle}
                            className={`dd-level-badge-select t-mono-sm tabular-nums ${
                              isL3 ? "is-l3" : isLow ? "is-muted" : ""
                            }`}
                            value={sess.freedom_level}
                            onClick={(e) => e.stopPropagation()}
                            onChange={(e) =>
                              void changeLevel(
                                sess.id,
                                e.target.value as FreedomLevel
                              )
                            }
                          >
                            {LEVELS.map((l) => (
                              <option key={l.value} value={l.value}>
                                {l.code}
                              </option>
                            ))}
                          </select>
                        </div>

                        <span
                          className="t-mono-sm dd-session-path"
                          title={sess.workspace_root}
                        >
                          {sess.workspace_root}
                        </span>

                        <div className="t-mono-sm tabular-nums dd-session-meta">
                          <span>
                            {formatRemaining(sess.expires_at, nowMs, t)}
                          </span>
                          <span>
                            · {sess.active_procs} {t.procUnit}
                          </span>
                          {sess.connection_state === "CONNECTED" && (
                            <span className="dd-text-online">
                              · {t.connectedTag}
                            </span>
                          )}
                        </div>

                        {sess.git_staging && (
                          <div className="dd-session-mcps">
                            <span
                              title={`${sess.staging_branch || "git-stage"} → ${sess.original_workspace_root || sess.workspace_root}`}
                              className="dd-session-mcp-chip is-ok t-mono-sm"
                            >
                              {t.gitStageBadge}
                            </span>
                            <button
                              type="button"
                              className="dd-btn-copy-url t-mono-sm"
                              onClick={(e) => {
                                e.stopPropagation();
                                setUiError("");
                                void sendCommand("session.staging_apply", {
                                  session_id: sess.id,
                                }).catch((err: Error) =>
                                  setUiError(err.message)
                                );
                              }}
                            >
                              {t.gitStageApply}
                            </button>
                            <button
                              type="button"
                              className="dd-btn-copy-url t-mono-sm"
                              onClick={(e) => {
                                e.stopPropagation();
                                setUiError("");
                                void sendCommand("session.staging_discard", {
                                  session_id: sess.id,
                                }).catch((err: Error) =>
                                  setUiError(err.message)
                                );
                              }}
                            >
                              {t.gitStageDiscard}
                            </button>
                          </div>
                        )}

                        {sess.upstreams && sess.upstreams.length > 0 && (
                          <div className="dd-session-mcps">
                            {sess.upstreams.map((up) => (
                              <span
                                key={up.id}
                                title={up.error || `${up.alias} (${up.transport})`}
                                className={`dd-session-mcp-chip t-mono-sm ${
                                  up.status === "CONNECTED"
                                    ? "is-ok"
                                    : up.status === "DRIFT_BLOCKED"
                                    ? "is-warn"
                                    : "is-err"
                                }`}
                              >
                                {up.alias} · {up.transport}
                                {up.status !== "CONNECTED" ? ` (${up.status})` : ""}
                              </span>
                            ))}
                          </div>
                        )}
                      </div>

                      <div className="dd-session-actions">
                        <button
                          type="button"
                          aria-label={t.closeSessionAria(sess.label)}
                          className="dd-btn-close-session t-label-sm"
                          onClick={(e) => {
                            e.stopPropagation();
                            void sendCommand("session.kill", {
                              session_id: sess.id,
                            });
                          }}
                        >
                          {t.closeSession}
                        </button>

                        {sess.mcp_url && (
                          <button
                            type="button"
                            className="dd-btn-copy-url t-mono-sm"
                            title={sess.mcp_url}
                            onClick={(e) => {
                              e.stopPropagation();
                              copySessionUrl(sess);
                            }}
                          >
                            {copiedId === sess.id ? t.copiedUrl : t.copyUrl}
                          </button>
                        )}
                      </div>
                    </li>
                  );
                })
              )}
            </ul>
          </div>

          <footer className="dd-sidebar-footer">
            <button
              type="button"
              className="dd-btn dd-btn-primary dd-btn-new-session t-label-lg"
              onClick={() => {
                setUiError("");
                setModalError("");
                setTtlError("");
                setShowNew(true);
              }}
            >
              <span className="ms-icon" aria-hidden="true">
                add
              </span>
              <span>{t.newSession}</span>
            </button>
          </footer>
        </aside>

        {/* CENTRO: PIN DRIFTS + FILA DE APROVAÇÃO + STREAM CRONOLÓGICO */}
        <main className="dd-main">
          {visibleDrifts.length > 0 && (
            <section
              aria-labelledby="pin-drift-heading"
              className="dd-section"
            >
              <div className="dd-section-header">
                <div className="dd-section-title-group">
                  <h2 id="pin-drift-heading" className="t-headline-md dd-text-danger">
                    {t.pinDriftHeading}
                  </h2>
                  <span
                    role="status"
                    className="dd-count-badge is-err t-mono-sm tabular-nums"
                  >
                    {visibleDrifts.length}
                  </span>
                </div>
                <span className="t-mono-sm dd-section-hint">
                  {t.pinDriftHint}
                </span>
              </div>

              <div className="dd-approval-list">
                {visibleDrifts.map((drift) => {
                  const key = `${drift.session_id}:${drift.upstream_id}:${drift.tool_name}`;
                  return (
                    <article key={key} className="dd-drift-card">
                      <header className="dd-approval-head">
                        <div className="dd-approval-head-left">
                          <span className="dd-kind-tag is-outside t-label-sm">
                            {t.kindMcpTool(drift.upstream_alias)}
                          </span>
                          <code className="t-mono-md dd-text-on-surface">
                            {drift.exposed_name}
                          </code>
                        </div>
                        <span className="t-mono-sm dd-text-muted">
                          {drift.pinned_sha256.slice(0, 10)} →{" "}
                          {drift.live_sha256.slice(0, 10)}
                        </span>
                      </header>
                      <p className="t-body-sm dd-connect-desc">
                        {t.pinDriftDesc(drift.exposed_name, drift.upstream_alias)}
                      </p>
                      <div className="dd-code-panel is-diff">
                        {renderDiffLines(drift.diff)}
                      </div>
                      <footer className="dd-approval-footer">
                        <button
                          type="button"
                          className="dd-btn dd-btn-primary t-label-lg"
                          disabled={reapprovingKey === key}
                          onClick={() => void reapprovePinDrift(drift)}
                        >
                          {reapprovingKey === key
                            ? t.reapprovingPinBtn
                            : t.reapprovePinBtn}
                        </button>
                      </footer>
                    </article>
                  );
                })}
              </div>
            </section>
          )}

          {/* SEÇÃO 1: FILA DE APROVAÇÃO */}
          <section
            aria-labelledby="approval-queue-heading"
            className="dd-section"
          >
            <div className="dd-section-header">
              <div className="dd-section-title-group">
                <h1 id="approval-queue-heading" className="t-headline-md">
                  {t.approvalQueue}
                </h1>
                <span
                  role="status"
                  className="dd-count-badge t-mono-sm tabular-nums"
                >
                  {s.approvals.length}
                </span>
              </div>
              <span className="t-mono-sm dd-section-hint">
                {t.approvalBlockedHint}
              </span>
            </div>

            {s.approvals.length === 0 ? (
              <div className="dd-empty-box t-body-md">{t.approvalEmpty}</div>
            ) : (
              <div className="dd-approval-list">
                {s.approvals.map((appr) => {
                  const sess = s.sessions[appr.session_id];
                  const sessName = sess?.label ?? appr.session_id;
                  const lvCode = sess ? levelCode(sess.freedom_level) : "L1";
                  const kind = approvalKindMeta(appr, t);

                  return (
                    <article key={appr.id} className="dd-approval-card">
                      <header className="dd-approval-head">
                        <div className="dd-approval-head-left">
                          <span
                            className={`dd-kind-tag t-label-sm ${
                              kind.isDiff ? "is-diff" : kind.isMcp ? "is-mcp" : ""
                            }`}
                          >
                            {kind.label}
                          </span>
                          {appr.upstream_alias && (
                            <>
                              <span className="dd-kind-tag is-diff t-label-sm">
                                {appr.upstream_transport === "http"
                                  ? t.mcpOriginHttpTag
                                  : t.mcpOriginStdioTag}
                              </span>
                              <span className="dd-kind-tag is-outside t-label-sm">
                                {t.mcpIrreversibleTag}
                              </span>
                            </>
                          )}
                          {appr.outside_workspace && (
                            <span className="dd-kind-tag is-outside t-label-sm">
                              {t.outsideWorkspace}
                            </span>
                          )}
                          <span className="t-mono-sm dd-text-muted">
                            {t.sessionPrefix} {sessName}
                          </span>
                          <span className="t-mono-sm dd-text-subtle">
                            {appr.upstream_alias
                              ? appr.tool
                              : appr.cwd || appr.path}
                          </span>
                        </div>

                        <span className="t-mono-sm tabular-nums dd-text-muted">
                          {lvCode} · {formatClock(appr.created_at)}
                        </span>
                      </header>

                      {appr.upstream_alias && (
                        <div role="note" className="dd-warn-box">
                          <span className="ms-icon" aria-hidden="true">
                            warning
                          </span>
                          <span className="t-body-sm">
                            {appr.upstream_transport === "stdio"
                              ? t.mcpStdioNoSandboxWarning
                              : t.mcpIrreversibleWarning}
                          </span>
                        </div>
                      )}

                      <div
                        className={`dd-code-panel ${
                          appr.diff ? "is-diff" : ""
                        }`}
                      >
                        {appr.command ? (
                          <code className="dd-code-line t-mono-md">
                            $ {appr.command}
                          </code>
                        ) : appr.diff ? (
                          renderDiffLines(appr.diff)
                        ) : appr.arguments ? (
                          <code className="dd-code-line t-mono-sm">
                            {appr.arguments}
                          </code>
                        ) : (
                          <code className="dd-code-line t-mono-md">
                            {appr.summary}
                          </code>
                        )}
                      </div>

                      <footer className="dd-approval-footer">
                        <button
                          type="button"
                          className="dd-btn dd-btn-danger-subtle t-label-lg"
                          onClick={() =>
                            void decideApproval(appr.id, "deny")
                          }
                        >
                          {t.deny}
                        </button>

                        {appr.suggested_pattern && (
                          <button
                            type="button"
                            className="dd-btn dd-btn-high dd-btn-radius-md t-label-lg"
                            title={t.allowPatternTitle(appr.suggested_pattern)}
                            onClick={() =>
                              void decideApproval(
                                appr.id,
                                "allow_pattern",
                                appr.suggested_pattern
                              )
                            }
                          >
                            {t.allowPattern}
                          </button>
                        )}

                        <button
                          type="button"
                          className="dd-btn dd-btn-primary t-label-lg"
                          onClick={() =>
                            void decideApproval(appr.id, "allow_once")
                          }
                        >
                          {t.allowOnce}
                        </button>
                      </footer>
                    </article>
                  );
                })}
              </div>
            )}
          </section>

          {/* SEÇÃO 2: STREAM CRONOLÓGICO */}
          <section aria-labelledby="stream-heading" className="dd-section">
            <div className="dd-section-header">
              <h2 id="stream-heading" className="t-headline-md">
                {t.streamHeading}
              </h2>
              <span className="t-mono-sm dd-section-hint">{t.streamHint}</span>
            </div>

            {visibleStream.length === 0 ? (
              <div className="dd-empty-box t-body-md">{t.streamEmpty}</div>
            ) : (
              <ul className="dd-stream-list">
                {visibleStream.map((entry) => {
                  const sess = entry.session_id
                    ? s.sessions[entry.session_id]
                    : undefined;
                  const badgeCode =
                    entry.kind === "security_alert"
                      ? "SEC"
                      : entry.kind === "undo"
                      ? "UNDO"
                      : entry.upstream_alias
                      ? "MCP"
                      : sess
                      ? levelCode(sess.freedom_level)
                      : "SYS";
                  const badgeStateCls =
                    entry.status === "denied" || entry.status === "error"
                      ? "is-err"
                      : entry.status === "running"
                      ? "is-warn"
                      : badgeCode === "L0" || badgeCode === "L1"
                      ? "is-muted"
                      : "";
                  const hasDrawer = Boolean(
                    entry.diff || entry.stdout || entry.stderr || entry.cwd
                  );
                  const isOpen = Boolean(expandedEntries[entry.id]);

                  return (
                    <li key={entry.id} className="dd-stream-item">
                      <div
                        className={`dd-stream-row ${
                          hasDrawer ? "is-expandable" : ""
                        }`}
                        onClick={() => hasDrawer && toggleEntry(entry.id)}
                      >
                        <div className="dd-stream-left">
                          <div className="dd-stream-top">
                            <span
                              className={`dd-mini-badge t-mono-sm ${badgeStateCls}`}
                            >
                              {badgeCode}
                            </span>
                            {entry.upstream_alias && (
                              <span className="dd-origin-pill t-mono-sm">
                                {t.streamMcpOriginBadge(
                                  entry.upstream_alias,
                                  entry.upstream_transport || "mcp"
                                )}
                              </span>
                            )}
                            <span className="t-body-md dd-stream-title">
                              {streamHeadline(entry, t)}
                            </span>
                            <span className="t-mono-sm dd-stream-sess">
                              {sess?.label ?? entry.session_id ?? "gateway"}
                            </span>
                          </div>

                          <code className="t-mono-sm dd-stream-detail">
                            {streamDetailLine(entry)}
                          </code>
                        </div>

                        <div className="dd-stream-right">
                          {entry.reversible &&
                            !entry.reverted &&
                            entry.session_id && (
                              <button
                                type="button"
                                className="dd-btn-revert t-label-sm"
                                onClick={(e) => {
                                  e.stopPropagation();
                                  void sendCommand("undo.revert", {
                                    session_id: entry.session_id,
                                    entry_id: entry.id,
                                  });
                                }}
                              >
                                {t.revert}
                              </button>
                            )}
                          {entry.reverted && (
                            <span className="t-mono-sm dd-text-subtle">
                              {t.reverted}
                            </span>
                          )}
                          <span className="t-mono-sm tabular-nums dd-text-subtle">
                            {formatClock(entry.ts)}
                          </span>
                        </div>
                      </div>

                      {hasDrawer && isOpen && (
                        <div className="dd-stream-drawer">
                          {entry.cwd && (
                            <div className="t-mono-sm dd-text-subtle">
                              cwd: {entry.cwd}
                            </div>
                          )}
                          {entry.diff && (
                            <div className="dd-code-panel is-diff">
                              {renderDiffLines(entry.diff)}
                            </div>
                          )}
                          {entry.stdout && (
                            <div className="dd-code-panel">
                              <code className="dd-code-line t-mono-sm">
                                {entry.stdout}
                              </code>
                            </div>
                          )}
                          {entry.stderr && (
                            <div className="dd-code-panel dd-stderr-panel">
                              <code className="dd-code-line t-mono-sm">
                                {entry.stderr}
                              </code>
                            </div>
                          )}
                        </div>
                      )}
                    </li>
                  );
                })}
              </ul>
            )}
          </section>
        </main>
      </div>
      )}

      {/* TELA 3: MODAL NOVA SESSÃO (Stitch deskdoor_modal_nova_sess_o) */}
      {showNew && (
        <div
          className="dd-modal-backdrop"
          onMouseDown={(e) => {
            if (e.target === e.currentTarget) closeNewModal();
          }}
        >
          <section
            role="dialog"
            aria-modal="true"
            aria-labelledby="modal-title"
            className="dd-modal-card"
          >
            <header className="dd-modal-header">
              <h1 id="modal-title" className="t-headline-md">
                {t.modalTitle}
              </h1>
              <span className="t-mono-sm uppercase dd-text-subtle">
                {t.modalSubtitle}
              </span>
            </header>

            <form
              id="new-session-form"
              className="dd-modal-form"
              noValidate
              onSubmit={(e) => void createSession(e)}
            >
              <div className="dd-field">
                <label
                  htmlFor="session-name"
                  className="t-label-sm uppercase tracking-wider"
                >
                  {t.sessionNameLabel}
                </label>
                <input
                  id="session-name"
                  type="text"
                  placeholder={t.sessionNamePlaceholder}
                  className="dd-input t-body-md"
                  value={label}
                  onChange={(e) => setLabel(e.target.value)}
                />
              </div>

              <div className="dd-field">
                <label
                  htmlFor="session-folder"
                  className="t-label-sm uppercase tracking-wider"
                >
                  {t.workspaceLabel}
                </label>
                <div className="dd-input-row">
                  <input
                    id="session-folder"
                    type="text"
                    placeholder={t.workspacePlaceholder}
                    className="dd-input t-mono-md"
                    value={workspace}
                    onChange={(e) => setWorkspace(e.target.value)}
                  />
                  <button
                    type="button"
                    className="dd-btn dd-btn-high t-label-lg dd-btn-shrink0"
                    onClick={() => void pickWorkspace()}
                  >
                    <span className="ms-icon" aria-hidden="true">
                      folder_open
                    </span>
                    <span>{t.pickFolderBtn}</span>
                  </button>
                </div>
              </div>

              <fieldset className="dd-fieldset">
                <legend className="t-label-sm uppercase tracking-wider dd-fieldset-legend">
                  {t.freedomLevelLegend}
                </legend>

                <div className="dd-levels-grid">
                  {LEVELS.map((opt) => {
                    const isSelected = level === opt.value;
                    return (
                      <button
                        key={opt.value}
                        type="button"
                        className={`dd-level-card ${
                          isSelected ? "is-selected" : ""
                        }`}
                        onClick={() => selectModalLevel(opt.value)}
                      >
                        <div className="dd-row-between dd-full-width">
                          <span className="t-mono-md dd-text-on-surface">
                            {opt.short}
                          </span>
                          <span
                            className={`t-mono-sm ${
                              isSelected
                                ? "dd-text-on-surface"
                                : "dd-text-subtle"
                            }`}
                          >
                            {isSelected ? "[x]" : "[ ]"}
                          </span>
                        </div>
                        <span className="t-body-sm dd-text-muted">
                          {t.levelDesc[opt.value]}
                        </span>
                      </button>
                    );
                  })}
                </div>

                {level === "L3_UNCHAINED" && (
                  <div role="alert" className="dd-l3-alert">
                    <span className="ms-icon" aria-hidden="true">
                      warning
                    </span>
                    <span className="t-body-sm">{t.l3Warning}</span>
                  </div>
                )}
              </fieldset>

              <div className="dd-modal-bottom-grid">
                <div className="dd-field">
                  <label
                    htmlFor="session-ttl"
                    className="t-label-sm uppercase tracking-wider"
                  >
                    {t.ttlLabel}
                  </label>
                  <div className="dd-ttl-row">
                    <input
                      id="session-ttl"
                      type="text"
                      inputMode="numeric"
                      aria-invalid={Boolean(ttlError)}
                      aria-describedby={
                        ttlError ? "session-ttl-error" : "session-ttl-hint"
                      }
                      className={`dd-input dd-ttl-input t-mono-md tabular-nums ${
                        ttlError ? "is-invalid" : ""
                      }`}
                      value={ttlInput}
                      onChange={(e) => {
                        setTtlInput(e.target.value);
                        if (ttlError) setTtlError("");
                      }}
                    />
                    <span
                      id="session-ttl-hint"
                      className="t-mono-sm dd-text-muted"
                    >
                      {t.ttlHint}
                    </span>
                  </div>
                  {ttlInput.trim() === "0" && (
                    <div role="alert" className="dd-l3-alert">
                      <span className="t-body-sm">{t.ttlInfiniteWarning}</span>
                    </div>
                  )}
                </div>

                <div className="dd-field dd-field-center">
                  <label htmlFor="protected-paths-lock" className="dd-lock-box">
                    <div className="dd-lock-text">
                      <span className="t-label-sm">
                        {t.protectedPathsTitle}
                      </span>
                      <span className="t-mono-sm dd-text-subtle">
                        {t.protectedPathsList}
                      </span>
                    </div>
                    <input
                      id="protected-paths-lock"
                      type="checkbox"
                      className="dd-checkbox"
                      checked={protectedLocked}
                      onChange={(e) => setProtectedLocked(e.target.checked)}
                    />
                  </label>
                </div>
              </div>

              <label htmlFor="git-staging-lock" className="dd-lock-box">
                <div className="dd-lock-text">
                  <span className="t-label-sm">{t.gitStagingTitle}</span>
                  <span className="t-mono-sm dd-text-subtle">
                    {t.gitStagingHint}
                  </span>
                </div>
                <input
                  id="git-staging-lock"
                  type="checkbox"
                  className="dd-checkbox"
                  checked={gitStaging}
                  onChange={(e) => setGitStaging(e.target.checked)}
                />
              </label>

              <label htmlFor="compact-tools-lock" className="dd-lock-box">
                <div className="dd-lock-text">
                  <span className="t-label-sm">{t.compactToolsTitle}</span>
                  <span className="t-mono-sm dd-text-subtle">
                    {t.compactToolsHint}
                  </span>
                </div>
                <input
                  id="compact-tools-lock"
                  type="checkbox"
                  className="dd-checkbox"
                  checked={compactTools}
                  onChange={(e) => setCompactTools(e.target.checked)}
                />
              </label>

              <label htmlFor="multi-ai-lock" className="dd-lock-box">
                <div className="dd-lock-text">
                  <span className="t-label-sm">{t.multiAiTitle}</span>
                  <span className="t-mono-sm dd-text-subtle">
                    {t.multiAiHint}
                  </span>
                </div>
                <input
                  id="multi-ai-lock"
                  type="checkbox"
                  className="dd-checkbox"
                  checked={multiAi}
                  onChange={(e) => setMultiAi(e.target.checked)}
                />
              </label>

              <fieldset className="dd-fieldset dd-modal-mcps">
                <div className="dd-row-between">
                  <legend className="t-label-sm uppercase tracking-wider dd-fieldset-legend">
                    {t.modalMcpsLegend}
                  </legend>
                  <span className="t-mono-sm dd-text-subtle">
                    {t.modalMcpsLockedHint}
                  </span>
                </div>

                {s.upstreams.length === 0 ? (
                  <div className="dd-modal-mcp-empty t-body-sm dd-text-subtle">
                    {t.modalMcpsEmpty}
                  </div>
                ) : (
                  <div className="dd-modal-mcp-list">
                    {s.upstreams.map((up) => {
                      const blockedUac = up.transport === "stdio" && s.isElevated;
                      const checked = selectedUpstreamIds.includes(up.id);
                      return (
                        <label
                          key={up.id}
                          className={`dd-lock-box ${
                            blockedUac ? "is-disabled" : ""
                          }`}
                        >
                          <div className="dd-lock-text">
                            <div className="dd-stream-top">
                              <code className="t-mono-sm dd-text-on-surface">
                                {up.alias}__
                              </code>
                              <span className="dd-mini-badge t-mono-sm">
                                {up.transport.toUpperCase()}
                              </span>
                              <span className="t-mono-sm dd-text-subtle">
                                {t.mcpsEnabledCount(
                                  up.enabled_count,
                                  up.total_count
                                )}
                              </span>
                            </div>
                            {blockedUac && (
                              <span className="t-body-sm dd-text-danger">
                                {t.modalMcpStdioBlockedUac}
                              </span>
                            )}
                          </div>
                          <input
                            type="checkbox"
                            className="dd-checkbox"
                            disabled={blockedUac}
                            checked={checked}
                            onChange={(e) => {
                              const on = e.target.checked;
                              setSelectedUpstreamIds((prev) =>
                                on
                                  ? [...prev, up.id]
                                  : prev.filter((x) => x !== up.id)
                              );
                            }}
                          />
                        </label>
                      );
                    })}
                  </div>
                )}

                {selectedHasRemoteMCP && (
                  <div className="dd-remote-policy-box">
                    <div role="note" className="dd-warn-box">
                      <span className="ms-icon" aria-hidden="true">
                        warning
                      </span>
                      <span className="t-body-sm">
                        {t.modalRemoteMcpNotice}
                      </span>
                    </div>
                    <label
                      htmlFor="allow-auto-remote-mcp"
                      className="dd-lock-box"
                    >
                      <div className="dd-lock-text">
                        <span className="t-label-sm">
                          {t.modalAllowAutoRemoteLabel}
                        </span>
                        <span className="t-body-sm dd-text-subtle">
                          {t.modalAllowAutoRemoteHint}
                        </span>
                      </div>
                      <input
                        id="allow-auto-remote-mcp"
                        type="checkbox"
                        className="dd-checkbox"
                        checked={allowAutoWithRemoteMCP}
                        onChange={(e) =>
                          setAllowAutoWithRemoteMCP(e.target.checked)
                        }
                      />
                    </label>
                  </div>
                )}
              </fieldset>

              {ttlError && (
                <div id="session-ttl-error" role="alert" className="dd-l3-alert">
                  <span className="ms-icon" aria-hidden="true">
                    warning
                  </span>
                  <span className="t-body-sm">{ttlError}</span>
                </div>
              )}

              {modalErrorDisplay && (
                <div role="alert" className="dd-l3-alert dd-modal-err-row">
                  <div className="dd-node-confirm-msg">
                    <span className="ms-icon" aria-hidden="true">
                      warning
                    </span>
                    <span className="t-body-sm">{modalErrorDisplay}</span>
                  </div>
                  {isStaleNodeError && (
                    <button
                      type="button"
                      className="dd-btn dd-btn-danger-solid dd-btn-shrink0 t-label-sm"
                      onClick={openResetNodeFlow}
                    >
                      {t.staleNodeActionBtn}
                    </button>
                  )}
                </div>
              )}
            </form>

            <footer className="dd-modal-footer">
              <button
                type="button"
                className="dd-btn t-label-lg"
                onClick={closeNewModal}
              >
                {t.cancel}
              </button>
              <button
                type="submit"
                form="new-session-form"
                disabled={creating || !workspace.trim()}
                className="dd-btn dd-btn-primary t-label-lg"
              >
                {creating ? t.creatingSession : t.createSession}
              </button>
            </footer>
          </section>
        </div>
      )}
    </div>
  );
}
