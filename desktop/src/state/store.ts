import { useEffect, useState } from "react";
import { initCoreBridge, onCoreEvent } from "../ipc/bridge";
import type {
  AdminMethod,
  ApprovalRequest,
  CoreEvent,
  IngressState,
  PinDriftPayload,
  SessionView,
  StreamEntry,
  UpstreamView,
} from "../ipc/types";

export interface DeskDoorState {
  ready: boolean;
  os: "linux" | "windows";
  defaultShell: string;
  tsnetAuthenticated: boolean;
  tsnetHostname: string;
  isElevated: boolean;
  adminReady: boolean;
  adminMethod: AdminMethod;
  adminPasswordless: boolean;
  ingressStatus: IngressState;
  publicURL: string;
  authURL: string;
  ingressErrorCode: string;
  ingressError: string;
  upstreams: UpstreamView[];
  vaultBackend: string;
  vaultAvailable: boolean;
  vaultError: string;
  pinDrifts: PinDriftPayload[];
  sessions: Record<string, SessionView>;
  approvals: ApprovalRequest[];
  stream: StreamEntry[];
}

const initialState: DeskDoorState = {
  ready: false,
  os: "linux",
  defaultShell: "",
  tsnetAuthenticated: false,
  tsnetHostname: "",
  isElevated: false,
  adminReady: false,
  adminMethod: "sudo",
  adminPasswordless: false,
  ingressStatus: "OFFLINE",
  publicURL: "",
  authURL: "",
  ingressErrorCode: "",
  ingressError: "",
  upstreams: [],
  vaultBackend: "",
  vaultAvailable: true,
  vaultError: "",
  pinDrifts: [],
  sessions: {},
  approvals: [],
  stream: [],
};

export function useDeskDoorStore(): DeskDoorState {
  const [state, setState] = useState<DeskDoorState>(initialState);

  useEffect(() => {
    let unlisten: (() => void) | undefined;

    const unsub = onCoreEvent((ev: CoreEvent) => {
      setState((prev) => applyEvent(prev, ev));
    });

    initCoreBridge().then((fn) => {
      unlisten = fn;
    });

    return () => {
      unsub();
      unlisten?.();
    };
  }, []);

  return state;
}

function collectDrifts(sessions: Record<string, SessionView>): PinDriftPayload[] {
  const map = new Map<string, PinDriftPayload>();
  for (const sess of Object.values(sessions)) {
    for (const d of sess.pin_drifts ?? []) {
      const key = `${d.session_id || sess.id}:${d.upstream_id}:${d.tool_name}`;
      map.set(key, { ...d, session_id: d.session_id || sess.id });
    }
  }
  return Array.from(map.values());
}

// DD-16: a authURL vira link clicável; só https de host Tailscale
// é mantida (o core já valida — aqui é defesa em profundidade).
function validTailscaleAuthURL(raw: string): string {
  try {
    const u = new URL(raw);
    const host = u.hostname.toLowerCase();
    if (u.protocol !== "https:" || u.username || u.password) return "";
    if (host !== "tailscale.com" && !host.endsWith(".tailscale.com")) return "";
    if (u.port && u.port !== "443") return "";
    return raw;
  } catch {
    return "";
  }
}

function applyEvent(prev: DeskDoorState, ev: CoreEvent): DeskDoorState {
  switch (ev.type) {
    case "core.ready":
      return {
        ...prev,
        ready: true,
        os: ev.payload.os,
        defaultShell: ev.payload.default_shell,
        tsnetAuthenticated: ev.payload.tsnet_authenticated,
        tsnetHostname: ev.payload.tsnet_hostname ?? "",
        isElevated: ev.payload.is_elevated,
        adminReady: ev.payload.admin_ready,
        adminMethod: ev.payload.admin_method,
      };

    case "admin.status":
      return {
        ...prev,
        isElevated: ev.payload.is_elevated,
        adminReady: ev.payload.admin_ready,
        adminMethod: ev.payload.method,
        adminPasswordless: Boolean(ev.payload.passwordless),
      };

    case "ingress.status":
      return {
        ...prev,
        ingressStatus: ev.payload.status,
        publicURL: ev.payload.public_url ?? "",
        authURL: validTailscaleAuthURL(ev.payload.auth_url ?? ""),
        ingressErrorCode: ev.payload.error_code ?? "",
        ingressError: ev.payload.error_message ?? "",
      };

    case "upstreams.updated":
      return {
        ...prev,
        upstreams: ev.payload.upstreams ?? [],
        vaultBackend: ev.payload.vault_backend ?? "",
        vaultAvailable: ev.payload.vault_available !== false,
        vaultError: ev.payload.vault_error ?? "",
      };

    case "upstream.pin_drift": {
      const key = `${ev.payload.session_id ?? ""}:${ev.payload.upstream_id}:${ev.payload.tool_name}`;
      const filtered = prev.pinDrifts.filter(
        (d) => `${d.session_id ?? ""}:${d.upstream_id}:${d.tool_name}` !== key
      );
      return {
        ...prev,
        pinDrifts: [...filtered, ev.payload],
      };
    }

    case "session.upsert": {
      const nextSessions = { ...prev.sessions, [ev.payload.id]: ev.payload };
      return {
        ...prev,
        sessions: nextSessions,
        pinDrifts: collectDrifts(nextSessions),
      };
    }

    case "session.removed": {
      const next = { ...prev.sessions };
      delete next[ev.payload.session_id];
      return {
        ...prev,
        sessions: next,
        pinDrifts: collectDrifts(next),
        approvals: prev.approvals.filter(
          (a) => a.session_id !== ev.payload.session_id
        ),
      };
    }

    case "approval.requested":
      return { ...prev, approvals: [...prev.approvals, ev.payload] };

    case "approval.resolved":
      return {
        ...prev,
        approvals: prev.approvals.filter((a) => a.id !== ev.payload.id),
      };

    case "stream.entry": {
      const nextStream = [...prev.stream];
      const idx = nextStream.findIndex((e) => e.id === ev.payload.id);
      if (idx >= 0) {
        nextStream[idx] = {
          ...ev.payload,
          ts: nextStream[idx].ts ?? ev.ts,
        };
      } else {
        nextStream.unshift({ ...ev.payload, ts: ev.ts });
      }

      if (ev.payload.kind === "undo" && ev.payload.id.startsWith("undo_")) {
        const origId = ev.payload.id.slice("undo_".length);
        const origIdx = nextStream.findIndex((e) => e.id === origId);
        if (origIdx >= 0) {
          nextStream[origIdx] = {
            ...nextStream[origIdx],
            reverted: true,
            reversible: false,
          };
        }
      }

      if (nextStream.length > 500) nextStream.length = 500;
      return { ...prev, stream: nextStream };
    }

    default:
      return prev;
  }
}
