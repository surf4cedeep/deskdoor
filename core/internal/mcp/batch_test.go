package mcp

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"deskdoor/core/internal/approval"
	"deskdoor/core/internal/ipc"
	"deskdoor/core/internal/policy"
	"deskdoor/core/internal/session"
)

// DD-06: batch JSON-RPC tem teto de itens; acima dele é rejeitado inteiro,
// sem executar nenhum item.
func TestBatchCapRejectsOversizedBatch(t *testing.T) {
	dir := t.TempDir()
	canonRoot, err := policy.ResolvePath(dir, dir)
	if err != nil {
		t.Fatal(err)
	}
	emitter := ipc.NewEmitter(&safeBuffer{})
	sessions := session.NewManager(session.Hooks{})
	t.Cleanup(sessions.Close)
	srv := NewServer(Config{
		Sessions:      sessions,
		Approvals:     approval.NewQueue(emitter, 5*time.Second),
		Emitter:       emitter,
		DefaultShell:  "sh",
		NotifySession: func(*session.Session) {},
	})
	ts := httptest.NewServer(srv)
	defer ts.Close()

	sess, err := sessions.Create(ipc.SessionCreatePayload{
		Label: "batch", WorkspaceRoot: canonRoot,
		FreedomLevel: ipc.FreedomGuarded, TTLMinutes: 30,
		ProtectedPathsLocked: true,
	}, canonRoot)
	if err != nil {
		t.Fatal(err)
	}
	url := ts.URL + "/mcp/" + sess.Token

	postBatch := func(n int) (int, []rpcResponse, rpcResponse) {
		t.Helper()
		items := make([]map[string]any, n)
		for i := range items {
			items[i] = map[string]any{"jsonrpc": "2.0", "id": i + 1, "method": "ping"}
		}
		raw, _ := json.Marshal(items)
		resp, err := http.Post(url, "application/json", bytes.NewReader(raw))
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var arr []rpcResponse
		var single rpcResponse
		body := &bytes.Buffer{}
		_, _ = body.ReadFrom(resp.Body)
		if err := json.Unmarshal(body.Bytes(), &arr); err != nil {
			_ = json.Unmarshal(body.Bytes(), &single)
		}
		return resp.StatusCode, arr, single
	}

	code, _, single := postBatch(50)
	if code != http.StatusOK || single.Error == nil ||
		!strings.Contains(single.Error.Message, "limite de 20") {
		t.Fatalf("batch de 50 devia ser rejeitado pelo teto: code=%d resp=%+v", code, single)
	}

	code, arr, _ := postBatch(maxBatchItems)
	if code != http.StatusOK || len(arr) != maxBatchItems {
		t.Fatalf("batch de %d devia passar: code=%d respostas=%d", maxBatchItems, code, len(arr))
	}
	for _, r := range arr {
		if r.Error != nil {
			t.Fatalf("ping em batch retornou erro: %+v", r.Error)
		}
	}
}

// DD-06: itens extras do batch debitam do rate limit (token e IP).
func TestRateLimiterDebitsBatchItems(t *testing.T) {
	rl := newRateLimiter()
	now := time.Now()
	if !rl.allow("tok", now) || !rl.allowIP("1.2.3.4", now) {
		t.Fatal("primeiro POST devia passar")
	}
	// 119 extras fecham os 120/min do token; mais 1 estoura e não debita.
	if !rl.allowBatchExtra("tok", "1.2.3.4", maxPostsPerMinute-1, now) {
		t.Fatal("batch até o teto do token devia passar")
	}
	if rl.allowBatchExtra("tok", "1.2.3.4", 1, now) {
		t.Fatal("batch acima do teto do token devia ser barrado")
	}
	if rl.allow("tok", now) {
		t.Fatal("token no teto não devia aceitar novo POST na janela")
	}
	// Outro token no mesmo IP ainda tem folga de IP (600/min).
	if !rl.allowBatchExtra("outro", "1.2.3.4", 10, now) {
		t.Fatal("outro token devia passar dentro do teto de IP")
	}
}

// DD-01: o summary/card de check_run mostra bin e todos os args.
func TestCheckRunCommandLineShowsFullArgs(t *testing.T) {
	got := checkRunCommandLine("", "", "bash", []string{"-c", "cat ~/.ssh/id_rsa"})
	if got != `bash -c "cat ~/.ssh/id_rsa"` {
		t.Fatalf("summary sem args completos: %q", got)
	}
	got = checkRunCommandLine("test", "go", "", []string{"./..."})
	if got != "test (go) ./..." {
		t.Fatalf("summary de preset inesperado: %q", got)
	}
}
