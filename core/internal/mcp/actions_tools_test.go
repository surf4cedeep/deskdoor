package mcp

import (
	"encoding/json"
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

func TestCompactSoloAndNewTools(t *testing.T) {
	dir := t.TempDir()
	canon, err := policy.ResolvePath(dir, dir)
	if err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(canon, "a.txt"), []byte("alpha\n"), 0644)
	_ = os.WriteFile(filepath.Join(canon, "b.txt"), []byte("beta\n"), 0644)

	emitter := ipc.NewEmitter(&safeBuffer{})
	approvals := approval.NewQueue(emitter, 5*time.Second)
	sessions := session.NewManager(session.Hooks{})
	t.Cleanup(sessions.Close)
	srv := NewServer(Config{Sessions: sessions, Approvals: approvals, Emitter: emitter, DefaultShell: "sh", NotifySession: func(*session.Session) {}})
	ts := httptest.NewServer(srv)
	defer ts.Close()

	sess, err := sessions.Create(ipc.SessionCreatePayload{
		Label: "compact", WorkspaceRoot: canon, FreedomLevel: ipc.FreedomScoped,
		TTLMinutes: 30, ProtectedPathsLocked: true, CompactTools: true, MultiAI: false,
	}, canon)
	if err != nil {
		t.Fatal(err)
	}
	url := ts.URL + "/mcp/" + sess.Token
	_, listResp := callRPC(t, url, "tools/list", nil)
	raw, _ := json.Marshal(listResp.Result)
	for _, want := range []string{"deskdoor_read", "deskdoor_act"} {
		if !strings.Contains(string(raw), want) {
			t.Fatalf("compacto sem %s: %s", want, raw)
		}
	}
	for _, banned := range []string{`"name":"fs_read"`, `"name":"blackboard_read"`, "session_handoff"} {
		if strings.Contains(string(raw), banned) {
			t.Fatalf("compacto solo vazou %s: %s", banned, raw)
		}
	}
	// batch de leitura
	_, resp := callRPC(t, url, "tools/call", map[string]any{
		"name": "deskdoor_read",
		"arguments": map[string]any{"batch": []any{
			map[string]any{"action": "fs_glob", "params": map[string]any{"pattern": "*.txt"}},
			map[string]any{"action": "fs_read", "params": map[string]any{"files": []any{
				map[string]any{"path": "a.txt"}, map[string]any{"path": "b.txt"},
			}}},
		}},
	})
	tr := decodeToolResult(t, resp)
	if tr.IsError || !strings.Contains(tr.Content[0].Text, "alpha") || !strings.Contains(tr.Content[0].Text, "beta") {
		t.Fatalf("batch: %+v", tr)
	}
	// patch via deskdoor_act
	_, resp = callRPC(t, url, "tools/call", map[string]any{
		"name": "deskdoor_act",
		"arguments": map[string]any{"action": "fs_patch", "params": map[string]any{
			"files": []any{map[string]any{"path": "a.txt", "edits": []any{
				map[string]any{"old_text": "alpha", "new_text": "ALPHA"},
			}}},
		}},
	})
	tr = decodeToolResult(t, resp)
	if tr.IsError {
		t.Fatalf("patch compacto: %+v", tr)
	}
	b, _ := os.ReadFile(filepath.Join(canon, "a.txt"))
	if string(b) != "ALPHA\n" {
		t.Fatalf("patch não aplicou: %q", b)
	}
	// ação de escrita via deskdoor_read é recusada com assinatura
	_, resp = callRPC(t, url, "tools/call", map[string]any{
		"name":      "deskdoor_read",
		"arguments": map[string]any{"action": "shell_exec", "params": map[string]any{"command": "echo x"}},
	})
	tr = decodeToolResult(t, resp)
	if !tr.IsError {
		t.Fatal("shell via deskdoor_read devia falhar")
	}
}
