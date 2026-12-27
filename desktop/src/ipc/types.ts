export const PROTOCOL_VERSION = 1;

export type FreedomLevel =
  | "L0_READ"
  | "L1_GUARDED"
  | "L2_SCOPED"
  | "L3_UNCHAINED";

export type IngressState = "OFFLINE" | "CONNECTING" | "ONLINE" | "ERROR";
export type ToolName = "fs_list" | "fs_read" | "fs_write" | "shell_exec";
export type ApprovalDecision = "allow_once" | "allow_pattern" | "deny";
export type ApprovalResolution =
  | ApprovalDecision
  | "timeout"
  | "cancelled";
export type SessionConnState = "WAITING" | "CONNECTED";
export type AdminMethod = "uac" | "sudo" | "root";

// --- Comandos (Tauri -> Go stdin) ---

export type CoreCommand =
  | { id: string; type: "core.ping" }
  | { id: string; type: "core.sync" }
  | { id: string; type: "core.shutdown" }
  | { id: string; type: "admin.unlock"; payload?: { password?: string } }
  | { id: string; type: "admin.lock" }
  | { id: string; type: "ingress.auth_start" }
  | { id: string; type: "ingress.auth_key"; payload: { auth_key: string } }
  | { id: string; type: "ingress.cut" }
  | {
      id: string;
      type: "session.create";
      payload: {
        label: string;
        workspace_root: string;
        freedom_level: FreedomLevel;
        ttl_minutes: number;
        protected_paths_locked: boolean;
        admin_mode: boolean;
      };
    }
  | {
      id: string;
      type: "session.update";
      payload: {
        session_id: string;
        freedom_level?: FreedomLevel;
        protected_paths_locked?: boolean;
        admin_mode?: boolean;
        extend_ttl_minutes?: number;
        confirm_unchained?: boolean;
      };
    }
  | { id: string; type: "session.kill"; payload: { session_id: string } }
  | {
      id: string;
      type: "approval.decide";
      payload: {
        approval_id: string;
        decision: ApprovalDecision;
        pattern?: string;
      };
    }
  | {
      id: string;
      type: "undo.revert";
      payload: { session_id: string; entry_id: string };
    }
  | { id: string; type: "panic.stop_all" };

// --- Payloads de Eventos (Go stdout -> Tauri) ---

export interface ClientInfo {
  remote_addr: string;
  user_agent?: string;
}

export interface SessionView {
  id: string;
  label: string;
  mcp_url: string;
  workspace_root: string;
  freedom_level: FreedomLevel;
  protected_paths_locked: boolean;
  admin_mode: boolean;
  created_at: string;
  expires_at: string; // "" = sem limite (∞)
  connection_state: SessionConnState;
  client?: ClientInfo;
  rejected_requests: number;
  active_procs: number;
  session_allowlist: string[];
}

export interface ApprovalRequest {
  id: string;
  session_id: string;
  tool: ToolName;
  summary: string;
  cwd?: string;
  command?: string;
  path?: string;
  diff?: string;
  outside_workspace: boolean;
  suggested_pattern?: string;
  created_at: string;
  expires_at: string;
}

export interface StreamEntry {
  id: string;
  session_id?: string;
  kind: "tool" | "security_alert" | "undo" | "system";
  status: "running" | "ok" | "denied" | "error";
  tool?: ToolName;
  summary: string;
  cwd?: string;
  command?: string;
  path?: string;
  diff?: string;
  stdout?: string;
  stderr?: string;
  exit_code?: number;
  duration_ms?: number;
  truncated?: boolean;
  reversible?: boolean;
  reverted?: boolean;
}

export type CoreEvent =
  | {
      type: "cmd.result";
      ts: string;
      payload: {
        reply_to: string;
        ok: boolean;
        data?: unknown;
        error?: string;
      };
    }
  | {
      type: "core.ready";
      ts: string;
      payload: {
        protocol_version: number;
        os: "linux" | "windows";
        arch: string;
        default_shell: string;
        tsnet_authenticated: boolean;
        tsnet_hostname?: string;
        is_elevated: boolean;
        admin_ready: boolean;
        admin_method: AdminMethod;
      };
    }
  | {
      type: "admin.status";
      ts: string;
      payload: {
        is_elevated: boolean;
        admin_ready: boolean;
        method: AdminMethod;
        passwordless?: boolean;
      };
    }
  | {
      type: "ingress.status";
      ts: string;
      payload: {
        status: IngressState;
        public_url?: string;
        auth_url?: string;
        error_code?: string;
        error_message?: string;
      };
    }
  | { type: "session.upsert"; ts: string; payload: SessionView }
  | {
      type: "session.removed";
      ts: string;
      payload: { session_id: string; reason: "killed" | "expired" | "panic" };
    }
  | { type: "approval.requested"; ts: string; payload: ApprovalRequest }
  | {
      type: "approval.resolved";
      ts: string;
      payload: {
        id: string;
        session_id: string;
        resolution: ApprovalResolution;
      };
    }
  | { type: "stream.entry"; ts: string; payload: StreamEntry };

