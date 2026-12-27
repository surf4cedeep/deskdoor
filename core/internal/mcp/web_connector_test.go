package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"deskdoor/core/internal/approval"
	"deskdoor/core/internal/ipc"
	"deskdoor/core/internal/session"
)

func TestMCPWebConnectorHandshakeAndDiscovery(t *testing.T) {
	workDir := t.TempDir()
	var events bytes.Buffer
	emitter := ipc.NewEmitter(&events)
	sessions := session.NewManager(session.Hooks{})
	defer sessions.Close()
	approvals := approval.NewQueue(emitter, time.Minute)

	sess, err := sessions.Create(ipc.SessionCreatePayload{
		Label:                "web-connector-test",
		WorkspaceRoot:        workDir,
		FreedomLevel:         ipc.FreedomRead,
		TTLMinutes:           5,
		ProtectedPathsLocked: true,
	}, workDir)
	if err != nil {
		t.Fatalf("sessions.Create: %v", err)
	}

	srv := NewServer(Config{
		Sessions:      sessions,
		Approvals:     approvals,
		Emitter:       emitter,
		DefaultShell:  "powershell.exe",
		ConfigDir:     t.TempDir(),
		NotifySession: func(*session.Session) {},
	})
	ts := httptest.NewServer(srv)
	defer ts.Close()

	mcpURL := ts.URL + "/mcp/" + sess.Token

	// 1. OAuth discovery probes retornam 404 limpo + JSON + CORS sem alerta de segurança.
	for _, p := range []string{
		"/.well-known/oauth-protected-resource",
		"/.well-known/oauth-protected-resource/mcp/" + sess.Token,
		"/.well-known/oauth-authorization-server",
		"/.well-known/openid-configuration",
	} {
		resp, err := http.Get(ts.URL + p)
		if err != nil {
			t.Fatalf("GET %s: %v", p, err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusNotFound {
			t.Fatalf("GET %s status=%d, esperava 404", p, resp.StatusCode)
		}
		if resp.Header.Get("Access-Control-Allow-Origin") != "*" {
			t.Fatalf("GET %s sem header CORS", p)
		}
		if !strings.Contains(resp.Header.Get("Content-Type"), "application/json") || !strings.Contains(string(body), "OAuth is not required") {
			t.Fatalf("GET %s corpo/content-type inesperado: %q %q", p, resp.Header.Get("Content-Type"), string(body))
		}
	}
	if strings.Contains(events.String(), "security_alert") {
		t.Fatalf("sondas /.well-known/* não devem disparar security_alert: %s", events.String())
	}

	// 2. CORS preflight OPTIONS no endpoint MCP.
	optReq, _ := http.NewRequest(http.MethodOptions, mcpURL, nil)
	optReq.Header.Set("Origin", "https://claude.ai")
	optResp, err := http.DefaultClient.Do(optReq)
	if err != nil {
		t.Fatalf("OPTIONS /mcp: %v", err)
	}
	optResp.Body.Close()
	if optResp.StatusCode != http.StatusNoContent {
		t.Fatalf("OPTIONS status=%d, esperava 204", optResp.StatusCode)
	}
	if !strings.Contains(optResp.Header.Get("Access-Control-Allow-Headers"), "MCP-Protocol-Version") {
		t.Fatalf("OPTIONS sem MCP-Protocol-Version em Allow-Headers: %q", optResp.Header.Get("Access-Control-Allow-Headers"))
	}

	// 3. HEAD reachability probe.
	headReq, _ := http.NewRequest(http.MethodHead, mcpURL, nil)
	headResp, err := http.DefaultClient.Do(headReq)
	if err != nil {
		t.Fatalf("HEAD /mcp: %v", err)
	}
	headResp.Body.Close()
	if headResp.StatusCode != http.StatusOK || headResp.Header.Get("Mcp-Session-Id") != sess.ID {
		t.Fatalf("HEAD status=%d sid=%q", headResp.StatusCode, headResp.Header.Get("Mcp-Session-Id"))
	}

	// 4. GET inicial (sem Mcp-Session-Id) retorna 405 limpo com Allow.
	getInitResp, err := http.Get(mcpURL)
	if err != nil {
		t.Fatalf("GET /mcp: %v", err)
	}
	getInitResp.Body.Close()
	if getInitResp.StatusCode != http.StatusMethodNotAllowed || !strings.Contains(getInitResp.Header.Get("Allow"), "POST") {
		t.Fatalf("GET sem sessão status=%d allow=%q", getInitResp.StatusCode, getInitResp.Header.Get("Allow"))
	}

	// 5. POST initialize com negociação protocolVersion 2025-06-18.
	initBody := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"claude","version":"1.0"}}}`
	initReq, _ := http.NewRequest(http.MethodPost, mcpURL, strings.NewReader(initBody))
	initReq.Header.Set("Content-Type", "application/json")
	initReq.Header.Set("Accept", "application/json, text/event-stream")
	initResp, err := http.DefaultClient.Do(initReq)
	if err != nil {
		t.Fatalf("POST initialize: %v", err)
	}
	rawInit, _ := io.ReadAll(initResp.Body)
	initResp.Body.Close()
	if initResp.StatusCode != http.StatusOK {
		t.Fatalf("initialize status=%d body=%s", initResp.StatusCode, string(rawInit))
	}
	if initResp.Header.Get("Mcp-Session-Id") != sess.ID {
		t.Fatalf("Mcp-Session-Id=%q, esperava %q", initResp.Header.Get("Mcp-Session-Id"), sess.ID)
	}
	if initResp.Header.Get("MCP-Protocol-Version") != "2025-06-18" {
		t.Fatalf("MCP-Protocol-Version=%q, esperava 2025-06-18", initResp.Header.Get("MCP-Protocol-Version"))
	}
	var initParsed struct {
		Result struct {
			ProtocolVersion string `json:"protocolVersion"`
		} `json:"result"`
	}
	if err := json.Unmarshal(rawInit, &initParsed); err != nil || initParsed.Result.ProtocolVersion != "2025-06-18" {
		t.Fatalf("initialize body inesperado: %s", string(rawInit))
	}

	// 6. POST notifications/initialized com trailing slash -> 202 + Mcp-Session-Id.
	notifReq, _ := http.NewRequest(http.MethodPost, mcpURL+"/", strings.NewReader(`{"jsonrpc":"2.0","method":"notifications/initialized"}`))
	notifReq.Header.Set("Content-Type", "application/json")
	notifResp, err := http.DefaultClient.Do(notifReq)
	if err != nil {
		t.Fatalf("POST notifications/initialized: %v", err)
	}
	notifResp.Body.Close()
	if notifResp.StatusCode != http.StatusAccepted || notifResp.Header.Get("Mcp-Session-Id") != sess.ID {
		t.Fatalf("notification status=%d sid=%q", notifResp.StatusCode, notifResp.Header.Get("Mcp-Session-Id"))
	}

	// 7. POST tools/list com Accept: text/event-stream exclusivo -> responde SSE válido.
	ssePostReq, _ := http.NewRequest(http.MethodPost, mcpURL, strings.NewReader(`{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}}`))
	ssePostReq.Header.Set("Content-Type", "application/json")
	ssePostReq.Header.Set("Accept", "text/event-stream")
	ssePostResp, err := http.DefaultClient.Do(ssePostReq)
	if err != nil {
		t.Fatalf("POST tools/list SSE: %v", err)
	}
	rawSSE, _ := io.ReadAll(ssePostResp.Body)
	ssePostResp.Body.Close()
	if ssePostResp.StatusCode != http.StatusOK || !strings.Contains(ssePostResp.Header.Get("Content-Type"), "text/event-stream") {
		t.Fatalf("POST SSE status=%d ct=%q body=%s", ssePostResp.StatusCode, ssePostResp.Header.Get("Content-Type"), string(rawSSE))
	}
	if !strings.Contains(string(rawSSE), "event: message\ndata: ") || !strings.Contains(string(rawSSE), `"fs_list"`) {
		t.Fatalf("payload SSE inesperado: %s", string(rawSSE))
	}

	// 8. POST JSON-RPC batch array -> responde array com respostas apenas dos itens com id.
	batchReq, _ := http.NewRequest(http.MethodPost, mcpURL, strings.NewReader(`[{"jsonrpc":"2.0","id":10,"method":"ping"},{"jsonrpc":"2.0","method":"notifications/initialized"}]`))
	batchReq.Header.Set("Content-Type", "application/json")
	batchResp, err := http.DefaultClient.Do(batchReq)
	if err != nil {
		t.Fatalf("POST batch: %v", err)
	}
	rawBatch, _ := io.ReadAll(batchResp.Body)
	batchResp.Body.Close()
	var batchOut []rpcResponse
	if err := json.Unmarshal(rawBatch, &batchOut); err != nil || len(batchOut) != 1 || string(batchOut[0].ID) != "10" {
		t.Fatalf("batch inesperado: err=%v body=%s", err, string(rawBatch))
	}

	// 9. GET SSE pós-initialize (com Mcp-Session-Id + Accept: text/event-stream) abre stream e encerra no cancel.
	sseCtx, cancelSSE := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancelSSE()
	getSSEReq, _ := http.NewRequestWithContext(sseCtx, http.MethodGet, mcpURL, nil)
	getSSEReq.Header.Set("Accept", "text/event-stream")
	getSSEReq.Header.Set("Mcp-Session-Id", sess.ID)
	getSSEResp, err := http.DefaultClient.Do(getSSEReq)
	if err != nil {
		t.Fatalf("GET SSE: %v", err)
	}
	if getSSEResp.StatusCode != http.StatusOK || !strings.Contains(getSSEResp.Header.Get("Content-Type"), "text/event-stream") {
		getSSEResp.Body.Close()
		t.Fatalf("GET SSE status=%d ct=%q", getSSEResp.StatusCode, getSSEResp.Header.Get("Content-Type"))
	}
	line, err := bufio.NewReader(getSSEResp.Body).ReadString('\n')
	cancelSSE()
	getSSEResp.Body.Close()
	if err != nil || !strings.Contains(line, ": connected") {
		t.Fatalf("primeira linha GET SSE inesperada: line=%q err=%v", line, err)
	}

	// 10. DELETE -> 204 e token inválido -> 404.
	delReq, _ := http.NewRequest(http.MethodDelete, mcpURL, nil)
	delResp, err := http.DefaultClient.Do(delReq)
	if err != nil {
		t.Fatalf("DELETE /mcp: %v", err)
	}
	delResp.Body.Close()
	if delResp.StatusCode != http.StatusNoContent {
		t.Fatalf("DELETE status=%d, esperava 204", delResp.StatusCode)
	}

	badResp, err := http.Post(ts.URL+"/mcp/token_invalido", "application/json", strings.NewReader(`{}`))
	if err != nil {
		t.Fatalf("POST invalid token: %v", err)
	}
	badResp.Body.Close()
	if badResp.StatusCode != http.StatusNotFound {
		t.Fatalf("token inválido status=%d, esperava 404", badResp.StatusCode)
	}
}
