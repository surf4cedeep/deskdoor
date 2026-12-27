export const PROTOCOL_VERSION = 1;

export type FreedomLevel =
  | "L0_READ"
  | "L1_GUARDED"
  | "L2_SCOPED"
  | "L3_UNCHAINED";

export type IngressState = "OFFLINE" | "CONNECTING" | "ONLINE" | "ERROR";
export type NativeToolName = "fs_list" | "fs_read" | "fs_write" | "shell_exec";
export type ToolName = NativeToolName | (string & {});
export type ApprovalDecision = "allow_once" | "allow_pattern" | "deny";
export type ApprovalResolution =
  | ApprovalDecision
  | "timeout"
  | "cancelled";
export type SessionConnState = "WAITING" | "CONNECTED";
export type AdminMethod = "uac" | "sudo" | "root";
export type UpstreamTransport = "stdio" | "http";

// --- Tipos de MCPs Agregados ---

export interface StdioConfig {
  command: string;
  args?: string[];
  cwd?: string;
  env?: Record<string, string>;
  secret_env_keys?: string[]; // apenas nomes; valores só no cofre do SO
}

export interface HTTPAuthConfig {
  enabled: boolean;
  header?: string;
  prefix?: string;
}

export interface HTTPConfig {
  url: string;
  auth: HTTPAuthConfig;
}

export interface ToolPinView {
  name: string;
  exposed_name: string;
  description: string;
  input_schema: unknown;
  sha256: string;
  enabled: boolean;
  require_approval: boolean;
  pinned_at: string;
}

export interface UpstreamView {
  id: string;
  alias: string;
  display_name?: string;
  transport: UpstreamTransport;
  stdio?: StdioConfig;
  http?: HTTPConfig;
  has_auth_secret: boolean;
  tools: ToolPinView[];
  enabled_count: number;
  total_count: number;
  created_at: string;
  updated_at: string;
}

export interface DiscoveredTool {
  name: string;
  exposed_name: string;
  description: string;
  input_schema: unknown;
  sha256: string;
  enabled: boolean;
  require_approval: boolean;
  changed?: boolean;
  diff?: string;
}

export interface InspectUpstreamResult {
  server_info: {
    name?: string;
    version?: string;
  };
  tools: DiscoveredTool[];
}

export interface SessionUpstreamStatus {
  id: string;
  alias: string;
  transport: UpstreamTransport;
  status: "CONNECTED" | "DEGRADED" | "DRIFT_BLOCKED" | "BLOCKED_UAC";
  enabled_tools: number;
  drift_count?: number;
  error?: string;
}

export interface PinDriftPayload {
  session_id?: string;
  upstream_id: string;
  upstream_alias: string;
  tool_name: string;
  exposed_name: string;
  pinned_sha256: string;
  live_sha256: string;
  diff: string;
  live_description: string;
  live_input_schema: unknown;
}

export interface UpstreamsUpdatedPayload {
  upstreams: UpstreamView[];
  vault_backend: string;
  vault_available: boolean;
  vault_error?: string;
}

// --- Comandos (Tauri -> Go stdin) ---

export type CoreCommand =
  | { id: string; type: "core.ping" }
  | { id: string; type: "core.sync" }
  | { id: string; type: "core.shutdown" }
  | { id: string; type: "update.check" }
  | { id: string; type: "update.download"; payload: { approved: boolean } }
  | { id: string; type: "admin.unlock"; payload?: { password?: string } }
  | { id: string; type: "admin.lock" }
  | { id: string; type: "ingress.auth_start" }
  | { id: string; type: "ingress.auth_key"; payload: { auth_key: string } }
  | { id: string; type: "ingress.cut" }
  | { id: string; type: "ingress.set_relay"; payload: { url: string } }
  | { id: string; type: "ingress.set_tsnet" }
  | { id: string; type: "ingress.reset_node"; payload: { confirm: boolean } }
  | { id: string; type: "upstream.list" }
  | { id: string; type: "upstream.inspect"; payload: unknown }
  | { id: string; type: "upstream.save"; payload: unknown }
  | { id: string; type: "upstream.delete"; payload: { id: string } }
  | {
      id: string;
      type: "upstream.reapprove_pin";
      payload: {
        session_id: string;
        upstream_id: string;
        tool_name: string;
        expected_sha256: string;
      };
    }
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
        upstream_ids?: string[];
        allow_auto_with_remote_mcp?: boolean;
        git_staging?: boolean;
        compact_tools?: boolean;
        multi_ai?: boolean;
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
  | { id: string; type: "session.staging_diff"; payload: { session_id: string } }
  | { id: string; type: "session.staging_apply"; payload: { session_id: string } }
  | { id: string; type: "session.staging_discard"; payload: { session_id: string } }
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
  upstream_ids?: string[];
  has_remote_mcp?: boolean;
  allow_auto_with_remote_mcp?: boolean;
  git_staging?: boolean;
  compact_tools?: boolean;
  multi_ai?: boolean;
  original_workspace_root?: string;
  staging_branch?: string;
  upstreams?: SessionUpstreamStatus[];
  pin_drifts?: PinDriftPayload[];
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
  upstream_alias?: string;
  upstream_transport?: UpstreamTransport;
  upstream_tool?: string;
  arguments?: string;
  irreversible?: boolean;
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
  upstream_alias?: string;
  upstream_transport?: UpstreamTransport;
  upstream_tool?: string;
  ts?: string;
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
  | {
      type: "upstreams.updated";
      ts: string;
      payload: UpstreamsUpdatedPayload;
    }
  | {
      type: "upstream.pin_drift";
      ts: string;
      payload: PinDriftPayload;
    }
  | { type: "session.upsert"; ts: string; payload: SessionView }
  | {
      type: "session.removed";
      ts: string;
      payload: {
        session_id: string;
        reason: "killed" | "expired" | "panic" | "node_reset";
      };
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
