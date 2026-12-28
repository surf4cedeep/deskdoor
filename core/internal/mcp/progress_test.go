package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"deskdoor/core/internal/approval"
	"deskdoor/core/internal/ipc"
	"deskdoor/core/internal/policy"
	"deskdoor/core/internal/session"
)

type progressFixture struct {
	url       string
	workspace string
	approvals *approval.Queue
	out       *safeBuffer
}

func newProgressFixture(t *testing.T) progressFixture {
	t.Helper()
	dir := t.TempDir()
	root, err := policy.ResolvePath(dir, dir)
	if err != nil {
		t.Fatal(err)
	}
	out := &safeBuffer{}
	emitter := ipc.NewEmitter(out)
	approvals := approval.NewQueue(emitter, 10*time.Second)
	sessions := session.NewManager(session.Hooks{
		OnRemoved: func(sessionID, _ string, _ int) { approvals.CancelSession(sessionID) },
	})
	t.Cleanup(sessions.Close)
	srv := NewServer(Config{
		Sessions:      sessions,
		Approvals:     approvals,
		Emitter:       emitter,
		DefaultShell:  "sh",
		NotifySession: func(*session.Session) {},
	})
	ts := httptest.NewServer(srv)
	t.Cleanup(ts.Close)
	sess, err := sessions.Create(ipc.SessionCreatePayload{
		Label:                "progress",
		WorkspaceRoot:        root,
		FreedomLevel:         ipc.FreedomGuarded,
		TTLMinutes:           30,
		ProtectedPathsLocked: true,
	}, root)
	if err != nil {
		t.Fatal(err)
	}
	return progressFixture{url: ts.URL + "/mcp/" + sess.Token, workspace: root, approvals: approvals, out: out}
}

func waitApprovalID(t *testing.T, out *safeBuffer) string {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		for _, line := range out.Lines() {
			if !strings.Contains(line, `"approval.requested"`) {
				continue
			}
			var ev struct {
				Payload ipc.ApprovalRequestPayload `json:"payload"`
			}
			if json.Unmarshal([]byte(line), &ev) == nil && ev.Payload.ID != "" {
				return ev.Payload.ID
			}
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("approval.requested não emitido")
	return ""
}

func toolCallRequest(ctx context.Context, url string, params map[string]any) *http.Request {
	raw, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      7,
		"method":  "tools/call",
		"params":  params,
	})
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	return req
}

// Regressão 28/12: aprovação demorada sem progresso fazia o cliente MCP
// cancelar antes do clique; o resultado se perdia com erro generico.
func TestToolsCallSSEProgressDuringDelayedApproval(t *testing.T) {
	old := toolProgressInterval
	toolProgressInterval = 20 * time.Millisecond
	t.Cleanup(func() { toolProgressInterval = old })

	fx := newProgressFixture(t)
	req := toolCallRequest(context.Background(), fx.url, map[string]any{
		"name":      "check_run",
		"arguments": map[string]any{"bin": "whoami"},
		"_meta":     map[string]any{"progressToken": "tok-progresso"},
	})
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("POST tools/call: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(resp.Header.Get("Content-Type"), "text/event-stream") {
		t.Fatalf("esperava SSE 200 imediato, obteve %d %q", resp.StatusCode, resp.Header.Get("Content-Type"))
	}

	approvalID := waitApprovalID(t, fx.out)
	reader := bufio.NewReader(resp.Body)
	progressEvents := 0
	var received strings.Builder
	// Lê progresso ANTES de aprovar: e o sinal que mantém o cliente vivo.
	for progressEvents < 2 {
		line, err := reader.ReadString('\n')
		if err != nil {
			t.Fatalf("stream fechou antes da aprovação: %v; recebido: %s", err, received.String())
		}
		received.WriteString(line)
		if strings.Contains(line, `"notifications/progress"`) {
			if !strings.Contains(line, `"progressToken":"tok-progresso"`) {
				t.Fatalf("progresso sem o token do cliente: %s", line)
			}
			progressEvents++
		}
		if strings.Contains(line, `"exit_code"`) {
			t.Fatalf("resultado chegou antes da aprovação: %s", received.String())
		}
	}

	// Atraso real do dono clicando, depois permite.
	time.Sleep(120 * time.Millisecond)
	if err := fx.approvals.Decide(approvalID, ipc.DecisionAllowOnce, ""); err != nil {
		t.Fatalf("Decide: %v", err)
	}
	rest, err := io.ReadAll(reader)
	if err != nil {
		t.Fatalf("ler resultado final: %v", err)
	}
	received.Write(rest)
	body := received.String()
	if !strings.Contains(body, `exit_code\":0`) {
		t.Fatalf("resultado final sem exit_code 0: %s", body)
	}
	if strings.Contains(body, "negado") {
		t.Fatalf("aprovação permitida não podia negar: %s", body)
	}
}

