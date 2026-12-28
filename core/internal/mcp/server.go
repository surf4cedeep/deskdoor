package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"runtime"
	"strings"
	"sync"
	"time"

	"deskdoor/core/internal/approval"
	"deskdoor/core/internal/blackboard"
	"deskdoor/core/internal/dlp"
	"deskdoor/core/internal/executor"
	"deskdoor/core/internal/ipc"
	"deskdoor/core/internal/session"
	"deskdoor/core/internal/upstream"
)

const (
	mcpProtocolVersion = "2025-03-26"
	maxRPCBodyBytes    = 4 * 1024 * 1024
	// Teto de itens por batch JSON-RPC: sem teto, um POST de 4 MiB
	// executava dezenas de milhares de RPCs contando como 1 no rate
	// limit (DD-06). Itens extras também debitam do rate limit.
	maxBatchItems = 20
	// Teto de streams SSE (GET) simultâneos por token (DD-15): sem
	// ele, cada GET prendia uma goroutine até a sessão acabar.
	maxSSEPerToken = 4
)

// toolProgressInterval é o ritmo do sinal de vida em POST tools/call
// via SSE. Sem ele, uma aprovação demorada parece conexão morta para o
// cliente MCP, que cancela antes do clique do dono (defeito 28/12).
var toolProgressInterval = 5 * time.Second

var supportedProtocolVersions = map[string]bool{
	"2025-11-25": true,
	"2025-06-18": true,
	"2025-03-26": true,
	"2024-11-05": true,
}

func negotiateProtocolVersion(requested string) string {
	req := strings.TrimSpace(requested)
	if supportedProtocolVersions[req] {
		return req
	}
	return mcpProtocolVersion
}

func setMCPCommonHeaders(w http.ResponseWriter) {
	h := w.Header()
	h.Set("Access-Control-Allow-Origin", "*")
	h.Set("Access-Control-Allow-Methods", "GET, POST, DELETE, OPTIONS, HEAD")
	h.Set("Access-Control-Allow-Headers", "Content-Type, Accept, Authorization, Mcp-Session-Id, MCP-Protocol-Version, Last-Event-ID")
	h.Set("Access-Control-Expose-Headers", "Mcp-Session-Id, MCP-Protocol-Version")
	h.Set("Access-Control-Max-Age", "600")
	h.Set("Cache-Control", "no-store")
}

type Config struct {
	Sessions      *session.Manager
	Approvals     *approval.Queue
	Emitter       *ipc.Emitter
	Admin         *executor.AdminVault
	DefaultShell  string
	ConfigDir     string
	TsnetDir      string
	NotifySession func(*session.Session)
	GetSessionMux func(sessionID string) *upstream.SessionMux
	Blackboard    *blackboard.Store
}

type Server struct {
	sessions      *session.Manager
	approvals     *approval.Queue
	emitter       *ipc.Emitter
	admin         *executor.AdminVault
	defaultShell  string
	configDir     string
	tsnetDir      string
	notifySession func(*session.Session)
	getSessionMux func(sessionID string) *upstream.SessionMux
	board         *blackboard.Store
	procs         *executor.ProcManager
	rate          *rateLimiter
	httpServer    *http.Server
	sseMu         sync.Mutex
	sseByToken    map[string]int
}

