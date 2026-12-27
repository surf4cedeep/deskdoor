package relay

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"deskdoor/core/internal/approval"
	"deskdoor/core/internal/ipc"
	"deskdoor/core/internal/mcp"
	"deskdoor/core/internal/session"
)

func TestValidateRelayURLRejectsRemoteHTTP(t *testing.T) {
	if _, err := ValidateRelayURL("https://relay.deskdoor.example/"); err != nil {
		t.Fatalf("HTTPS válido rejeitado: %v", err)
	}
	if _, err := ValidateRelayURL("http://127.0.0.1:8080"); err != nil {
		t.Fatalf("HTTP loopback rejeitado: %v", err)
	}
	if _, err := ValidateRelayURL("http://relay.deskdoor.example"); err == nil {
		t.Fatal("HTTP remoto deveria ser rejeitado")
	}
}

func TestRelayEndToEndMCPHandshakeAndInstantTeardown(t *testing.T) {
	relaySrv := NewServer(ServerConfig{
		PollTimeout: 2 * time.Second,
		CallTimeout: 10 * time.Second,
	})
	defer relaySrv.Close()
	relayHTTP := httptest.NewServer(relaySrv)
	defer relayHTTP.Close()

	workDir := t.TempDir()
	var events bytes.Buffer
	emitter := ipc.NewEmitter(&events)
	sessions := session.NewManager(session.Hooks{})
	defer sessions.Close()

	sess, err := sessions.Create(ipc.SessionCreatePayload{
		Label:                "relay-e2e",
		WorkspaceRoot:        workDir,
		FreedomLevel:         ipc.FreedomRead,
		TTLMinutes:           5,
		ProtectedPathsLocked: true,
	}, workDir)
	if err != nil {
		t.Fatal(err)
	}

	mcpSrv := mcp.NewServer(mcp.Config{
		Sessions:      sessions,
		Approvals:     approval.NewQueue(emitter, time.Minute),
		Emitter:       emitter,
		NotifySession: func(*session.Session) {},
	})

	cli, err := NewClient(relayHTTP.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	pubBase, err := cli.Start(context.Background(), mcpSrv)
	if err != nil {
		t.Fatalf("cli.Start: %v", err)
	}
	if !strings.HasPrefix(pubBase, relayHTTP.URL+"/t/") {
		t.Fatalf("publicBaseURL inesperado: %s", pubBase)
	}

	// 1. Handshake MCP initialize através do relay
	initBody := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"relay-test","version":"1.0"}}}`
	resp, err := http.Post(pubBase+"/mcp/"+sess.Token, "application/json", strings.NewReader(initBody))
	if err != nil {
		t.Fatalf("POST initialize via relay: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("esperava 200 em initialize via relay, obteve %d", resp.StatusCode)
	}
	var rpcResp struct {
		Result map[string]any `json:"result"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&rpcResp); err != nil {
		t.Fatal(err)
	}
	if rpcResp.Result["protocolVersion"] != "2025-06-18" {
		t.Fatalf("protocolVersion inesperado via relay: %+v", rpcResp.Result)
	}

	// 2. Fechou a porta, parou tudo: após cli.Close(), URL pública responde 404 imediatamente.
	if err := cli.Close(); err != nil {
		t.Fatalf("cli.Close: %v", err)
	}
	afterResp, err := http.Post(pubBase+"/mcp/"+sess.Token, "application/json", strings.NewReader(initBody))
	if err != nil {
		t.Fatalf("POST após Close: %v", err)
	}
	_ = afterResp.Body.Close()
	if afterResp.StatusCode != http.StatusNotFound {
		t.Fatalf("esperava 404 após fechar túnel relay, obteve %d", afterResp.StatusCode)
	}
}
