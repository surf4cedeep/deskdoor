package mcp

import (
	"bytes"
	"encoding/json"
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

func TestOutputDLPRedactsFSReadAndShellExecOverHTTP(t *testing.T) {
	ws := t.TempDir()
	ghTok := "ghp_" + strings.Repeat("Xy91", 9)
	tsKey := "tskey-auth-k987654321CNTRL-0123456789abcdef"
	pgURL := "postgres://svc:UltraSecret99@db.local:5432/prod"

	samplePath := filepath.Join(ws, "config_notes.txt")
	sampleContent := strings.Join([]string{
		"host=localhost",
		"github=" + ghTok,
		"tailscale=" + tsKey,
		"database=" + pgURL,
	}, "\n")
	if err := os.WriteFile(samplePath, []byte(sampleContent), 0o600); err != nil {
		t.Fatal(err)
	}

	canonWS, err := policy.ResolvePath(ws, ws)
	if err != nil {
		t.Fatal(err)
	}
	mgr := session.NewManager(session.Hooks{})
	t.Cleanup(mgr.Close)

	sess, err := mgr.Create(ipc.SessionCreatePayload{
		Label:                "dlp-e2e",
		WorkspaceRoot:        canonWS,
		FreedomLevel:         ipc.FreedomUnchained, // L3: foco é DLP; L2 shell agora pede aprovação
		TTLMinutes:           30,
		ProtectedPathsLocked: true,
	}, canonWS)
	if err != nil {
		t.Fatal(err)
	}

	var events bytes.Buffer
	emitter := ipc.NewEmitter(&events)
	srv := NewServer(Config{
		Sessions:      mgr,
		Approvals:     approval.NewQueue(emitter, time.Minute),
		Emitter:       emitter,
		NotifySession: func(*session.Session) {},
	})
	ts := httptest.NewServer(srv)
	defer ts.Close()

	call := func(name string, args map[string]any) map[string]any {
		t.Helper()
		body, _ := json.Marshal(map[string]any{
			"jsonrpc": "2.0",
			"id":      1,
			"method":  "tools/call",
			"params": map[string]any{
				"name":      name,
				"arguments": args,
			},
		})
		resp, err := http.Post(ts.URL+"/mcp/"+sess.Token, "application/json", bytes.NewReader(body))
		if err != nil {
			t.Fatalf("POST %s: %v", name, err)
		}
		defer resp.Body.Close()
		var rpc struct {
			Result ToolCallResult `json:"result"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&rpc); err != nil {
			t.Fatalf("decode %s: %v", name, err)
		}
		if rpc.Result.IsError || len(rpc.Result.Content) == 0 {
			t.Fatalf("%s retornou erro inesperado: %+v", name, rpc.Result)
		}
		var out map[string]any
		if err := json.Unmarshal([]byte(rpc.Result.Content[0].Text), &out); err != nil {
			t.Fatalf("unmarshal content %s: %v", name, err)
		}
		return out
	}

	// 1. fs_read deve redigir todos os segredos e sinalizar dlp_redacted
	readOut := call("fs_read", map[string]any{"path": "config_notes.txt"})
	content, _ := readOut["content"].(string)
	for _, secret := range []string{ghTok, tsKey, "UltraSecret99"} {
		if strings.Contains(content, secret) {
			t.Fatalf("fs_read vazou segredo %q: %s", secret, content)
		}
	}
	if !strings.Contains(content, "[REDACTED:GITHUB_TOKEN]") ||
		!strings.Contains(content, "[REDACTED:TAILSCALE_KEY]") ||
		!strings.Contains(content, "[REDACTED:URL_CREDENTIAL]") {
		t.Fatalf("fs_read não aplicou marcadores REDACTED esperados: %s", content)
	}
	if n, ok := readOut["dlp_redacted"].(float64); !ok || n < 3 {
		t.Fatalf("esperava dlp_redacted >= 3 em fs_read, obteve %v", readOut["dlp_redacted"])
	}

	// 2. shell_exec imprimindo segredo no stdout deve redigir antes de devolver ao cliente
	shellOut := call("shell_exec", map[string]any{
		"command": "echo " + ghTok,
	})
	stdout, _ := shellOut["stdout"].(string)
	if strings.Contains(stdout, ghTok) {
		t.Fatalf("shell_exec vazou token no stdout: %s", stdout)
	}
	if !strings.Contains(stdout, "[REDACTED:GITHUB_TOKEN]") {
		t.Fatalf("shell_exec não redigiu token no stdout: %s", stdout)
	}
	if n, ok := shellOut["dlp_redacted"].(float64); !ok || n < 1 {
		t.Fatalf("esperava dlp_redacted >= 1 em shell_exec, obteve %v", shellOut["dlp_redacted"])
	}

	// 3. Stream IPC emitido para a UI também não pode conter nenhum segredo e deve indicar DLP
	streamLog := events.String()
	for _, secret := range []string{ghTok, tsKey, "UltraSecret99"} {
		if strings.Contains(streamLog, secret) {
			t.Fatalf("stream IPC vazou segredo %q: %s", secret, streamLog)
		}
	}
	if !strings.Contains(streamLog, "DLP:") {
		t.Fatalf("esperava indicação DLP no stream IPC: %s", streamLog)
	}
}