func NewServer(cfg Config) *Server {
	board := cfg.Blackboard
	if board == nil {
		board = blackboard.NewStore()
	}
	s := &Server{
		sessions:      cfg.Sessions,
		approvals:     cfg.Approvals,
		emitter:       cfg.Emitter,
		admin:         cfg.Admin,
		defaultShell:  cfg.DefaultShell,
		configDir:     cfg.ConfigDir,
		tsnetDir:      cfg.TsnetDir,
		notifySession: cfg.NotifySession,
		getSessionMux: cfg.GetSessionMux,
		board:         board,
		procs:         executor.NewProcManager(),
		rate:          newRateLimiter(),
		sseByToken:    map[string]int{},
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

// KillAllProcs mata todos os processos em background (STOP ALL / fechar app).
func (s *Server) KillAllProcs() { s.procs.KillAll() }

// KillSessionProcs mata os proc_start da sessão encerrada. Chamado no
// OnRemoved (DD-12): não depende só do TrackExec, cuja corrida
// Start→registro deixava janela para órfão.
func (s *Server) KillSessionProcs(sessionID string) { s.procs.KillSession(sessionID) }

func (s *Server) Shutdown(ctx context.Context) error {
	s.procs.KillAll()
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
	// Sondas padrão de descoberta OAuth (RFC 9728 / RFC 8414 / OpenID):
	// DeskDoor autentica pela capability URL por sessão (/mcp/<token>) e não usa OAuth;
	// responder 404 limpo + CORS + JSON sem disparar alerta de segurança evita travar clientes web.
	if strings.HasPrefix(r.URL.Path, "/.well-known/") {
		setMCPCommonHeaders(w)
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		if r.Method != http.MethodHead {
			_, _ = w.Write([]byte(`{"error":"not_found","error_description":"OAuth is not required; connect directly to the per-session /mcp/<token> Streamable HTTP endpoint."}` + "\n"))
		}
		return
	}

	if !strings.HasPrefix(r.URL.Path, "/mcp/") {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	token := strings.TrimPrefix(r.URL.Path, "/mcp/")
	token = strings.TrimSuffix(token, "/")
	if token == "" || strings.Contains(token, "/") {
		w.WriteHeader(http.StatusNotFound)
		return
	}

	sess, ok := s.sessions.GetByToken(token)
	if !ok {
		if r.Method != http.MethodOptions && !s.rate.allowInvalid(clientIP(r), time.Now()) {
			setMCPCommonHeaders(w)
			w.Header().Set("Retry-After", "60")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		if r.Method != http.MethodOptions {
			s.emitEntry(ipc.StreamEntryPayload{
				ID:      "sec_" + newRandHex(6),
				Kind:    "security_alert",
				Status:  "denied",
				Summary: fmt.Sprintf("tentativa em token inválido/expirado (%s)", r.RemoteAddr),
				Stderr:  r.UserAgent(),
			})
		}
		setMCPCommonHeaders(w)
		w.WriteHeader(http.StatusNotFound)
		return
	}

	setMCPCommonHeaders(w)
	w.Header().Set("Mcp-Session-Id", sess.ID)
	protoHeader := negotiateProtocolVersion(r.Header.Get("MCP-Protocol-Version"))
	w.Header().Set("MCP-Protocol-Version", protoHeader)

	switch r.Method {
	case http.MethodOptions:
		w.WriteHeader(http.StatusNoContent)
		return
	case http.MethodHead:
		w.WriteHeader(http.StatusOK)
		return
	case http.MethodDelete:
		w.WriteHeader(http.StatusNoContent)
		return
	case http.MethodGet:
		s.handleGETStream(w, r, sess, token)
		return
	case http.MethodPost:
		if !s.rate.allowIP(clientIP(r), time.Now()) || !s.rate.allow(token, time.Now()) {
			w.Header().Set("Retry-After", "60")
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":null,"error":{"code":-32000,"message":"rate limit: too many requests"}}` + "\n"))
			return
		}
		if sess.MarkConnected(r.RemoteAddr, r.UserAgent()) {
			s.notifySession(sess)
		}
		s.handleJSONRPC(w, r, sess, token)
	default:
		w.Header().Set("Allow", "POST, DELETE, OPTIONS, HEAD")
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

func (s *Server) handleGETStream(w http.ResponseWriter, r *http.Request, sess *session.Session, token string) {
	accept := strings.ToLower(r.Header.Get("Accept"))
	hasSessionHeader := strings.TrimSpace(r.Header.Get("Mcp-Session-Id")) != ""
	// Se o cliente já inicializou (envia Mcp-Session-Id) e abriu o canal SSE opcional do Streamable HTTP,
	// mantémos um stream SSE limpo com keepalive até o cliente desconectar ou a sessão encerrar.
	// Em sondas iniciais sem Mcp-Session-Id, retornamos 405 com Allow para que clientes usem POST diretamente
	// (evitando hang de clientes SSE legados aguardando evento "endpoint").
	if strings.Contains(accept, "text/event-stream") && hasSessionHeader {
		flusher, ok := w.(http.Flusher)
		if !ok {
			w.Header().Set("Allow", "POST, DELETE, OPTIONS, HEAD")
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		if !s.acquireSSE(token) {
			w.Header().Set("Retry-After", "5")
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","error":{"code":-32000,"message":"too many SSE streams for this session"}}` + "\n"))
			return
		}
		defer s.releaseSSE(token)
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Connection", "keep-alive")
		w.Header().Set("X-Accel-Buffering", "no")
		w.WriteHeader(http.StatusOK)
		_, _ = fmt.Fprint(w, ": connected\n\n")
		flusher.Flush()

		ticker := time.NewTicker(15 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-r.Context().Done():
				return
			case <-ticker.C:
				if _, alive := s.sessions.GetByToken(token); !alive {
					return
				}
				_, _ = fmt.Fprint(w, ": keepalive\n\n")
				flusher.Flush()
			}
		}
	}

	w.Header().Set("Allow", "POST, DELETE, OPTIONS, HEAD")
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusMethodNotAllowed)
	_, _ = w.Write([]byte(`{"jsonrpc":"2.0","error":{"code":-32000,"message":"Method Not Allowed: use POST for MCP Streamable HTTP JSON-RPC requests."}}` + "\n"))
}

func (s *Server) acquireSSE(token string) bool {
	s.sseMu.Lock()
	defer s.sseMu.Unlock()
	if s.sseByToken[token] >= maxSSEPerToken {
		return false
	}
	s.sseByToken[token]++
	return true
}

func (s *Server) releaseSSE(token string) {
	s.sseMu.Lock()
	defer s.sseMu.Unlock()
	if s.sseByToken[token] <= 1 {
		delete(s.sseByToken, token)
		return
	}
	s.sseByToken[token]--
}

func wantsSSEOnly(acceptHeader string) bool {
	low := strings.ToLower(acceptHeader)
	return strings.Contains(low, "text/event-stream") &&
		!strings.Contains(low, "application/json") &&
		!strings.Contains(low, "*/*")
}

func acceptsSSE(acceptHeader string) bool {
	return strings.Contains(strings.ToLower(acceptHeader), "text/event-stream")
}

// progressTokenOf extrai params._meta.progressToken (string ou número,
// conforme MCP). Token de outro tipo é ignorado: cai no keepalive SSE.
func progressTokenOf(req rpcRequest) json.RawMessage {
	var params struct {
		Meta struct {
			ProgressToken json.RawMessage `json:"progressToken"`
		} `json:"_meta"`
	}
	if len(req.Params) == 0 || json.Unmarshal(req.Params, &params) != nil {
		return nil
	}
	tok := bytes.TrimSpace(params.Meta.ProgressToken)
	if len(tok) == 0 || string(tok) == "null" {
		return nil
	}
	var asString string
	var asNumber float64
	if json.Unmarshal(tok, &asString) != nil && json.Unmarshal(tok, &asNumber) != nil {
		return nil
	}
	return append(json.RawMessage(nil), tok...)
}

func writeSSEData(w http.ResponseWriter, flusher http.Flusher, payload any) error {
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	if _, err := fmt.Fprintf(w, "event: message\ndata: %s\n\n", raw); err != nil {
		return err
	}
	flusher.Flush()
	return nil
}

func writeToolProgress(w http.ResponseWriter, flusher http.Flusher, token json.RawMessage, progress int) error {
	if len(token) == 0 {
		if _, err := fmt.Fprint(w, ": keepalive\n\n"); err != nil {
			return err
		}
		flusher.Flush()
		return nil
	}
	return writeSSEData(w, flusher, map[string]any{
		"jsonrpc": "2.0",
		"method":  "notifications/progress",
		"params": map[string]any{
			"progressToken": token,
			"progress":      progress,
			"message":       "Waiting for approval or execution",
		},
	})
}

type rpcRunResult struct {
	payload any
	proto   string
}

// streamRPCWithProgress inicia a resposta SSE imediatamente e mantém
// progresso/keepalive enquanto run espera aprovação ou executa. O
// resultado final vai como último evento SSE. Retorna false sem rodar
// nada se o ResponseWriter não suporta flush.
func (s *Server) streamRPCWithProgress(w http.ResponseWriter, r *http.Request, token json.RawMessage, run func(context.Context) (any, string)) bool {
	flusher, ok := w.(http.Flusher)
	if !ok {
		return false
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	done := make(chan rpcRunResult, 1)
	go func() {
		payload, proto := run(ctx)
		done <- rpcRunResult{payload: payload, proto: proto}
	}()

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	progress := 0
	if err := writeToolProgress(w, flusher, token, progress); err != nil {
		cancel()
		<-done
		return true
	}
	ticker := time.NewTicker(toolProgressInterval)
	defer ticker.Stop()
	for {
		select {
		case res := <-done:
			_ = writeSSEData(w, flusher, res.payload)
			return true
		case <-ctx.Done():
			// Cliente desistiu: a aprovação resolve cancelled e a
			// ferramenta não executa. Esperar o run encerrar evita
			// corrida com uma aprovação tardia.
			<-done
			return true
		case <-ticker.C:
			progress++
			if err := writeToolProgress(w, flusher, token, progress); err != nil {
				cancel()
				<-done
				return true
			}
		}
	}
}

func (s *Server) handleJSONRPC(w http.ResponseWriter, r *http.Request, sess *session.Session, token string) {
	body, err := io.ReadAll(io.LimitReader(r.Body, maxRPCBodyBytes+1))
	if err != nil || len(body) > maxRPCBodyBytes {
		writeRPC(w, r, nil, nil, &rpcError{Code: -32700, Message: "payload inválido ou acima do limite"})
		return
	}

	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 {
		writeRPC(w, r, nil, nil, &rpcError{Code: -32600, Message: "JSON-RPC 2.0 inválido"})
		return
	}

	// Suporte a batch JSON-RPC 2.0 ([{...}, ...]) conforme MCP Streamable HTTP 2025-03-26.
	if trimmed[0] == '[' {
		var batch []rpcRequest
		if err := json.Unmarshal(trimmed, &batch); err != nil || len(batch) == 0 {
			writeRPC(w, r, nil, nil, &rpcError{Code: -32600, Message: "JSON-RPC 2.0 batch inválido"})
			return
		}
		if len(batch) > maxBatchItems {
			writeRPC(w, r, nil, nil, &rpcError{Code: -32600, Message: fmt.Sprintf("batch JSON-RPC acima do limite de %d itens", maxBatchItems)})
			return
		}
		if !s.rate.allowBatchExtra(token, clientIP(r), len(batch)-1, time.Now()) {
			w.Header().Set("Retry-After", "60")
			writeRPC(w, r, nil, nil, &rpcError{Code: -32000, Message: "rate limit: too many requests"})
			return
		}
		runBatch := func(ctx context.Context) ([]rpcResponse, string) {
			responses := make([]rpcResponse, 0, len(batch))
			proto := ""
			for _, req := range batch {
				if req.JSONRPC != "2.0" || req.Method == "" {
					responses = append(responses, rpcResponse{
						JSONRPC: "2.0",
						ID:      json.RawMessage("null"),
						Error:   &rpcError{Code: -32600, Message: "JSON-RPC 2.0 inválido"},
					})
					continue
				}
				if isNotificationID(req.ID) {
					continue
				}
				resp, p := s.executeRPCRequest(ctx, sess, req)
				if p != "" {
					proto = p
				}
				responses = append(responses, resp)
			}
			return responses, proto
		}
		hasToolCall := false
		var batchToken json.RawMessage
		for _, req := range batch {
			if req.Method == "tools/call" && !isNotificationID(req.ID) {
				hasToolCall = true
				if batchToken == nil {
					batchToken = progressTokenOf(req)
				}
			}
		}
		if hasToolCall && acceptsSSE(r.Header.Get("Accept")) {
			streamed := s.streamRPCWithProgress(w, r, batchToken, func(ctx context.Context) (any, string) {
				responses, proto := runBatch(ctx)
				if len(responses) == 0 {
					return rpcResponse{JSONRPC: "2.0", ID: json.RawMessage("null"), Result: map[string]any{}}, proto
				}
				return responses, proto
			})
			if streamed {
				return
			}
		}
		responses, proto := runBatch(r.Context())
		if proto != "" {
			w.Header().Set("MCP-Protocol-Version", proto)
		}
		if len(responses) == 0 {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		writeJSONPayload(w, r, responses)
		return
	}

	var req rpcRequest
	if err := json.Unmarshal(trimmed, &req); err != nil || req.JSONRPC != "2.0" || req.Method == "" {
		writeRPC(w, r, nil, nil, &rpcError{Code: -32600, Message: "JSON-RPC 2.0 inválido"})
		return
	}

	if isNotificationID(req.ID) {
		w.WriteHeader(http.StatusAccepted)
		return
	}

	if req.Method == "tools/call" && acceptsSSE(r.Header.Get("Accept")) {
		streamed := s.streamRPCWithProgress(w, r, progressTokenOf(req), func(ctx context.Context) (any, string) {
			return s.executeRPCRequest(ctx, sess, req)
		})
		if streamed {
			return
		}
	}
	resp, proto := s.executeRPCRequest(r.Context(), sess, req)
	if proto != "" {
		w.Header().Set("MCP-Protocol-Version", proto)
	}
	writeJSONPayload(w, r, resp)
}

func isNotificationID(id json.RawMessage) bool {
	t := bytes.TrimSpace(id)
	return len(t) == 0 || string(t) == "null"
}

func (s *Server) executeRPCRequest(ctx context.Context, sess *session.Session, req rpcRequest) (rpcResponse, string) {
	switch req.Method {
	case "initialize":
		var initParams struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		if len(req.Params) > 0 {
			_ = json.Unmarshal(req.Params, &initParams)
		}
		negotiated := negotiateProtocolVersion(initParams.ProtocolVersion)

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
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]any{
				"protocolVersion": negotiated,
				"capabilities": map[string]any{
					"tools": map[string]any{"listChanged": false},
				},
				"serverInfo": map[string]any{
					"name":    "deskdoor",
					"version": "0.1.2",
				},
				"instructions": instructions,
			},
		}, negotiated

	case "ping":
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result:  map[string]any{},
		}, ""

	case "tools/list":
		tools := visibleToolDefinitions(sess, s.defaultShell)
		if s.getSessionMux != nil {
			if mux := s.getSessionMux(sess.ID); mux != nil {
				for _, ut := range mux.ExposedTools() {
					if upstream.IsNativeTool(ut.Name) {
						continue
					}
					tools = append(tools, ToolDef{
						Name:        ut.Name,
						Description: ut.Description,
						InputSchema: ut.InputSchema,
					})
				}
			}
		}
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]any{
				"tools": tools,
			},
		}, ""

	case "tools/call":
		var params struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &params); err != nil || params.Name == "" {
			return rpcResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Error:   &rpcError{Code: -32602, Message: "params inválidos em tools/call"},
			}, ""
		}
		result := s.dispatchTool(ctx, sess, params.Name, params.Arguments)
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result:  result,
		}, ""

	default:
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Error:   &rpcError{Code: -32601, Message: "método não encontrado: " + req.Method},
		}, ""
	}
}

