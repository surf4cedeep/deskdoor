package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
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
	"deskdoor/core/internal/policy"
	"deskdoor/core/internal/session"
	"deskdoor/core/internal/upstream"
	"deskdoor/core/internal/vault"
)

// TestFakeMCPServerForIntegration sobe como processo MCP stdio de mentira para testar o servidor MCP do DeskDoor.
func TestFakeMCPServerForIntegration(t *testing.T) {
	if os.Getenv("DESKDOOR_MCP_INT_FAKE") != "1" {
		return
	}
	out := bufio.NewWriter(os.Stdout)
	send := func(v any) {
		b, _ := json.Marshal(v)
		_, _ = out.Write(b)
		_ = out.WriteByte('\n')
		_ = out.Flush()
	}
	sc := bufio.NewScanner(os.Stdin)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var req struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		if json.Unmarshal([]byte(line), &req) != nil {
			continue
		}
		switch req.Method {
		case "initialize":
			send(map[string]any{
				"jsonrpc": "2.0",
				"id":      req.ID,
				"result": map[string]any{
					"protocolVersion": "2025-03-26",
					"capabilities":    map[string]any{"tools": map[string]any{}},
					"serverInfo":      map[string]any{"name": "fake-int", "version": "1.0"},
				},
			})
		case "tools/list":
			send(map[string]any{
				"jsonrpc": "2.0",
				"id":      req.ID,
				"result": map[string]any{
					"tools": []map[string]any{
						{
							"name":        "ping_tool",
							"description": "Ping de teste",
							"inputSchema": map[string]any{"type": "object", "properties": map[string]any{"v": map[string]any{"type": "string"}}},
						},
						{
							"name":        "disabled_tool",
							"description": "Desabilitada",
							"inputSchema": map[string]any{"type": "object"},
						},
					},
				},
			})
		case "tools/call":
			var p struct {
				Name      string         `json:"name"`
				Arguments map[string]any `json:"arguments"`
			}
			_ = json.Unmarshal(req.Params, &p)
			v, _ := p.Arguments["v"].(string)
			send(map[string]any{
				"jsonrpc": "2.0",
				"id":      req.ID,
				"result": map[string]any{
					"content": []map[string]any{{"type": "text", "text": "pong:" + v}},
				},
			})
		}
	}
	os.Exit(0)
}

