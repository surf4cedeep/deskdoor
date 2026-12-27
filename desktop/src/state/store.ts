import { useEffect, useState } from "react";
import { initCoreBridge, onCoreEvent } from "../ipc/bridge";
import type {
  AdminMethod,
  ApprovalRequest,
  CoreEvent,
  IngressState,
  SessionView,
  StreamEntry,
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
  ingressError: string;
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
  ingressError: "",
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
        authURL: ev.payload.auth_url ?? "",
        ingressError: ev.payload.error_message ?? "",
      };

    case "session.upsert":
      return {
        ...prev,
        sessions: { ...prev.sessions, [ev.payload.id]: ev.payload },
      };

    case "session.removed": {
      const next = { ...prev.sessions };
      delete next[ev.payload.session_id];
      return {
        ...prev,
        sessions: next,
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
        nextStream[idx] = ev.payload;
      } else {
        nextStream.unshift(ev.payload);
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

