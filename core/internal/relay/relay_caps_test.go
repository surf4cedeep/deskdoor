package relay

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"deskdoor/core/internal/approval"
	"deskdoor/core/internal/ipc"
	"deskdoor/core/internal/mcp"
	"deskdoor/core/internal/session"
)

type safeBuffer struct {
	mu  sync.Mutex
	buf strings.Builder
}

func (b *safeBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *safeBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func createTunnel(t *testing.T, base string) CreateTunnelResponse {
	t.Helper()
	resp, err := http.Post(base+"/v1/tunnels", "application/json", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("criar túnel: HTTP %d", resp.StatusCode)
	}
	var created CreateTunnelResponse
	if err := json.NewDecoder(resp.Body).Decode(&created); err != nil {
		t.Fatal(err)
	}
	return created
}

// DD-03: teto de túneis e rate de criação por IP.
func TestRelayTunnelCapsAndCreateRate(t *testing.T) {
	srv := NewServer(ServerConfig{MaxTunnels: 2, MaxTunnelsPerIP: 100, CreatePerIPPerMin: 100})
	defer srv.Close()
	ts := httptest.NewServer(srv)
	defer ts.Close()
	createTunnel(t, ts.URL)
	createTunnel(t, ts.URL)
	resp, err := http.Post(ts.URL+"/v1/tunnels", "application/json", nil)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("3º túnel acima do teto: HTTP %d, esperava 429", resp.StatusCode)
	}

	srv2 := NewServer(ServerConfig{MaxTunnels: 100, MaxTunnelsPerIP: 100, CreatePerIPPerMin: 2})
	defer srv2.Close()
	ts2 := httptest.NewServer(srv2)
	defer ts2.Close()
	createTunnel(t, ts2.URL)
	createTunnel(t, ts2.URL)
	resp2, err := http.Post(ts2.URL+"/v1/tunnels", "application/json", nil)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp2.Body.Close()
	if resp2.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("criação acima do rate/IP: HTTP %d, esperava 429", resp2.StatusCode)
	}
}

// DD-03: teto de chamadas pendentes por túnel (ninguém fazendo poll).
func TestRelayPendingCapPerTunnel(t *testing.T) {
	srv := NewServer(ServerConfig{
		CallTimeout:         15 * time.Second,
		MaxPendingPerTunnel: 2,
		MaxPendingTotal:     100,
	})
	defer srv.Close()
	ts := httptest.NewServer(srv)
	defer ts.Close()
	created := createTunnel(t, ts.URL)

	results := make(chan int, 2)
	for i := 0; i < 2; i++ {
		go func() {
			resp, err := http.Post(created.PublicBaseURL+"/mcp/x", "application/json", strings.NewReader("{}"))
			if err != nil {
				results <- -1
				return
			}
			_ = resp.Body.Close()
			results <- resp.StatusCode
		}()
	}
	// Espera as duas ficarem pendentes.
	deadline := time.Now().Add(2 * time.Second)
	for srv.pendingTotal.Load() < 2 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if srv.pendingTotal.Load() != 2 {
		t.Fatalf("pendentes = %d, esperava 2", srv.pendingTotal.Load())
	}
	resp, err := http.Post(created.PublicBaseURL+"/mcp/x", "application/json", strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("3ª chamada pendente: HTTP %d, esperava 429", resp.StatusCode)
	}
	srv.Close()
	for i := 0; i < 2; i++ {
		<-results
	}
}

// DD-15: GET SSE pelo relay é 405, não stream pendurado.
func TestRelayGetSSEReturns405(t *testing.T) {
	srv := NewServer(ServerConfig{})
	defer srv.Close()
	ts := httptest.NewServer(srv)
	defer ts.Close()
	created := createTunnel(t, ts.URL)
	req, _ := http.NewRequest(http.MethodGet, created.PublicBaseURL+"/mcp/x", nil)
	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set("Mcp-Session-Id", "sess_x")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("GET SSE via relay: HTTP %d, esperava 405", resp.StatusCode)
	}
}

