package ipc

import "encoding/json"

const ProtocolVersion = 1

// --- Enums compartilhados ---

type FreedomLevel string

const (
	FreedomRead      FreedomLevel = "L0_READ"
	FreedomGuarded   FreedomLevel = "L1_GUARDED"
	FreedomScoped    FreedomLevel = "L2_SCOPED"
	FreedomUnchained FreedomLevel = "L3_UNCHAINED"
)

type IngressState string

const (
	IngressOffline    IngressState = "OFFLINE"
	IngressConnecting IngressState = "CONNECTING"
	IngressOnline     IngressState = "ONLINE"
	IngressError      IngressState = "ERROR"
)

type ToolName string

const (
	ToolFSList    ToolName = "fs_list"
	ToolFSRead    ToolName = "fs_read"
	ToolFSWrite   ToolName = "fs_write"
	ToolShellExec ToolName = "shell_exec"
)

type ApprovalDecision string

const (
	DecisionAllowOnce    ApprovalDecision = "allow_once"
	DecisionAllowPattern ApprovalDecision = "allow_pattern"
	DecisionDeny         ApprovalDecision = "deny"
)

type ApprovalResolution string

const (
	ResolutionAllowOnce    ApprovalResolution = "allow_once"
	ResolutionAllowPattern ApprovalResolution = "allow_pattern"
	ResolutionDeny         ApprovalResolution = "deny"
	ResolutionTimeout      ApprovalResolution = "timeout"
	ResolutionCancelled    ApprovalResolution = "cancelled"
)

type SessionConnState string

const (
	ConnWaiting   SessionConnState = "WAITING"
	ConnConnected SessionConnState = "CONNECTED"
)

// --- Envelopes base ---

// Command chega via stdin (Tauri -> Go).
type Command struct {
	ID      string          `json:"id"`
	Type    string          `json:"type"`
	Payload json.RawMessage `json:"payload,omitempty"`
}

// Event sai via stdout (Go -> Tauri).
type Event struct {
	Type    string `json:"type"`
	TS      string `json:"ts"` // RFC3339 UTC
	Payload any    `json:"payload"`
}

// --- Payloads de Comandos (stdin) ---

type IngressAuthKeyPayload struct {
	AuthKey string `json:"auth_key"`
}

type AdminUnlockPayload struct {
	Password string `json:"password,omitempty"` // opcional se NOPASSWD no Linux
}

type SessionCreatePayload struct {
	Label                string       `json:"label"`
	WorkspaceRoot        string       `json:"workspace_root"`
	FreedomLevel         FreedomLevel `json:"freedom_level"`
	TTLMinutes           int          `json:"ttl_minutes"` // 0 = sem limite (até fechar)
	ProtectedPathsLocked bool         `json:"protected_paths_locked"`
	AdminMode            bool         `json:"admin_mode"`
}

type SessionUpdatePayload struct {
	SessionID            string        `json:"session_id"`
	FreedomLevel         *FreedomLevel `json:"freedom_level,omitempty"`
	ProtectedPathsLocked *bool         `json:"protected_paths_locked,omitempty"`
	AdminMode            *bool         `json:"admin_mode,omitempty"`
	ExtendTTLMinutes     *int          `json:"extend_ttl_minutes,omitempty"` // 0 = sem limite
	ConfirmUnchained     bool          `json:"confirm_unchained,omitempty"`
}

type SessionKillPayload struct {
	SessionID string `json:"session_id"`
}

type ApprovalDecidePayload struct {
	ApprovalID string           `json:"approval_id"`
	Decision   ApprovalDecision `json:"decision"`
	Pattern    string           `json:"pattern,omitempty"`
}

type UndoRevertPayload struct {
	SessionID string `json:"session_id"`
	EntryID   string `json:"entry_id"`
}

// --- Payloads de Eventos (stdout) ---

type CmdResultPayload struct {
	ReplyTo string `json:"reply_to"`
	OK      bool   `json:"ok"`
	Data    any    `json:"data,omitempty"`
	Error   string `json:"error,omitempty"`
}

