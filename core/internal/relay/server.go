package relay

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type pendingCall struct {
	req    ForwardedRequest
	respCh chan ForwardedResponse
}

type tunnel struct {
	id        string
	secret    string
	creatorIP string
	lastSeen  time.Time
	reqCh     chan *pendingCall
	done      chan struct{}
	mu        sync.Mutex
	pending   map[string]*pendingCall
	closed    bool
}

func (t *tunnel) close() {
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		return
	}
	t.closed = true
	close(t.done)
	for id, p := range t.pending {
		close(p.respCh)
		delete(t.pending, id)
	}
	t.mu.Unlock()
}

// Tetos padrão do relay (DD-03): sem eles, um relay exposto aceitava
// túneis e chamadas pendentes sem limite (DoS/custo do operador).
// Não há token de provisionamento: quem opera o relay decide quem
// sabe a URL dele; os tetos só limitam o estrago anônimo.
const (
	DefaultMaxTunnels          = 64
	DefaultMaxTunnelsPerIP     = 16
	DefaultMaxPendingPerTunnel = 32
	DefaultMaxPendingTotal     = 512
	DefaultCreatePerIPPerMin   = 20
)

// Server implementa o relay zero-config 100% em RAM (zero disco, zero conta, zero log de payload).
type Server struct {
	publicBaseURL string
	pollTimeout   time.Duration
	callTimeout   time.Duration
	idleTTL       time.Duration

	maxTunnels          int
	maxTunnelsPerIP     int
	maxPendingPerTunnel int
	maxPendingTotal     int
	createPerIPPerMin   int

	mu           sync.RWMutex
	tunnels      map[string]*tunnel
	createWindow map[string]*createWindow
	stopCh       chan struct{}
	once         sync.Once
	pendingTotal atomic.Int64
}

type createWindow struct {
	start time.Time
	count int
}

type ServerConfig struct {
	PublicBaseURL string
	PollTimeout   time.Duration
	CallTimeout   time.Duration
	IdleTTL       time.Duration
	// Tetos (DD-03); zero = padrão acima.
	MaxTunnels          int
	MaxTunnelsPerIP     int
	MaxPendingPerTunnel int
	MaxPendingTotal     int
	CreatePerIPPerMin   int
}

func NewServer(cfg ServerConfig) *Server {
	if cfg.PollTimeout <= 0 {
		cfg.PollTimeout = 25 * time.Second
	}
	// DD-15: nenhuma chamada pelo relay passa de MaxCallTimeout,
	// nem com config maior — o cliente cancela no core nesse prazo.
	if cfg.CallTimeout <= 0 || cfg.CallTimeout > MaxCallTimeout {
		cfg.CallTimeout = MaxCallTimeout
	}
	if cfg.IdleTTL <= 0 {
		cfg.IdleTTL = 90 * time.Second
	}
	if cfg.MaxTunnels <= 0 {
		cfg.MaxTunnels = DefaultMaxTunnels
	}
	if cfg.MaxTunnelsPerIP <= 0 {
		cfg.MaxTunnelsPerIP = DefaultMaxTunnelsPerIP
	}
	if cfg.MaxPendingPerTunnel <= 0 {
		cfg.MaxPendingPerTunnel = DefaultMaxPendingPerTunnel
	}
	if cfg.MaxPendingTotal <= 0 {
		cfg.MaxPendingTotal = DefaultMaxPendingTotal
	}
	if cfg.CreatePerIPPerMin <= 0 {
		cfg.CreatePerIPPerMin = DefaultCreatePerIPPerMin
	}
	s := &Server{
		publicBaseURL:       strings.TrimRight(strings.TrimSpace(cfg.PublicBaseURL), "/"),
		pollTimeout:         cfg.PollTimeout,
		callTimeout:         cfg.CallTimeout,
		idleTTL:             cfg.IdleTTL,
		maxTunnels:          cfg.MaxTunnels,
		maxTunnelsPerIP:     cfg.MaxTunnelsPerIP,
		maxPendingPerTunnel: cfg.MaxPendingPerTunnel,
		maxPendingTotal:     cfg.MaxPendingTotal,
		createPerIPPerMin:   cfg.CreatePerIPPerMin,
		tunnels:             make(map[string]*tunnel),
		createWindow:        make(map[string]*createWindow),
		stopCh:              make(chan struct{}),
	}
	go s.reapLoop()
	return s
}