// DD-05: RemoteAddr do protocolo é validado; lixo cai no fallback.
func TestValidateRemoteAddr(t *testing.T) {
	if got, ok := ValidateRemoteAddr("203.0.113.7:5555"); !ok || got != "203.0.113.7:5555" {
		t.Fatalf("válido rejeitado: %q %v", got, ok)
	}
	if got, ok := ValidateRemoteAddr("[2001:db8::1]:443"); !ok || got != "[2001:db8::1]:443" {
		t.Fatalf("IPv6 válido rejeitado: %q %v", got, ok)
	}
	for _, bad := range []string{"", "203.0.113.7", "evil:80", "203.0.113.7:99999", "203.0.113.7:-1", "1.2.3.4:80:90"} {
		if _, ok := ValidateRemoteAddr(bad); ok {
			t.Fatalf("inválido aceito: %q", bad)
		}
	}
}

// DD-15: deadline vencido não despacha; deadline curto cancela o handler.
func TestDispatchDeadlineCancelsAndExpiredNeverRuns(t *testing.T) {
	var mu sync.Mutex
	var responded []ForwardedResponse
	fakeRelay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var fr ForwardedResponse
		_ = json.NewDecoder(r.Body).Decode(&fr)
		mu.Lock()
		responded = append(responded, fr)
		mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	}))
	defer fakeRelay.Close()

	cli, err := NewClient("http://127.0.0.1:1", nil)
	if err != nil {
		t.Fatal(err)
	}
	ran := false
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ran = true
		<-r.Context().Done()
		w.WriteHeader(http.StatusOK)
	})

	// Vencido: handler nem roda, resposta 504.
	cli.dispatchOne(context.Background(), fakeRelay.URL, "tun", "sec", handler, ForwardedRequest{
		ID: "1", Method: http.MethodPost, Path: "/mcp/x",
		DeadlineUnixMilli: time.Now().Add(-time.Second).UnixMilli(),
	})
	if ran {
		t.Fatal("handler rodou com deadline vencido")
	}
	mu.Lock()
	if len(responded) != 1 || responded[0].StatusCode != http.StatusGatewayTimeout {
		t.Fatalf("esperava respond 504, obteve %+v", responded)
	}
	mu.Unlock()

	// Curto: handler roda mas o contexto cancela no prazo.
	start := time.Now()
	cli.dispatchOne(context.Background(), fakeRelay.URL, "tun", "sec", handler, ForwardedRequest{
		ID: "2", Method: http.MethodPost, Path: "/mcp/x",
		DeadlineUnixMilli: time.Now().Add(150 * time.Millisecond).UnixMilli(),
	})
	if !ran {
		t.Fatal("handler não rodou com deadline válido")
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("dispatch não cancelou no deadline: %v", elapsed)
	}

	// Deadline absurdo do servidor é clampado a MaxCallTimeout.
	now := time.Now()
	d := callDeadline(ForwardedRequest{DeadlineUnixMilli: now.Add(time.Hour).UnixMilli()}, now)
	if d.After(now.Add(MaxCallTimeout)) {
		t.Fatalf("deadline não clampado: %v", d)
	}
}

