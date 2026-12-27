package relay

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

type pendingCall struct {
	req    ForwardedRequest
	respCh chan ForwardedResponse
}

type tunnel struct {
	id       string
	secret   string
	lastSeen time.Time
	reqCh    chan *pendingCall
	done     chan struct{}
	mu       sync.Mutex
	pending  map[string]*pendingCall
	closed   bool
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

// Server implementa o relay zero-config 100% em RAM (zero disco, zero conta, zero log de payload).
type Server struct {
	publicBaseURL string
	pollTimeout   time.Duration
	callTimeout   time.Duration
	idleTTL       time.Duration

	mu      sync.RWMutex
	tunnels map[string]*tunnel
	stopCh  chan struct{}
	once    sync.Once
}

type ServerConfig struct {
	PublicBaseURL string
	PollTimeout   time.Duration
	CallTimeout   time.Duration
	IdleTTL       time.Duration
}

func NewServer(cfg ServerConfig) *Server {
	if cfg.PollTimeout <= 0 {
		cfg.PollTimeout = 25 * time.Second
	}
	if cfg.CallTimeout <= 0 {
		cfg.CallTimeout = 65 * time.Second
	}
	if cfg.IdleTTL <= 0 {
		cfg.IdleTTL = 90 * time.Second
	}
	s := &Server{
		publicBaseURL: strings.TrimRight(strings.TrimSpace(cfg.PublicBaseURL), "/"),
		pollTimeout:   cfg.PollTimeout,
		callTimeout:   cfg.CallTimeout,
		idleTTL:       cfg.IdleTTL,
		tunnels:       make(map[string]*tunnel),
		stopCh:        make(chan struct{}),
	}
	go s.reapLoop()
	return s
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
	id := randHex(12)
	secret := randHex(24)
	t := &tunnel{
		id:       id,
		secret:   secret,
		lastSeen: time.Now(),
		reqCh:    make(chan *pendingCall, 16),
		done:     make(chan struct{}),
		pending:  make(map[string]*pendingCall),
	}

	s.mu.Lock()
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

	reqID := randHex(8)
	p := &pendingCall{
		req: ForwardedRequest{
			ID:      reqID,
			Method:  r.Method,
			Path:    innerPath,
			Query:   r.URL.RawQuery,
			Headers: hdrs,
			Body:    body,
		},
		respCh: make(chan ForwardedResponse, 1),
	}

	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		http.NotFound(w, r)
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
	case <-time.After(10 * time.Second):
		cleanupPending()
		http.Error(w, "relay queue full", http.StatusBadGateway)
		return
	}

	timer := time.NewTimer(s.callTimeout)
	defer timer.Stop()

	select {
	case fResp, ok := <-p.respCh:
		if !ok {
			http.Error(w, "tunnel closed", http.StatusBadGateway)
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