// clientIPOf é o IP TCP de quem conectou no relay. X-Forwarded-For
// nunca é consultado: quem chama pode forjar (DD-05). Atrás de um
// reverse proxy do próprio operador, o IP visto é o do proxy —
// fallback consciente, documentado em docs/relay.md.
func clientIPOf(r *http.Request) string {
	if addr, ok := ValidateRemoteAddr(r.RemoteAddr); ok {
		host, _, _ := net.SplitHostPort(addr)
		return host
	}
	return r.RemoteAddr
}

// allowCreate debita a janela de criação de túneis do IP (DD-03).
func (s *Server) allowCreate(ip string, now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	w, ok := s.createWindow[ip]
	if !ok || now.Sub(w.start) >= time.Minute {
		if len(s.createWindow) >= 10000 {
			for k, v := range s.createWindow {
				if now.Sub(v.start) >= time.Minute {
					delete(s.createWindow, k)
				}
			}
			if len(s.createWindow) >= 10000 {
				return false
			}
		}
		s.createWindow[ip] = &createWindow{start: now, count: 1}
		return true
	}
	w.count++
	return w.count <= s.createPerIPPerMin
}

func (s *Server) Close() {
	s.once.Do(func() {
		close(s.stopCh)
		s.mu.Lock()
		for id, t := range s.tunnels {
			t.close()
			delete(s.tunnels, id)
		}
		s.mu.Unlock()
	})
}

func (s *Server) reapLoop() {
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-s.stopCh:
			return
		case <-ticker.C:
			now := time.Now()
			s.mu.Lock()
			for id, t := range s.tunnels {
				t.mu.Lock()
				expired := now.Sub(t.lastSeen) > s.idleTTL
				t.mu.Unlock()
				if expired {
					t.close()
					delete(s.tunnels, id)
				}
			}
			for ip, w := range s.createWindow {
				if now.Sub(w.start) >= time.Minute {
					delete(s.createWindow, ip)
				}
			}
			s.mu.Unlock()
		}
	}
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Path

	if path == "/healthz" {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok\n"))
		return
	}

	if path == "/v1/tunnels" && r.Method == http.MethodPost {
		s.handleCreateTunnel(w, r)
		return
	}

	if strings.HasPrefix(path, "/v1/tunnels/") {
		s.handleTunnelControl(w, r, strings.TrimPrefix(path, "/v1/tunnels/"))
		return
	}

	if strings.HasPrefix(path, "/t/") {
		s.handlePublicForward(w, r, strings.TrimPrefix(path, "/t/"))
		return
	}

	http.NotFound(w, r)
}

func (s *Server) handleCreateTunnel(w http.ResponseWriter, r *http.Request) {
	creatorIP := clientIPOf(r)
	if !s.allowCreate(creatorIP, time.Now()) {
		w.Header().Set("Retry-After", "60")
		http.Error(w, "rate limit: too many tunnels", http.StatusTooManyRequests)
		return
	}
	id := randHex(12)
	secret := randHex(24)
	t := &tunnel{
		id:        id,
		secret:    secret,
		creatorIP: creatorIP,
		lastSeen:  time.Now(),
		reqCh:     make(chan *pendingCall, s.maxPendingPerTunnel),
		done:      make(chan struct{}),
		pending:   make(map[string]*pendingCall),
	}

	s.mu.Lock()
	perIP := 0
	for _, other := range s.tunnels {
		if other.creatorIP == creatorIP {
			perIP++
		}
	}
	if len(s.tunnels) >= s.maxTunnels || perIP >= s.maxTunnelsPerIP {
		s.mu.Unlock()
		w.Header().Set("Retry-After", "60")
		http.Error(w, "relay tunnel limit reached", http.StatusTooManyRequests)
		return
	}
	s.tunnels[id] = t
	s.mu.Unlock()

	base := s.publicBaseURL
	if base == "" {
		scheme := "https"
		if r.TLS == nil && !strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
			scheme = "http"
		}
		base = scheme + "://" + r.Host
	}

	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(CreateTunnelResponse{
		TunnelID:      id,
		TunnelSecret:  secret,
		PublicBaseURL: base + "/t/" + id,
	})
}

