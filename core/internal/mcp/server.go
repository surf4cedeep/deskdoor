package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"runtime"
	"strings"
	"time"

	"deskdoor/core/internal/approval"
	"deskdoor/core/internal/executor"
	"deskdoor/core/internal/ipc"
	"deskdoor/core/internal/session"
)

const (
	mcpProtocolVersion = "2025-03-26"
	maxRPCBodyBytes    = 4 * 1024 * 1024
)

type Config struct {
	Sessions      *session.Manager
	Approvals     *approval.Queue
	Emitter       *ipc.Emitter
	Admin         *executor.AdminVault
	DefaultShell  string
	TsnetDir      string
	NotifySession func(*session.Session)
}

type Server struct {
	sessions      *session.Manager
	approvals     *approval.Queue
	emitter       *ipc.Emitter
	admin         *executor.AdminVault
	defaultShell  string
	tsnetDir      string
	notifySession func(*session.Session)
	httpServer    *http.Server
}

func NewServer(cfg Config) *Server {
	s := &Server{
		sessions:      cfg.Sessions,
		approvals:     cfg.Approvals,
		emitter:       cfg.Emitter,
		admin:         cfg.Admin,
		defaultShell:  cfg.DefaultShell,
		tsnetDir:      cfg.TsnetDir,
		notifySession: cfg.NotifySession,
	}
	s.httpServer = &http.Server{
		Handler:           s,
		ReadHeaderTimeout: 10 * time.Second,
		WriteTimeout:      0,
		IdleTimeout:       120 * time.Second,
	}
	return s
}

func (s *Server) Serve(ln net.Listener) error {
	return s.httpServer.Serve(ln)
}

func (s *Server) Shutdown(ctx context.Context) error {
	return s.httpServer.Shutdown(ctx)
}

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !strings.HasPrefix(r.URL.Path, "/mcp/") {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	token := strings.TrimPrefix(r.URL.Path, "/mcp/")
	if token == "" || strings.Contains(token, "/") {
		w.WriteHeader(http.StatusNotFound)
		return
	}

	sess, ok := s.sessions.GetByToken(token)
	if !ok {
		s.emitEntry(ipc.StreamEntryPayload{
			ID:      "sec_" + newRandHex(6),
			Kind:    "security_alert",
			Status:  "denied",
			Summary: fmt.Sprintf("tentativa em token inválido/expirado (%s)", r.RemoteAddr),
			Stderr:  r.UserAgent(),
		})
		w.WriteHeader(http.StatusNotFound)
		return
	}

	if sess.MarkConnected(r.RemoteAddr, r.UserAgent()) {
		s.notifySession(sess)
	}

	switch r.Method {
	case http.MethodDelete:
		w.WriteHeader(http.StatusNoContent)
		return
	case http.MethodGet:
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	case http.MethodPost:
		s.handleJSONRPC(w, r, sess)
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

func (s *Server) handleJSONRPC(w http.ResponseWriter, r *http.Request, sess *session.Session) {
	body, err := io.ReadAll(io.LimitReader(r.Body, maxRPCBodyBytes+1))
	if err != nil || len(body) > maxRPCBodyBytes {
		writeRPC(w, nil, nil, &rpcError{Code: -32700, Message: "payload inválido ou acima do limite"})
		return
	}

	var req rpcRequest
	if err := json.Unmarshal(body, &req); err != nil || req.JSONRPC != "2.0" || req.Method == "" {
		writeRPC(w, nil, nil, &rpcError{Code: -32600, Message: "JSON-RPC 2.0 inválido"})
		return
	}

	if len(req.ID) == 0 || string(req.ID) == "null" {
		w.WriteHeader(http.StatusAccepted)
		return
	}

	w.Header().Set("Mcp-Session-Id", sess.ID)

	switch req.Method {
	case "initialize":
		adminHint := "Admin: desativado."
		if sess.IsAdminMode() && s.admin != nil && s.admin.Ready() {
			if runtime.GOOS == "windows" {
				adminHint = "Admin: ATIVO (UAC elevado no mesmo usuário)."
			} else {
				adminHint = "Admin: ATIVO (mesmo usuário; use prefixo 'sudo ...' ou as_admin=true em shell_exec para privilégios root)."
			}
		}

		instructions := fmt.Sprintf(
			"DeskDoor gateway local. OS: %s/%s | Shell: %s | Workspace: %s | %s "+
				"Prefira fs_write com mode='replace' para edições pontuais.",
			runtime.GOOS, runtime.GOARCH, s.defaultShell, sess.WorkspaceRoot, adminHint,
		)
		writeRPC(w, req.ID, map[string]any{
			"protocolVersion": mcpProtocolVersion,
			"capabilities": map[string]any{
				"tools": map[string]any{"listChanged": false},
			},
			"serverInfo": map[string]any{
				"name":    "deskdoor",
				"version": "0.2.0",
			},
			"instructions": instructions,
		}, nil)

	case "ping":
		writeRPC(w, req.ID, map[string]any{}, nil)

	case "tools/list":
		writeRPC(w, req.ID, map[string]any{
			"tools": toolDefinitions(s.defaultShell),
		}, nil)

	case "tools/call":
		var params struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &params); err != nil || params.Name == "" {
			writeRPC(w, req.ID, nil, &rpcError{Code: -32602, Message: "params inválidos em tools/call"})
			return
		}
		result := s.dispatchTool(r.Context(), sess, params.Name, params.Arguments)
		writeRPC(w, req.ID, result, nil)

	default:
		writeRPC(w, req.ID, nil, &rpcError{Code: -32601, Message: "método não encontrado: " + req.Method})
	}
}

func (s *Server) emitEntry(entry ipc.StreamEntryPayload) {
	if s.emitter != nil {
		_ = s.emitter.Emit("stream.entry", entry)
	}
}

func writeRPC(w http.ResponseWriter, id json.RawMessage, result any, rpcErr *rpcError) {
	if len(id) == 0 {
		id = json.RawMessage("null")
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(rpcResponse{
		JSONRPC: "2.0",
		ID:      id,
		Result:  result,
		Error:   rpcErr,
	})
}