func TestToolsCallSSECancelDuringApprovalDoesNotExecute(t *testing.T) {
	old := toolProgressInterval
	toolProgressInterval = 20 * time.Millisecond
	t.Cleanup(func() { toolProgressInterval = old })

	fx := newProgressFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	// Sem progressToken: o sinal de vida é o comentário keepalive SSE.
	req := toolCallRequest(ctx, fx.url, map[string]any{
		"name": "fs_write",
		"arguments": map[string]any{
			"path":    "nao-deve-existir.txt",
			"mode":    "overwrite",
			"content": "executou",
		},
	})
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("POST tools/call: %v", err)
	}
	defer resp.Body.Close()
	if !strings.Contains(resp.Header.Get("Content-Type"), "text/event-stream") {
		t.Fatalf("esperava SSE, obteve %q", resp.Header.Get("Content-Type"))
	}
	approvalID := waitApprovalID(t, fx.out)

	// Primeiro byte é o keepalive imediato, antes de qualquer decisão.
	reader := bufio.NewReader(resp.Body)
	first, err := reader.ReadString('\n')
	if err != nil || !strings.Contains(first, "keepalive") {
		t.Fatalf("esperava keepalive imediato, obteve %q err=%v", first, err)
	}

	cancel()
	_, _ = io.ReadAll(reader)

	deadline := time.Now().Add(3 * time.Second)
	resolvedCancelled := false
	for time.Now().Before(deadline) && !resolvedCancelled {
		for _, line := range fx.out.Lines() {
			if strings.Contains(line, `"approval.resolved"`) && strings.Contains(line, `"cancelled"`) {
				resolvedCancelled = true
			}
		}
		time.Sleep(5 * time.Millisecond)
	}
	if !resolvedCancelled {
		t.Fatal("aprovação não resolveu cancelled após cancelamento do cliente")
	}
	if _, err := os.Stat(filepath.Join(fx.workspace, "nao-deve-existir.txt")); !os.IsNotExist(err) {
		t.Fatalf("ferramenta executou após cancelamento (stat err=%v)", err)
	}
	// Clique tardio do dono: erro explicito, nao sucesso silencioso.
	if err := fx.approvals.Decide(approvalID, ipc.DecisionAllowOnce, ""); err == nil {
		t.Fatal("Decide tardio devia retornar erro de aprovação expirada")
	}
}

// DD-15: teto de streams SSE simultâneos por token; acima dele, 429.
func TestSSEStreamCapPerToken(t *testing.T) {
	fx := newProgressFixture(t)
	var bodies []io.Closer
	defer func() {
		for _, b := range bodies {
			_ = b.Close()
		}
	}()
	open := func() *http.Response {
		req, _ := http.NewRequest(http.MethodGet, fx.url, nil)
		req.Header.Set("Accept", "text/event-stream")
		req.Header.Set("Mcp-Session-Id", "sess-test")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("GET SSE: %v", err)
		}
		bodies = append(bodies, resp.Body)
		return resp
	}
	for i := 0; i < maxSSEPerToken; i++ {
		resp := open()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("stream %d: HTTP %d, esperava 200", i, resp.StatusCode)
		}
		// Lê o ": connected" para garantir que o stream abriu.
		line, err := bufio.NewReader(resp.Body).ReadString('\n')
		if err != nil || !strings.Contains(line, "connected") {
			t.Fatalf("stream %d sem connected: %q %v", i, line, err)
		}
	}
	resp := open()
	if resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("stream acima do teto: HTTP %d, esperava 429", resp.StatusCode)
	}
}