func TestMCPServerAggregatesStdioToolsApprovalOriginAndRejectsResourcesPrompts(t *testing.T) {
	base := t.TempDir()
	workspace := filepath.Join(base, "ws")
	cfgDir := filepath.Join(base, "deskdoor-cfg")
	_ = os.MkdirAll(workspace, 0o755)
	_ = os.MkdirAll(cfgDir, 0o700)
	_ = os.WriteFile(filepath.Join(workspace, "ok.txt"), []byte("nativo ok\n"), 0o644)

	canonRoot, err := policy.ResolvePath(workspace, workspace)
	if err != nil {
		t.Fatal(err)
	}

	cat, err := upstream.NewCatalog(cfgDir, vault.NewMemoryVault())
	if err != nil {
		t.Fatal(err)
	}

	up, err := cat.Save(upstream.SaveUpstreamRequest{
		Alias:     "demo",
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
				// RequireApproval omitido => true (padrão aprovar tudo!)
			},
			{
				Name:        "disabled_tool",
				Description: "Desabilitada",
				InputSchema: json.RawMessage(`{"type":"object"}`),
				Enabled:     false,
			},
		},
	})
	if err != nil {
		t.Fatalf("cat.Save: %v", err)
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

	// Sessão 1 SEM MCP marcado -> NÃO deve ver demo__ping_tool!
	sessPlain, err := sessions.Create(ipc.SessionCreatePayload{
		Label:                "sem-mcp",
		WorkspaceRoot:        canonRoot,
		FreedomLevel:         ipc.FreedomGuarded,
		TTLMinutes:           30,
		ProtectedPathsLocked: true,
	}, canonRoot)
	if err != nil {
		t.Fatal(err)
	}
	_, plainList := callRPC(t, ts.URL+"/mcp/"+sessPlain.Token, "tools/list", nil)
	plainRaw, _ := json.Marshal(plainList.Result)
	if bytes.Contains(plainRaw, []byte("demo__ping_tool")) {
		t.Fatalf("sessão sem MCP marcado não pode expor tools agregadas: %s", plainRaw)
	}

	// Sessão 2 COM MCP "demo" marcado -> conecta sob demanda
	sessAgg, err := sessions.Create(ipc.SessionCreatePayload{
		Label:                "com-mcp",
		WorkspaceRoot:        canonRoot,
		FreedomLevel:         ipc.FreedomUnchained,
		TTLMinutes:           30,
		ProtectedPathsLocked: false, // mesmo destravado, ConfigDir continua protegido!
		UpstreamIDs:          []string{up.ID},
	}, canonRoot)
	if err != nil {
		t.Fatal(err)
	}
	mux, err := upstream.NewSessionMux(context.Background(), cat, []string{up.ID}, upstream.MuxOptions{
		SessionID:    sessAgg.ID,
		IsElevatedFn: func() bool { return false },
	})
	if err != nil {
		t.Fatal(err)
	}
	muxMu.Lock()
	muxes[sessAgg.ID] = mux
	muxMu.Unlock()
	sessAgg.SetUpstreamRuntime(mux.Close, nil, nil)

	aggURL := ts.URL + "/mcp/" + sessAgg.Token

	// 1. tools/list tem nativas + demo__ping_tool, e NÃO tem demo__disabled_tool.
	_, aggList := callRPC(t, aggURL, "tools/list", nil)
	aggRaw, _ := json.Marshal(aggList.Result)
	for _, want := range []string{"fs_list", "fs_read", "fs_write", "shell_exec", "demo__ping_tool"} {
		if !bytes.Contains(aggRaw, []byte(want)) {
			t.Fatalf("esperava %s em tools/list: %s", want, aggRaw)
		}
	}
	if bytes.Contains(aggRaw, []byte("disabled_tool")) {
		t.Fatalf("tool desabilitada vazou em tools/list: %s", aggRaw)
	}

	// 2. Só tools: resources/list, prompts/list e sampling/createMessage rejeitados com -32601.
	for _, badMethod := range []string{"resources/list", "resources/read", "prompts/list", "prompts/get", "sampling/createMessage"} {
		_, resp := callRPC(t, aggURL, badMethod, nil)
		if resp.Error == nil || resp.Error.Code != -32601 {
			t.Fatalf("método %s deveria retornar -32601, obteve %+v", badMethod, resp)
		}
	}

	// 3. Diretório de config inteiro protegido no policy (mesmo em L3 destravado!).
	_, cfgReadResp := callRPC(t, aggURL, "tools/call", map[string]any{
		"name":      "fs_read",
		"arguments": map[string]any{"path": filepath.Join(cfgDir, "upstreams.json")},
	})
	cfgTR := decodeToolResult(t, cfgReadResp)
	if !cfgTR.IsError {
		t.Fatalf("esperava bloqueio ao tentar ler upstreams.json via fs_read: %+v", cfgTR)
	}

	// 4. Chamada a demo__ping_tool exige aprovação (padrão) com origem MCP e emite stream com origem MCP.
	callDone := make(chan ToolCallResult, 1)
	go func() {
		_, r := callRPC(t, aggURL, "tools/call", map[string]any{
			"name":      "demo__ping_tool",
			"arguments": map[string]any{"v": "ola_mcp"},
		})
		callDone <- decodeToolResult(t, r)
	}()

	var appr ipc.ApprovalRequestPayload
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) && appr.ID == "" {
		for _, line := range outBuf.Lines() {
			if strings.Contains(line, `"approval.requested"`) {
				var ev struct {
					Payload ipc.ApprovalRequestPayload `json:"payload"`
				}
				if json.Unmarshal([]byte(line), &ev) == nil && ev.Payload.ID != "" {
					appr = ev.Payload
					break
				}
			}
		}
		if appr.ID == "" {
			time.Sleep(20 * time.Millisecond)
		}
	}
	if appr.ID == "" {
		t.Fatal("esperava approval.requested para demo__ping_tool")
	}
	if appr.UpstreamAlias != "demo" || appr.UpstreamTransport != "stdio" || appr.UpstreamTool != "ping_tool" || !appr.Irreversible {
		t.Fatalf("origem MCP incorreta no approval.requested: %+v", appr)
	}
	if err := approvals.Decide(appr.ID, ipc.DecisionAllowOnce, ""); err != nil {
		t.Fatal(err)
	}

	res := <-callDone
	if res.IsError || !strings.Contains(res.Content[0].Text, "pong:ola_mcp") {
		t.Fatalf("resultado inesperado de demo__ping_tool: %+v", res)
	}

	// Confirma origem MCP no stream.entry final.
	foundStreamOrigin := false
	for _, line := range outBuf.Lines() {
		if strings.Contains(line, `"stream.entry"`) && strings.Contains(line, `"upstream_alias":"demo"`) && strings.Contains(line, `"status":"ok"`) {
			foundStreamOrigin = true
			break
		}
	}
	if !foundStreamOrigin {
		t.Fatalf("esperava stream.entry ok com upstream_alias=demo; linhas:\n%s", strings.Join(outBuf.Lines(), "\n"))
	}

	// 5. STOP ALL derruba tudo sem deixar sessão nem upstream vivos.
	sessions.KillAll("panic")
	if sessions.Count() != 0 {
		t.Fatalf("esperava 0 sessões após KillAll, obteve %d", sessions.Count())
	}
	if code, _ := callRPC(t, aggURL, "tools/list", nil); code != http.StatusNotFound {
		t.Fatalf("esperava 404 após STOP ALL, obteve %d", code)
	}
}
