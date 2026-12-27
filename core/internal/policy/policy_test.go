package policy

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"deskdoor/core/internal/ipc"
	"deskdoor/core/internal/session"
)

func newTestSession(t *testing.T, workspace string, level ipc.FreedomLevel, locked bool) *session.Session {
	t.Helper()
	canon, err := ResolvePath(workspace, workspace)
	if err != nil {
		t.Fatalf("ResolvePath(workspace): %v", err)
	}
	mgr := session.NewManager(session.Hooks{})
	t.Cleanup(mgr.Close)

	s, err := mgr.Create(ipc.SessionCreatePayload{
		Label:                "test",
		WorkspaceRoot:        canon,
		FreedomLevel:         level,
		TTLMinutes:           30,
		ProtectedPathsLocked: locked,
	}, canon)
	if err != nil {
		t.Fatalf("mgr.Create: %v", err)
	}
	return s
}

func TestResolvePathAndSymlinkEscape(t *testing.T) {
	base := t.TempDir()
	workspace := filepath.Join(base, "workspace")
	outside := filepath.Join(base, "outside")
	if err := os.MkdirAll(workspace, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(outside, 0o755); err != nil {
		t.Fatal(err)
	}

	secretFile := filepath.Join(outside, "secret.txt")
	if err := os.WriteFile(secretFile, []byte("top-secret"), 0o600); err != nil {
		t.Fatal(err)
	}

	s := newTestSession(t, workspace, ipc.FreedomRead, true)

	// 1. Escape por path traversal (../outside/secret.txt)
	traversed, err := ResolvePath(s.WorkspaceRoot, filepath.Join("..", "outside", "secret.txt"))
	if err != nil {
		t.Fatalf("ResolvePath traversal: %v", err)
	}
	res := Evaluate(EvalRequest{Session: s, Tool: ipc.ToolFSRead, Path: traversed})
	if res.Action != ActionDeny || !res.OutsideWorkspace {
		t.Fatalf("esperava ActionDeny + OutsideWorkspace para traversal, obteve %+v", res)
	}

	// 2. Escape por symlink dentro do workspace apontando para fora
	linkDir := filepath.Join(workspace, "escape_link")
	if err := os.Symlink(outside, linkDir); err != nil {
		if runtime.GOOS == "windows" {
			t.Skipf("os.Symlink requer Modo Desenvolvedor ou Admin no Windows: %v", err)
		}
		t.Fatalf("os.Symlink: %v", err)
	}

	// Arquivo existente via symlink
	viaLink, err := ResolvePath(s.WorkspaceRoot, filepath.Join("escape_link", "secret.txt"))
	if err != nil {
		t.Fatalf("ResolvePath via symlink: %v", err)
	}
	res = Evaluate(EvalRequest{Session: s, Tool: ipc.ToolFSRead, Path: viaLink})
	if res.Action != ActionDeny || !res.OutsideWorkspace {
		t.Fatalf("esperava ActionDeny + OutsideWorkspace para symlink existente, obteve %+v", res)
	}

	// Arquivo ainda inexistente dentro de diretório symlinked (criação nova)
	newViaLink, err := ResolvePath(s.WorkspaceRoot, filepath.Join("escape_link", "sub", "novo.txt"))
	if err != nil {
		t.Fatalf("ResolvePath arquivo novo via symlink: %v", err)
	}
	if IsWithin(s.WorkspaceRoot, newViaLink) {
		t.Fatalf("arquivo novo sob symlink externo não pode ser considerado dentro do workspace: %s", newViaLink)
	}
}

func TestProtectedPathsBlockedEvenInL3(t *testing.T) {
	base := t.TempDir()
	workspace := filepath.Join(base, "repo")
	tsnetDir := filepath.Join(base, "tsnet-state")
	if err := os.MkdirAll(workspace, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(tsnetDir, 0o700); err != nil {
		t.Fatal(err)
	}

	// L3_UNCHAINED com protected_paths_locked=true ainda deve bloquear segredos e estado do tsnet.
	lockedSess := newTestSession(t, workspace, ipc.FreedomUnchained, true)

	cases := []string{
		filepath.Join(lockedSess.WorkspaceRoot, ".env"),
		filepath.Join(lockedSess.WorkspaceRoot, ".env.production"),
		filepath.Join(lockedSess.WorkspaceRoot, "certs", "private.key"),
		filepath.Join(tsnetDir, "tailscaled.state"),
	}

	for _, p := range cases {
		canon, err := ResolvePath(lockedSess.WorkspaceRoot, p)
		if err != nil {
			t.Fatalf("ResolvePath(%s): %v", p, err)
		}
		res := Evaluate(EvalRequest{
			Session:  lockedSess,
			Tool:     ipc.ToolFSRead,
			Path:     canon,
			TsnetDir: tsnetDir,
		})
		if res.Action != ActionDeny {
			t.Errorf("esperava ActionDeny para caminho protegido %s em L3 travado, obteve %+v", p, res)
		}
	}

	// Com protected_paths_locked=false em L3, .env volta a ser permitido.
	unlockedSess := newTestSession(t, workspace, ipc.FreedomUnchained, false)
	envPath, _ := ResolvePath(unlockedSess.WorkspaceRoot, ".env")
	res := Evaluate(EvalRequest{
		Session:  unlockedSess,
		Tool:     ipc.ToolFSRead,
		Path:     envPath,
		TsnetDir: tsnetDir,
	})
	if res.Action != ActionAllow {
		t.Fatalf("esperava ActionAllow após destravar protected_paths em L3, obteve %+v", res)
	}
}

func TestEvaluateMatrixAndAllowlist(t *testing.T) {
	base := t.TempDir()
	workspace := filepath.Join(base, "proj")
	outside := filepath.Join(base, "other")
	_ = os.MkdirAll(workspace, 0o755)
	_ = os.MkdirAll(outside, 0o755)

	inFile, _ := ResolvePath(workspace, "main.go")
	outFile, _ := ResolvePath(outside, "notes.txt")

	tests := []struct {
		name  string
		level ipc.FreedomLevel
		tool  ipc.ToolName
		path  string
		cmd   string
		allow string
		want  Action
	}{
		{"L0 read inside", ipc.FreedomRead, ipc.ToolFSRead, inFile, "", "", ActionAllow},
		{"L0 write inside", ipc.FreedomRead, ipc.ToolFSWrite, inFile, "", "", ActionDeny},
		{"L0 shell blocked", ipc.FreedomRead, ipc.ToolShellExec, workspace, "ls", "", ActionDeny},
		{"L1 write needs approval", ipc.FreedomGuarded, ipc.ToolFSWrite, inFile, "", "", ActionApprove},
		{"L1 shell needs approval", ipc.FreedomGuarded, ipc.ToolShellExec, workspace, "pytest -q", "", ActionApprove},
		{"L1 shell matches allowlist", ipc.FreedomGuarded, ipc.ToolShellExec, workspace, "pytest -q", "pytest *", ActionAllow},
		{"L1 shell outside ignores allowlist", ipc.FreedomGuarded, ipc.ToolShellExec, outside, "pytest -q", "pytest *", ActionApprove},
		{"L2 write inside allowed", ipc.FreedomScoped, ipc.ToolFSWrite, inFile, "", "", ActionAllow},
		{"L2 write outside needs approval", ipc.FreedomScoped, ipc.ToolFSWrite, outFile, "", "", ActionApprove},
		{"L2 shell inside allowed", ipc.FreedomScoped, ipc.ToolShellExec, workspace, "go test ./...", "", ActionAllow},
		{"L2 shell outside needs approval", ipc.FreedomScoped, ipc.ToolShellExec, outside, "go test ./...", "", ActionApprove},
		{"L3 shell outside allowed", ipc.FreedomUnchained, ipc.ToolShellExec, outside, "whoami", "", ActionAllow},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s := newTestSession(t, workspace, tc.level, true)
			if tc.allow != "" {
				s.AddAllowPattern(tc.allow)
			}
			target, _ := ResolvePath(s.WorkspaceRoot, tc.path)
			got := Evaluate(EvalRequest{
				Session: s,
				Tool:    tc.tool,
				Path:    target,
				Command: tc.cmd,
			})
			if got.Action != tc.want {
				t.Fatalf("got %v, want %v (reason=%q)", got.Action, tc.want, got.Reason)
			}
		})
	}
}

func TestWindowsUNCBlocked(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("teste específico de caminhos UNC no Windows")
	}
	if _, err := ResolvePath(t.TempDir(), `\\servidor\share\arquivo.txt`); err == nil {
		t.Fatal("esperava erro ao tentar resolver caminho UNC no Windows")
	}
}