type CoreReadyPayload struct {
	ProtocolVersion    int    `json:"protocol_version"`
	OS                 string `json:"os"`            // "linux" | "windows"
	Arch               string `json:"arch"`          // "amd64" | "arm64"
	DefaultShell       string `json:"default_shell"` // "/bin/bash" | "pwsh.exe" | "powershell.exe"
	TsnetAuthenticated bool   `json:"tsnet_authenticated"`
	TsnetHostname      string `json:"tsnet_hostname,omitempty"`
	IsElevated         bool   `json:"is_elevated"`
	AdminReady         bool   `json:"admin_ready"`
	AdminMethod        string `json:"admin_method"` // "uac" | "sudo" | "root"
}

type AdminStatusPayload struct {
	IsElevated   bool   `json:"is_elevated"`
	AdminReady   bool   `json:"admin_ready"`
	Method       string `json:"method"` // "uac" | "sudo" | "root"
	Passwordless bool   `json:"passwordless,omitempty"`
}

type IngressStatusPayload struct {
	Status       IngressState `json:"status"`
	PublicURL    string       `json:"public_url,omitempty"`
	AuthURL      string       `json:"auth_url,omitempty"`
	ErrorCode    string       `json:"error_code,omitempty"`
	ErrorMessage string       `json:"error_message,omitempty"`
}

type ClientInfo struct {
	RemoteAddr string `json:"remote_addr"`
	UserAgent  string `json:"user_agent,omitempty"`
}

type SessionView struct {
	ID                   string           `json:"id"`
	Label                string           `json:"label"`
	MCPURL               string           `json:"mcp_url"`
	WorkspaceRoot        string           `json:"workspace_root"`
	FreedomLevel         FreedomLevel     `json:"freedom_level"`
	ProtectedPathsLocked bool             `json:"protected_paths_locked"`
	AdminMode            bool             `json:"admin_mode"`
	CreatedAt            string           `json:"created_at"`
	ExpiresAt            string           `json:"expires_at"` // vazio = sem limite (∞)
	ConnectionState      SessionConnState `json:"connection_state"`
	Client               *ClientInfo      `json:"client,omitempty"`
	RejectedRequests     int              `json:"rejected_requests"`
	ActiveProcs          int              `json:"active_procs"`
	SessionAllowlist     []string         `json:"session_allowlist"`
}

type SessionRemovedPayload struct {
	SessionID string `json:"session_id"`
	Reason    string `json:"reason"` // "killed" | "expired" | "panic"
}

type ApprovalRequestPayload struct {
	ID               string   `json:"id"`
	SessionID        string   `json:"session_id"`
	Tool             ToolName `json:"tool"`
	Summary          string   `json:"summary"`
	CWD              string   `json:"cwd,omitempty"`
	Command          string   `json:"command,omitempty"`
	Path             string   `json:"path,omitempty"`
	Diff             string   `json:"diff,omitempty"`
	OutsideWorkspace bool     `json:"outside_workspace"`
	SuggestedPattern string   `json:"suggested_pattern,omitempty"`
	CreatedAt        string   `json:"created_at"`
	ExpiresAt        string   `json:"expires_at"`
}

type ApprovalResolvedPayload struct {
	ID         string             `json:"id"`
	SessionID  string             `json:"session_id"`
	Resolution ApprovalResolution `json:"resolution"`
}

type StreamEntryPayload struct {
	ID         string    `json:"id"`
	SessionID  string    `json:"session_id,omitempty"`
	Kind       string    `json:"kind"`   // "tool" | "security_alert" | "undo" | "system"
	Status     string    `json:"status"` // "running" | "ok" | "denied" | "error"
	Tool       *ToolName `json:"tool,omitempty"`
	Summary    string    `json:"summary"`
	CWD        string    `json:"cwd,omitempty"`
	Command    string    `json:"command,omitempty"`
	Path       string    `json:"path,omitempty"`
	Diff       string    `json:"diff,omitempty"`
	Stdout     string    `json:"stdout,omitempty"`
	Stderr     string    `json:"stderr,omitempty"`
	ExitCode   *int      `json:"exit_code,omitempty"`
	DurationMS *int64    `json:"duration_ms,omitempty"`
	Truncated  bool      `json:"truncated,omitempty"`
	Reversible bool      `json:"reversible,omitempty"`
	Reverted   bool      `json:"reverted,omitempty"`
}

