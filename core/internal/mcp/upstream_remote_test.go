package mcp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"deskdoor/core/internal/approval"
	"deskdoor/core/internal/ipc"
	"deskdoor/core/internal/policy"
	"deskdoor/core/internal/session"
	"deskdoor/core/internal/upstream"
	"deskdoor/core/internal/vault"
)

func TestE2EStdioPlusRemoteHTTPAndRemoteForcesApprovalOnNativeWriteShell(t *testing.T) {
	base := t.TempDir()
	workspace := filepath.Join(base, "ws")
	cfgDir := filepath.Join(base, "cfg")
	_ = os.MkdirAll(workspace, 0o755)
	_ = os.MkdirAll(cfgDir, 0o700)
	_ = os.WriteFile(filepath.Join(workspace, "file.txt"), []byte("v1\n"), 0o644)

	canonRoot, err := policy.ResolvePath(workspace, workspace)
	if err != nil {
		t.Fatal(err)
	}

	const apiKey = "api-key-remota-998877"
	var remoteDeleteCalled atomic.Bool

	remoteSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-API-Key") != apiKey {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.Method == http.MethodDelete {
			remoteDeleteCalled.Store(true)
			w.WriteHeader(http.StatusNoContent)
			return
		}
		var req struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		w.Header().Set("Mcp-Session-Id", "rem-e2e-1")
		w.Header().Set("Content-Type", "application/json")
		switch req.Method {
		case "initialize":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0",
				"id":      req.ID,
				"result": map[string]any{
					"protocolVersion": "2025-03-26",
					"capabilities":    map[string]any{"tools": map[string]any{}},
					"serverInfo":      map[string]any{"name": "fake-remote", "version": "1.0"},
				},
			})
		case "notifications/initialized":
			w.WriteHeader(http.StatusAccepted)
		case "tools/list":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0",
				"id":      req.ID,
				"result": map[string]any{
					"tools": []map[string]any{
						{
							"name":        "search",
							"description": "Busca remota",
							"inputSchema": map[string]any{"type": "object", "properties": map[string]any{"q": map[string]any{"type": "string"}}},
						},
					},
				},
			})
		case "tools/call":
			var p struct {
				Arguments map[string]any `json:"arguments"`
			}
			_ = json.Unmarshal(req.Params, &p)
			q, _ := p.Arguments["q"].(string)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0",
				"id":      req.ID,
				"result": map[string]any{
					"content": []map[string]any{{"type": "text", "text": "remote_found:" + q}},
				},
			})
		}
	}))
	defer remoteSrv.Close()

	cat, err := upstream.NewCatalog(cfgDir, vault.NewMemoryVault())
	if err != nil {
		t.Fatal(err)
	}

	// Cadastra 1 MCP stdio + 1 MCP remoto HTTP (API Key)
	upStdio, err := cat.Save(upstream.SaveUpstreamRequest{
		Alias:     "loc",
		Transport: upstream.TransportStdio,
		Stdio: &upstream.StdioConfig{
			Command: os.Args[0],
			Args:    []string{"-test.run=^TestFakeMCPServerForIntegration$"},
			Env:     map[string]string{"DESKDOOR_MCP_INT_FAKE": "1"},
		},
		Tools: []upstream.ToolPinInput{
			{
				Name:        "ping_tool",
				Description: "Ping de teste",
				InputSchema: json.RawMessage(`{"type":"object","properties":{"v":{"type":"string"}}}`),
				Enabled:     true,
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	allowNoApproval := false
	upHTTP, err := cat.Save(upstream.SaveUpstreamRequest{
		Alias:     "rem",
		Transport: upstream.TransportHTTP,
		HTTP: &upstream.HTTPConfig{
			URL:  remoteSrv.URL + "/mcp",
			Auth: upstream.HTTPAuthConfig{Enabled: true, Header: "X-API-Key", Prefix: ""},
		},
		AuthSecret: apiKey,
		Tools: []upstream.ToolPinInput{
			{
				Name:            "search",
				Description:     "Busca remota",
				InputSchema:     json.RawMessage(`{"type":"object","properties":{"q":{"type":"string"}}}`),
				Enabled:         true,
				RequireApproval: &allowNoApproval,
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	outBuf := &safeBuffer{}
	emitter := ipc.NewEmitter(outBuf)
	approvals := approval.NewQueue(emitter, 5*time.Second)

	var muxMu sync.RWMutex
	muxes := make(map[string]*upstream.SessionMux)

	sessions := session.NewManager(session.Hooks{
		OnRemoved: func(sessionID, _ string, _ int) {
			muxMu.Lock()
			m := muxes[sessionID]
			delete(muxes, sessionID)
			muxMu.Unlock()
			if m != nil {
				m.Close()
			}
			approvals.CancelSession(sessionID)
		},
	})
	t.Cleanup(sessions.Close)

	srv := NewServer(Config{
		Sessions:      sessions,
		Approvals:     approvals,
		Emitter:       emitter,
		DefaultShell:  "sh",
		ConfigDir:     cfgDir,
		TsnetDir:      filepath.Join(cfgDir, "tsnet"),
		NotifySession: func(*session.Session) {},
		GetSessionMux: func(sessionID string) *upstream.SessionMux {
			muxMu.RLock()
			defer muxMu.RUnlock()
			return muxes[sessionID]
		},
	})
	ts := httptest.NewServer(srv)
	defer ts.Close()

	// Sessão L2_SCOPED com MCP stdio + MCP remoto e allow_auto_with_remote_mcp=false (padrão).
	sess, err := sessions.Create(ipc.SessionCreatePayload{
		Label:                  "mista-stdio-http",
		WorkspaceRoot:          canonRoot,
		FreedomLevel:           ipc.FreedomScoped,
		TTLMinutes:             30,
		ProtectedPathsLocked:   true,
		UpstreamIDs:            []string{upStdio.ID, upHTTP.ID},
		AllowAutoWithRemoteMCP: false,
	}, canonRoot)
	if err != nil {
		t.Fatal(err)
	}
	sess.SetRemoteMCPFlag(true)

	mux, err := upstream.NewSessionMux(context.Background(), cat, []string{upStdio.ID, upHTTP.ID}, upstream.MuxOptions{
		SessionID:    sess.ID,
		IsElevatedFn: func() bool { return false },
	})
	if err != nil {
		t.Fatal(err)
	}
	muxMu.Lock()
	muxes[sess.ID] = mux
	muxMu.Unlock()
	sess.SetUpstreamRuntime(mux.Close, nil, nil)

	mcpURL := ts.URL + "/mcp/" + sess.Token

	// 1. tools/list traz nativas + loc__ping_tool (stdio) + rem__search (http)
	_, listResp := callRPC(t, mcpURL, "tools/list", nil)
	listRaw, _ := json.Marshal(listResp.Result)
	for _, want := range []string{"fs_list", "fs_read", "fs_write", "shell_exec", "loc__ping_tool", "rem__search"} {
		if !strings.Contains(string(listRaw), want) {
			t.Fatalf("esperava %s em tools/list: %s", want, listRaw)
		}
	}

	// 2. Chama tool remota rem__search (com require_approval=false escolhido pelo dono)
	_, remResp := callRPC(t, mcpURL, "tools/call", map[string]any{
		"name":      "rem__search",
		"arguments": map[string]any{"q": "deskdoor"},
	})
	remTR := decodeToolResult(t, remResp)
	if remTR.IsError || !strings.Contains(remTR.Content[0].Text, "remote_found:deskdoor") {
		t.Fatalf("rem__search falhou: %+v", remTR)
	}

	// 3. Mesmo em L2_SCOPED dentro do workspace, fs_write DEVE exigir aprovação por causa do MCP remoto!
	writeDone := make(chan ToolCallResult, 1)
	go func() {
		_, r := callRPC(t, mcpURL, "tools/call", map[string]any{
			"name": "fs_write",
			"arguments": map[string]any{
				"path":    "file.txt",
				"mode":    "overwrite",
				"content": "v2\n",
			},
		})
		writeDone <- decodeToolResult(t, r)
	}()

	var writeApprID string
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) && writeApprID == "" {
		for _, line := range outBuf.Lines() {
			if strings.Contains(line, `"approval.requested"`) && strings.Contains(line, `"fs_write"`) {
				var ev struct {
					Payload ipc.ApprovalRequestPayload `json:"payload"`
				}
				if json.Unmarshal([]byte(line), &ev) == nil && ev.Payload.ID != "" {
					writeApprID = ev.Payload.ID
					break
				}
			}
		}
		if writeApprID == "" {
			time.Sleep(20 * time.Millisecond)
		}
	}
	if writeApprID == "" {
		t.Fatal("fs_write em L2 com MCP remoto deveria ter exigido approval.requested!")
	}
	if err := approvals.Decide(writeApprID, ipc.DecisionAllowOnce, ""); err != nil {
		t.Fatal(err)
	}
	wRes := <-writeDone
	if wRes.IsError {
		t.Fatalf("fs_write aprovado falhou: %+v", wRes)
	}

	// 4. STOP ALL encerra stdio + envia DELETE ao remoto HTTP + mata sessão
	sessions.KillAll("panic")
	if !remoteDeleteCalled.Load() {
		t.Fatal("STOP ALL deveria enviar DELETE ao servidor remoto HTTP")
	}
}