func (s *Server) authTunnel(r *http.Request, id string) (*tunnel, bool) {
	s.mu.RLock()
	t, ok := s.tunnels[id]
	s.mu.RUnlock()
	if !ok {
		return nil, false
	}
	auth := strings.TrimSpace(r.Header.Get("Authorization"))
	const prefix = "Bearer "
	if !strings.HasPrefix(auth, prefix) {
		return nil, false
	}
	got := strings.TrimPrefix(auth, prefix)
	if subtle.ConstantTimeCompare([]byte(got), []byte(t.secret)) != 1 {
		return nil, false
	}
	t.mu.Lock()
	t.lastSeen = time.Now()
	t.mu.Unlock()
	return t, true
}

func (s *Server) handleTunnelControl(w http.ResponseWriter, r *http.Request, rest string) {
	parts := strings.Split(strings.Trim(rest, "/"), "/")
	if len(parts) == 0 || parts[0] == "" {
		http.NotFound(w, r)
		return
	}
	id := parts[0]
	t, ok := s.authTunnel(r, id)
	if !ok {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}

	// DELETE /v1/tunnels/{id}
	if len(parts) == 1 && r.Method == http.MethodDelete {
		s.mu.Lock()
		delete(s.tunnels, id)
		s.mu.Unlock()
		t.close()
		w.WriteHeader(http.StatusNoContent)
		return
	}

	// GET /v1/tunnels/{id}/next
	if len(parts) == 2 && parts[1] == "next" && r.Method == http.MethodGet {
		timer := time.NewTimer(s.pollTimeout)
		defer timer.Stop()
		select {
		case p := <-t.reqCh:
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Cache-Control", "no-store")
			_ = json.NewEncoder(w).Encode(p.req)
		case <-timer.C:
			w.WriteHeader(http.StatusNoContent)
		case <-t.done:
			w.WriteHeader(http.StatusGone)
		case <-r.Context().Done():
			return
		}
		return
	}

	// POST /v1/tunnels/{id}/respond/{req_id}
	if len(parts) == 3 && parts[1] == "respond" && r.Method == http.MethodPost {
		reqID := parts[2]
		body, err := io.ReadAll(io.LimitReader(r.Body, MaxRelayBodyBytes+64*1024))
		if err != nil {
			http.Error(w, "bad body", http.StatusBadRequest)
			return
		}
		var fResp ForwardedResponse
		if err := json.Unmarshal(body, &fResp); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}
		t.mu.Lock()
		p, exists := t.pending[reqID]
		if exists {
			delete(t.pending, reqID)
		}
		t.mu.Unlock()
		if !exists {
			http.NotFound(w, r)
			return
		}
		select {
		case p.respCh <- fResp:
		default:
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}

	http.NotFound(w, r)
}