// DD-05 + DD-15 ponta a ponta: IP real separa buckets (XFF forjado
// ignorado) e aprovação após o timeout do relay não executa.
func TestRelayRealIPBucketsAndLateApprovalNoEffect(t *testing.T) {
	relaySrv := NewServer(ServerConfig{
		PollTimeout: 2 * time.Second,
		CallTimeout: 2 * time.Second,
	})
	defer relaySrv.Close()
	ln, err := net.Listen("tcp", "0.0.0.0:0")
	if err != nil {
		t.Fatal(err)
	}
	relayHTTP := &http.Server{Handler: relaySrv}
	go func() { _ = relayHTTP.Serve(ln) }()
	defer relayHTTP.Close()
	relayURL := "http://127.0.0.1:" + fmt.Sprint(ln.Addr().(*net.TCPAddr).Port)

	workDir := t.TempDir()
	events := &safeBuffer{}
	emitter := ipc.NewEmitter(events)
	sessions := session.NewManager(session.Hooks{})
	defer sessions.Close()
	sess, err := sessions.Create(ipc.SessionCreatePayload{
		Label: "relay-dd15", WorkspaceRoot: workDir,
		FreedomLevel: ipc.FreedomGuarded, TTLMinutes: 5, ProtectedPathsLocked: true,
	}, workDir)
	if err != nil {
		t.Fatal(err)
	}
	approvals := approval.NewQueue(emitter, time.Minute)
	mcpSrv := mcp.NewServer(mcp.Config{
		Sessions: sessions, Approvals: approvals, Emitter: emitter,
		NotifySession: func(*session.Session) {},
	})
	cli, err := NewClient(relayURL, nil)
	if err != nil {
		t.Fatal(err)
	}
	pubBase, err := cli.Start(context.Background(), mcpSrv)
	if err != nil {
		t.Fatal(err)
	}
	defer cli.Close()

	// --- DD-05: 31 tokens inválidos de 127.0.0.2 (com XFF forjado
	// variando) estouram só o bucket desse IP; 127.0.0.1 segue livre.
	fromIP := func(ip string) *http.Client {
		return &http.Client{Transport: &http.Transport{
			DialContext: (&net.Dialer{LocalAddr: &net.TCPAddr{IP: net.ParseIP(ip)}}).DialContext,
		}}
	}
	attacker := fromIP("127.0.0.2")
	lastStatus := 0
	for i := 0; i < 31; i++ {
		req, _ := http.NewRequest(http.MethodPost, pubBase+"/mcp/token-invalido", strings.NewReader("{}"))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Forwarded-For", fmt.Sprintf("198.51.100.%d", i+1))
		resp, err := attacker.Do(req)
		if err != nil {
			t.Fatalf("POST inválido %d: %v", i, err)
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
		lastStatus = resp.StatusCode
	}
	if lastStatus != http.StatusTooManyRequests {
		t.Fatalf("31º token inválido do mesmo IP: HTTP %d, esperava 429", lastStatus)
	}
	resp, err := http.Post(pubBase+"/mcp/token-invalido", "application/json", strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("outro IP afetado pelo bucket: HTTP %d, esperava 404", resp.StatusCode)
	}

	// --- DD-15: fs_write em L1 espera aprovação; relay corta em
	// 2s; aprovar depois não pode criar o arquivo.
	writeBody := `{"jsonrpc":"2.0","id":9,"method":"tools/call","params":{"name":"fs_write","arguments":{"path":"tarde.txt","mode":"overwrite","content":"executou"}}}`
	resp, err = http.Post(pubBase+"/mcp/"+sess.Token, "application/json", strings.NewReader(writeBody))
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusGatewayTimeout {
		t.Fatalf("esperava 504 do relay, obteve %d", resp.StatusCode)
	}
	// Clique tardio do dono (se a aprovação ainda existir).
	var approvalID string
	waitDeadline := time.Now().Add(5 * time.Second)
	for approvalID == "" && time.Now().Before(waitDeadline) {
		for _, line := range strings.Split(events.String(), "\n") {
			if !strings.Contains(line, `"approval.requested"`) {
				continue
			}
			var ev struct {
				Payload ipc.ApprovalRequestPayload `json:"payload"`
			}
			if json.Unmarshal([]byte(line), &ev) == nil && ev.Payload.ID != "" {
				approvalID = ev.Payload.ID
			}
		}
		if approvalID == "" {
			time.Sleep(10 * time.Millisecond)
		}
	}
	if approvalID == "" {
		t.Fatal("approval.requested não emitido")
	}
	_ = approvals.Decide(approvalID, ipc.DecisionAllowOnce, "")
	time.Sleep(400 * time.Millisecond)
	if _, err := os.Stat(filepath.Join(workDir, "tarde.txt")); !os.IsNotExist(err) {
		t.Fatalf("aprovação tardia executou (stat err=%v)", err)
	}
}
