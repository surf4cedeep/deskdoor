package mcp

import (
	"bytes"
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
	"deskdoor/core/internal/executor"
	"deskdoor/core/internal/ipc"
	"deskdoor/core/internal/policy"
	"deskdoor/core/internal/session"
)

type safeBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *safeBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *safeBuffer) Lines() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	raw := strings.TrimSpace(b.buf.String())
	if raw == "" {
		return nil
	}
	return strings.Split(raw, "\n")
}

func callRPC(t *testing.T, url string, method string, params any) (int, rpcResponse) {
	t.Helper()
	payload := map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  method,
	}
	if params != nil {
		payload["params"] = params
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.Post(url, "application/json", bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("POST %s: %v", url, err)
	}
	defer resp.Body.Close()

	var out rpcResponse
	if resp.StatusCode == http.StatusOK {
		if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
			t.Fatalf("decode rpcResponse: %v", err)
		}
	}
	return resp.StatusCode, out
}

func decodeToolResult(t *testing.T, resp rpcResponse) ToolCallResult {
	t.Helper()
	if resp.Error != nil {
		t.Fatalf("unexpected RPC error: %+v", resp.Error)
	}
	raw, err := json.Marshal(resp.Result)
	if err != nil {
		t.Fatal(err)
	}
	var tr ToolCallResult
	if err := json.Unmarshal(raw, &tr); err != nil {
		t.Fatal(err)
	}
	return tr
}