func (s *Server) emitEntry(entry ipc.StreamEntryPayload) {
	entry.Summary, _ = dlp.Redact(entry.Summary)
	entry.Command, _ = dlp.Redact(entry.Command)
	entry.Stdout, _ = dlp.Redact(entry.Stdout)
	entry.Stderr, _ = dlp.Redact(entry.Stderr)
	entry.Diff, _ = dlp.Redact(entry.Diff)
	if s.board != nil && entry.SessionID != "" && entry.Status == "ok" && entry.Summary != "" {
		if sess, ok := s.sessions.GetByID(entry.SessionID); ok {
			s.board.RecordActivity(boardScope(sess), entry.Summary)
		}
	}
	if s.emitter != nil {
		_ = s.emitter.Emit("stream.entry", entry)
	}
}

func writeRPC(w http.ResponseWriter, r *http.Request, id json.RawMessage, result any, rpcErr *rpcError) {
	if len(id) == 0 {
		id = json.RawMessage("null")
	}
	writeJSONPayload(w, r, rpcResponse{
		JSONRPC: "2.0",
		ID:      id,
		Result:  result,
		Error:   rpcErr,
	})
}

func writeJSONPayload(w http.ResponseWriter, r *http.Request, payload any) {
	raw, err := json.Marshal(payload)
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	if r != nil && wantsSSEOnly(r.Header.Get("Accept")) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprintf(w, "event: message\ndata: %s\n\n", raw)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(append(raw, '\n'))
}