func (s *Server) handlePublicForward(w http.ResponseWriter, r *http.Request, rest string) {
	slash := strings.IndexByte(rest, '/')
	if slash <= 0 {
		http.NotFound(w, r)
		return
	}
	id := rest[:slash]
	innerPath := rest[slash:]

	s.mu.RLock()
	t, ok := s.tunnels[id]
	s.mu.RUnlock()
	if !ok {
		http.NotFound(w, r)
		return
	}

	// DD-15: stream SSE não atravessa o relay (request/response).
	// 405 limpo faz o cliente MCP cair para POST; sem isto o GET
	// ficava pendurado num buffer em memória no cliente do relay.
	if IsSSEStreamRequest(r.Method, r.Header.Get("Accept")) {
		w.Header().Set("Allow", "POST, DELETE, OPTIONS, HEAD")
		http.Error(w, "Method Not Allowed: relay does not carry SSE streams; use POST", http.StatusMethodNotAllowed)
		return
	}

	body, err := io.ReadAll(io.LimitReader(r.Body, MaxRelayBodyBytes+1))
	if err != nil {
		http.Error(w, "read error", http.StatusBadRequest)
		return
	}
	if len(body) > MaxRelayBodyBytes {
		http.Error(w, "payload too large", http.StatusRequestEntityTooLarge)
		return
	}

	hdrs := make(map[string][]string, len(r.Header))
	for k, vals := range r.Header {
		cp := make([]string, len(vals))
		copy(cp, vals)
		hdrs[k] = cp
	}
	// DD-05: header de proxy forjável não atravessa; o IP real vai
	// no campo RemoteAddr, preenchido aqui do TCP.
	StripForwardedHeaders(http.Header(hdrs))
	remoteAddr, _ := ValidateRemoteAddr(r.RemoteAddr)

	// DD-15: um único deadline para fila + execução, no máximo
	// MaxCallTimeout. O mesmo instante vai no protocolo para o
	// cliente cancelar aprovação/execução no core.
	deadline := time.Now().Add(s.callTimeout)
	timer := time.NewTimer(s.callTimeout)
	defer timer.Stop()

	reqID := randHex(8)
	p := &pendingCall{
		req: ForwardedRequest{
			ID:                reqID,
			Method:            r.Method,
			Path:              innerPath,
			Query:             r.URL.RawQuery,
			Headers:           hdrs,
			Body:              body,
			RemoteAddr:        remoteAddr,
			DeadlineUnixMilli: deadline.UnixMilli(),
		},
		respCh: make(chan ForwardedResponse, 1),
	}

	// DD-03: teto de chamadas pendentes por túnel e no total.
	if s.pendingTotal.Add(1) > int64(s.maxPendingTotal) {
		s.pendingTotal.Add(-1)
		w.Header().Set("Retry-After", "5")
		http.Error(w, "relay pending limit reached", http.StatusTooManyRequests)
		return
	}
	defer s.pendingTotal.Add(-1)

	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		http.NotFound(w, r)
		return
	}
	if len(t.pending) >= s.maxPendingPerTunnel {
		t.mu.Unlock()
		w.Header().Set("Retry-After", "5")
		http.Error(w, "relay pending limit reached", http.StatusTooManyRequests)
		return
	}
	t.pending[reqID] = p
	t.mu.Unlock()

	cleanupPending := func() {
		t.mu.Lock()
		delete(t.pending, reqID)
		t.mu.Unlock()
	}

	select {
	case t.reqCh <- p:
	case <-t.done:
		cleanupPending()
		http.NotFound(w, r)
		return
	case <-r.Context().Done():
		cleanupPending()
		return
	case <-timer.C:
		cleanupPending()
		http.Error(w, "relay timeout", http.StatusGatewayTimeout)
		return
	}

	select {
	case fResp, ok := <-p.respCh:
		if !ok {
			http.Error(w, "tunnel closed", http.StatusBadGateway)
			return
		}
		if !time.Now().Before(deadline) {
			// Resposta tardia: o deadline do cliente vence no mesmo
			// instante do timer daqui, e o select escolheria entre
			// entregar o erro do core como 200 ou o 504. Quem passou
			// do prazo é timeout, sempre — nunca sucesso tardio.
			cleanupPending()
			http.Error(w, "relay timeout", http.StatusGatewayTimeout)
			return
		}
		for k, vals := range fResp.Headers {
			if strings.EqualFold(k, "Content-Length") || strings.EqualFold(k, "Transfer-Encoding") {
				continue
			}
			for _, v := range vals {
				w.Header().Add(k, v)
			}
		}
		code := fResp.StatusCode
		if code == 0 {
			code = http.StatusOK
		}
		w.WriteHeader(code)
		_, _ = w.Write(fResp.Body)
	case <-t.done:
		cleanupPending()
		http.Error(w, "tunnel closed", http.StatusBadGateway)
	case <-timer.C:
		cleanupPending()
		http.Error(w, "relay timeout", http.StatusGatewayTimeout)
	case <-r.Context().Done():
		cleanupPending()
	}
}

func randHex(nBytes int) string {
	b := make([]byte, nBytes)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