func TestMCPToolsApprovalProtectedPathsAndAutoSleep(t *testing.T) {
	dir := t.TempDir()
	canonRoot, err := policy.ResolvePath(dir, dir)
	if err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(canonRoot, ".env"), []byte("SECRET_KEY=xyz\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(canonRoot, "hello.txt"), []byte("ola mundo\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	outBuf := &safeBuffer{}
	emitter := ipc.NewEmitter(outBuf)
	approvals := approval.NewQueue(emitter, 5*time.Second)

	autoSleepTriggered := make(chan struct{}, 1)
	sessions := session.NewManager(session.Hooks{
		OnRemoved: func(sessionID, _ string, remaining int) {
			approvals.CancelSession(sessionID)
			if remaining == 0 {
				select {
				case autoSleepTriggered <- struct{}{}:
				default:
				}
			}
		},
	})
	t.Cleanup(sessions.Close)

	srv := NewServer(Config{
		Sessions:      sessions,
		Approvals:     approvals,
		Emitter:       emitter,
		DefaultShell:  "sh",
		TsnetDir:      filepath.Join(canonRoot, ".tsnet-state"),
		NotifySession: func(*session.Session) {},
	})
	ts := httptest.NewServer(srv)
	defer ts.Close()

	// 1. Rota inválida ou token inexistente deve devolver 404 seco
	badResp, err := http.Post(ts.URL+"/mcp/dd_invalido", "application/json", strings.NewReader(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	badResp.Body.Close()
	if badResp.StatusCode != http.StatusNotFound {
		t.Fatalf("esperava 404 para token inválido, obteve %d", badResp.StatusCode)
	}

	sess, err := sessions.Create(ipc.SessionCreatePayload{
		Label:                "mcp-e2e",
		WorkspaceRoot:        canonRoot,
		FreedomLevel:         ipc.FreedomGuarded,
		TTLMinutes:           30,
		ProtectedPathsLocked: true,
	}, canonRoot)
	if err != nil {
		t.Fatal(err)
	}
	mcpURL := ts.URL + "/mcp/" + sess.Token

	// 2. initialize + tools/list
	code, initResp := callRPC(t, mcpURL, "initialize", nil)
	if code != http.StatusOK || initResp.Error != nil {
		t.Fatalf("initialize falhou: code=%d resp=%+v", code, initResp)
	}
	_, listResp := callRPC(t, mcpURL, "tools/list", nil)
	rawList, _ := json.Marshal(listResp.Result)
	for _, want := range []string{"fs_list", "fs_read", "fs_write", "shell_exec"} {
		if !bytes.Contains(rawList, []byte(want)) {
			t.Fatalf("tool %s ausente em tools/list: %s", want, rawList)
		}
	}

	// 3. fs_list e fs_read permitidos dentro do workspace em L1_GUARDED
	_, readResp := callRPC(t, mcpURL, "tools/call", map[string]any{
		"name":      "fs_read",
		"arguments": map[string]any{"path": "hello.txt"},
	})
	tr := decodeToolResult(t, readResp)
	if tr.IsError || !strings.Contains(tr.Content[0].Text, "ola mundo") {
		t.Fatalf("fs_read falhou: %+v", tr)
	}

	// 4. protected_paths bloqueia leitura e escrita em .env sem vazar conteúdo via replace
	_, envWriteResp := callRPC(t, mcpURL, "tools/call", map[string]any{
		"name": "fs_write",
		"arguments": map[string]any{
			"path":     ".env",
			"mode":     "replace",
			"old_text": "NAO_EXISTE",
			"content":  "X",
		},
	})
	envTR := decodeToolResult(t, envWriteResp)
	if !envTR.IsError || !strings.Contains(envTR.Content[0].Text, "negada") {
		t.Fatalf("esperava bloqueio direto de política em .env, obteve: %+v", envTR)
	}

	// 5. Aprovação bloqueante em fs_write + undo snapshot
	writeDone := make(chan ToolCallResult, 1)
	go func() {
		_, r := callRPC(t, mcpURL, "tools/call", map[string]any{
			"name": "fs_write",
			"arguments": map[string]any{
				"path":     "hello.txt",
				"mode":     "replace",
				"old_text": "mundo",
				"content":  "deskdoor",
			},
		})
		writeDone <- decodeToolResult(t, r)
	}()

	// Localiza o evento approval.requested emitido em NDJSON e aprova 1x
	var approvalID string
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) && approvalID == "" {
		for _, line := range outBuf.Lines() {
			if strings.Contains(line, `"approval.requested"`) {
				var ev struct {
					Payload ipc.ApprovalRequestPayload `json:"payload"`
				}
				if json.Unmarshal([]byte(line), &ev) == nil && ev.Payload.ID != "" {
					approvalID = ev.Payload.ID
					break
				}
			}
		}
		if approvalID == "" {
			time.Sleep(20 * time.Millisecond)
		}
	}
	if approvalID == "" {
		t.Fatal("approval.requested não foi emitido no stream NDJSON")
	}

	if err := approvals.Decide(approvalID, ipc.DecisionAllowOnce, ""); err != nil {
		t.Fatalf("approvals.Decide: %v", err)
	}

	wRes := <-writeDone
	if wRes.IsError {
		t.Fatalf("fs_write aprovado falhou: %+v", wRes)
	}
	updated, _ := os.ReadFile(filepath.Join(canonRoot, "hello.txt"))
	if string(updated) != "ola deskdoor\n" {
		t.Fatalf("conteúdo inesperado após fs_write: %q", string(updated))
	}

	// Confere reversão via snapshot em RAM
	var writeEntryID string
	for _, line := range outBuf.Lines() {
		if strings.Contains(line, `"stream.entry"`) && strings.Contains(line, `"reversible":true`) {
			var ev struct {
				Payload ipc.StreamEntryPayload `json:"payload"`
			}
			if json.Unmarshal([]byte(line), &ev) == nil {
				writeEntryID = ev.Payload.ID
			}
		}
	}
	if writeEntryID == "" {
		t.Fatal("entry_id reversível não encontrado")
	}
	if _, err := executor.RevertWrite(sess, writeEntryID); err != nil {
		t.Fatalf("RevertWrite: %v", err)
	}
	restored, _ := os.ReadFile(filepath.Join(canonRoot, "hello.txt"))
	if string(restored) != "ola mundo\n" {
		t.Fatalf("conteúdo após undo divergiu: %q", string(restored))
	}

	// 6. Encerrar última sessão dispara hook de Auto-Sleep (remaining == 0)
	if err := sessions.Kill(sess.ID, "killed"); err != nil {
		t.Fatalf("sessions.Kill: %v", err)
	}
	select {
	case <-autoSleepTriggered:
	case <-time.After(time.Second):
		t.Fatal("auto-sleep não disparou ao encerrar última sessão")
	}
}

func TestMCPTTLZeroNeverExpiresAndFiniteTTLExpires(t *testing.T) {
	dir := t.TempDir()
	canonRoot, err := policy.ResolvePath(dir, dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(canonRoot, "ping.txt"), []byte("ok\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	var (
		clockMu sync.Mutex
		now     = time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	)
	nowFn := func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return now
	}
	advance := func(d time.Duration) {
		clockMu.Lock()
		now = now.Add(d)
		clockMu.Unlock()
	}

	outBuf := &safeBuffer{}
	emitter := ipc.NewEmitter(outBuf)
	approvals := approval.NewQueue(emitter, 5*time.Second)
	expiredCh := make(chan string, 4)

	sessions := session.NewManagerWithOptions(session.Hooks{
		OnRemoved: func(sessionID, reason string, _ int) {
			approvals.CancelSession(sessionID)
			expiredCh <- sessionID + ":" + reason
		},
	}, 15*time.Millisecond, nowFn)
	t.Cleanup(sessions.Close)

	srv := NewServer(Config{
		Sessions:      sessions,
		Approvals:     approvals,
		Emitter:       emitter,
		DefaultShell:  "sh",
		TsnetDir:      filepath.Join(canonRoot, ".tsnet-state"),
		NotifySession: func(*session.Session) {},
	})
	ts := httptest.NewServer(srv)
	defer ts.Close()

	// Sessão L3 sem limite (TTL=0)
	infSess, err := sessions.Create(ipc.SessionCreatePayload{
		Label:                "l3-infinita",
		WorkspaceRoot:        canonRoot,
		FreedomLevel:         ipc.FreedomUnchained,
		TTLMinutes:           0,
		TTLUnlimited:         true,
		ProtectedPathsLocked: true,
	}, canonRoot)
	if err != nil {
		t.Fatalf("Create(L3, TTL=0) falhou: %v", err)
	}

	// Sessão com TTL finito (1 min)
	finSess, err := sessions.Create(ipc.SessionCreatePayload{
		Label:                "l1-finita",
		WorkspaceRoot:        canonRoot,
		FreedomLevel:         ipc.FreedomGuarded,
		TTLMinutes:           1,
		ProtectedPathsLocked: true,
	}, canonRoot)
	if err != nil {
		t.Fatalf("Create(L1, TTL=1) falhou: %v", err)
	}

	infURL := ts.URL + "/mcp/" + infSess.Token
	finURL := ts.URL + "/mcp/" + finSess.Token

	// Ambas respondem antes do vencimento
	if code, resp := callRPC(t, infURL, "initialize", nil); code != http.StatusOK || resp.Error != nil {
		t.Fatalf("sessão TTL=0 falhou antes do avanço: code=%d resp=%+v", code, resp)
	}
	if code, resp := callRPC(t, finURL, "initialize", nil); code != http.StatusOK || resp.Error != nil {
		t.Fatalf("sessão TTL=1 falhou antes do avanço: code=%d resp=%+v", code, resp)
	}

	// Avança 2 horas: sessão finita expira e vira 404; sessão TTL=0 continua 200 OK.
	advance(2 * time.Hour)

	select {
	case ev := <-expiredCh:
		if ev != finSess.ID+":expired" {
			t.Fatalf("evento de expiração inesperado: %s", ev)
		}
	case <-time.After(1 * time.Second):
		t.Fatal("sessão com TTL finito não foi removida ao expirar")
	}

	if code, _ := callRPC(t, finURL, "initialize", nil); code != http.StatusNotFound {
		t.Fatalf("esperava 404 para sessão expirada, obteve %d", code)
	}
	code, readResp := callRPC(t, infURL, "tools/call", map[string]any{
		"name":      "fs_read",
		"arguments": map[string]any{"path": "ping.txt"},
	})
	if code != http.StatusOK {
		t.Fatalf("sessão L3 TTL=0 deveria continuar ativa (200), obteve %d", code)
	}
	tr := decodeToolResult(t, readResp)
	if tr.IsError || !strings.Contains(tr.Content[0].Text, "ok") {
		t.Fatalf("fs_read na sessão L3 TTL=0 falhou: %+v", tr)
	}
}
