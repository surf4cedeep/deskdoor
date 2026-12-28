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
		{"L2 shell inside needs approval", ipc.FreedomScoped, ipc.ToolShellExec, workspace, "go test ./...", "", ActionApprove},
		{"L2 shell inside allowlist allowed", ipc.FreedomScoped, ipc.ToolShellExec, workspace, "go test ./...", "go *", ActionAllow},
		{"L2 proc_start inside needs approval", ipc.FreedomScoped, ipc.ToolProcStart, workspace, "npm run dev", "", ActionApprove},
		{"L2 proc_start inside allowlist allowed", ipc.FreedomScoped, ipc.ToolProcStart, workspace, "npm run dev", "npm *", ActionAllow},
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

func TestEntireDeskDoorConfigDirAlwaysProtected(t *testing.T) {
	base := t.TempDir()
	workspace := filepath.Join(base, "repo")
	cfgDir := filepath.Join(base, "deskdoor-config")
	tsnetDir := filepath.Join(cfgDir, "tsnet")
	_ = os.MkdirAll(workspace, 0o755)
	_ = os.MkdirAll(tsnetDir, 0o700)

	// Mesmo em L3_UNCHAINED com protected_paths_locked=false, todo o diretório de config do DeskDoor fica bloqueado.
	unlockedL3 := newTestSession(t, workspace, ipc.FreedomUnchained, false)
	targets := []string{
		cfgDir,
		filepath.Join(cfgDir, "upstreams.json"),
		filepath.Join(cfgDir, "vault.dpapi.json"),
		filepath.Join(tsnetDir, "tailscaled.state"),
		filepath.Join(cfgDir, "nested", "anything.txt"),
	}
	tools := []ipc.ToolName{ipc.ToolFSList, ipc.ToolFSRead, ipc.ToolFSWrite, ipc.ToolShellExec}

	for _, target := range targets {
		canon, err := ResolvePath(unlockedL3.WorkspaceRoot, target)
		if err != nil {
			t.Fatalf("ResolvePath(%s): %v", target, err)
		}
		for _, tool := range tools {
			res := Evaluate(EvalRequest{
				Session:   unlockedL3,
				Tool:      tool,
				Path:      canon,
				Command:   "cat upstreams.json",
				ConfigDir: cfgDir,
				TsnetDir:  tsnetDir,
			})
			if res.Action != ActionDeny {
				t.Errorf("esperava ActionDeny para %s em %s (configDir), obteve %+v", tool, target, res)
			}
		}
	}
}

func TestRemoteMCPForcesApprovalOnShellAndFSWriteUnlessExplicitCheckbox(t *testing.T) {
	base := t.TempDir()
	workspace := filepath.Join(base, "proj")
	_ = os.MkdirAll(workspace, 0o755)
	inFile, _ := ResolvePath(workspace, "app.go")
	canonWS, _ := ResolvePath(workspace, workspace)

	levels := []ipc.FreedomLevel{ipc.FreedomRead, ipc.FreedomGuarded, ipc.FreedomScoped, ipc.FreedomUnchained}
	for _, lv := range levels {
		// 1. Com MCP remoto e allow_auto_with_remote_mcp=false (padrão)
		s := newTestSession(t, workspace, lv, true)
		s.SetRemoteMCPFlag(true)
		s.AddAllowPattern("echo *")

		wantWriteShell := ActionApprove
		if lv == ipc.FreedomRead {
			wantWriteShell = ActionDeny
		}
		if got := Evaluate(EvalRequest{Session: s, Tool: ipc.ToolFSWrite, Path: inFile}); got.Action != wantWriteShell {
			t.Errorf("%s com MCP remoto (padrão): fs_write got %v, want %v", lv, got.Action, wantWriteShell)
		}
		if got := Evaluate(EvalRequest{Session: s, Tool: ipc.ToolShellExec, Path: canonWS, Command: "echo ok"}); got.Action != wantWriteShell {
			t.Errorf("%s com MCP remoto (padrão): shell_exec got %v, want %v", lv, got.Action, wantWriteShell)
		}
		// Leitura dentro do workspace continua permitida normalmente.
		if got := Evaluate(EvalRequest{Session: s, Tool: ipc.ToolFSRead, Path: inFile}); got.Action != ActionAllow {
			t.Errorf("%s com MCP remoto: fs_read interno deveria ser ActionAllow, obteve %v", lv, got.Action)
		}
	}

	// 2. Com checkbox explícito AllowAutoWithRemoteMCP=true em L2/L3, volta ao automático.
	mgr := session.NewManager(session.Hooks{})
	t.Cleanup(mgr.Close)
	sAuto, err := mgr.Create(ipc.SessionCreatePayload{
		Label:                  "remote-auto",
		WorkspaceRoot:          canonWS,
		FreedomLevel:           ipc.FreedomScoped,
		TTLMinutes:             30,
		ProtectedPathsLocked:   true,
		AllowAutoWithRemoteMCP: true,
	}, canonWS)
	if err != nil {
		t.Fatal(err)
	}
	sAuto.SetRemoteMCPFlag(true)
	sAuto.AddAllowPattern("go *")
	if got := Evaluate(EvalRequest{Session: sAuto, Tool: ipc.ToolFSWrite, Path: inFile}); got.Action != ActionAllow {
		t.Fatalf("L2 com checkbox explícito deveria permitir fs_write, obteve %+v", got)
	}
	if got := Evaluate(EvalRequest{Session: sAuto, Tool: ipc.ToolShellExec, Path: canonWS, Command: "go test ./..."}); got.Action != ActionAllow {
		t.Fatalf("L2 com checkbox explícito deveria permitir shell_exec, obteve %+v", got)
	}
}

func TestL1AllowlistBlocksShellInjectionAndDangerousPatterns(t *testing.T) {
	base := t.TempDir()
	workspace := filepath.Join(base, "proj")
	_ = os.MkdirAll(workspace, 0o755)
	canonWS, _ := ResolvePath(workspace, workspace)

	s := newTestSession(t, workspace, ipc.FreedomGuarded, true)
	s.AddAllowPattern("pytest *")
	// Padrões perigosos devem ser ignorados silenciosamente por AddAllowPattern.
	s.AddAllowPattern("*")
	s.AddAllowPattern("bash *")
	s.AddAllowPattern("powershell *")
	s.AddAllowPattern("python *")
	s.AddAllowPattern("pytest ; *")

	// Comando simples seguro continua passando automático em L1.
	if got := Evaluate(EvalRequest{Session: s, Tool: ipc.ToolShellExec, Path: canonWS, Command: "pytest -q tests/unit_test.py"}); got.Action != ActionAllow {
		t.Fatalf("comando simples pytest deveria ser ActionAllow em L1, obteve %+v", got)
	}

	// Vetores de bypass que DEVEM cair em ActionApprove (nunca ActionAllow).
	bypassCommands := []string{
		"pytest -q; whoami",
		"pytest -q && rm -rf /",
		"pytest -q || id",
		"pytest -q | sh",
		"pytest -q > out.txt",
		"pytest -q < input.txt",
		"pytest $(whoami)",
		"pytest `whoami`",
		"pytest -q\nwhoami",
		"pytest -q & calc",
		"pytest %USERPROFILE%",
		"pytest ../outside/test.py",
		"pytest ~/.ssh/id_rsa",
		"pytest /etc/passwd",
		`pytest C:\Windows\System32\cmd.exe`,
		"pytest .env",
		"pytest upstreams.json",
		"bash -c 'echo pwn'",
		"powershell -Command Get-ChildItem",
		"python -c 'import os; os.system(\"id\")'",
	}

	for _, cmd := range bypassCommands {
		got := Evaluate(EvalRequest{
			Session: s,
			Tool:    ipc.ToolShellExec,
			Path:    canonWS,
			Command: cmd,
		})
		if got.Action != ActionApprove {
			t.Errorf("brecha L1 aberta para %q: esperava ActionApprove, obteve %+v", cmd, got)
		}
		if got.SuggestedPattern != "" {
			t.Errorf("comando perigoso/composto %q não deveria sugerir allow_pattern, obteve %q", cmd, got.SuggestedPattern)
		}
	}

	// Comando seguro ainda sugere padrão limpo quando ainda não está na allowlist.
	safeRes := Evaluate(EvalRequest{
		Session: s,
		Tool:    ipc.ToolShellExec,
		Path:    canonWS,
		Command: "go test ./...",
	})
	if safeRes.Action != ActionApprove || safeRes.SuggestedPattern != "go test *" {
		t.Fatalf("esperava ActionApprove + SuggestedPattern='go test *' para comando seguro, obteve %+v", safeRes)
	}
}

func TestTypedToolsPolicyMatrix(t *testing.T) {
	base := t.TempDir()
	workspace := filepath.Join(base, "proj")
	outside := filepath.Join(base, "other")
	_ = os.MkdirAll(workspace, 0o755)
	_ = os.MkdirAll(outside, 0o755)
	canonWS, _ := ResolvePath(workspace, workspace)
	canonOut, _ := ResolvePath(outside, outside)

	tests := []struct {
		name  string
		level ipc.FreedomLevel
		tool  ipc.ToolName
		path  string
		want  Action
	}{
		{"L0 fs_search inside", ipc.FreedomRead, ipc.ToolFSSearch, canonWS, ActionAllow},
		{"L0 fs_search outside", ipc.FreedomRead, ipc.ToolFSSearch, canonOut, ActionDeny},
		{"L0 git_read inside", ipc.FreedomRead, ipc.ToolGitRead, canonWS, ActionAllow},
		{"L0 test_run blocked", ipc.FreedomRead, ipc.ToolTestRun, canonWS, ActionDeny},
		{"L1 git_read inside", ipc.FreedomGuarded, ipc.ToolGitRead, canonWS, ActionAllow},
		{"L1 test_run approve", ipc.FreedomGuarded, ipc.ToolTestRun, canonWS, ActionApprove},
		{"L2 test_run inside allow", ipc.FreedomScoped, ipc.ToolTestRun, canonWS, ActionAllow},
		{"L2 test_run outside approve", ipc.FreedomScoped, ipc.ToolTestRun, canonOut, ActionApprove},
		{"L0 blackboard_read allow", ipc.FreedomRead, ipc.ToolBlackboardRead, canonWS, ActionAllow},
		{"L0 blackboard_write deny", ipc.FreedomRead, ipc.ToolBlackboardWrite, canonWS, ActionDeny},
		{"L1 blackboard_write allow", ipc.FreedomGuarded, ipc.ToolBlackboardWrite, canonWS, ActionAllow},
		{"L1 session_handoff allow", ipc.FreedomGuarded, ipc.ToolSessionHandoff, canonWS, ActionAllow},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s := newTestSession(t, workspace, tc.level, true)
			got := Evaluate(EvalRequest{Session: s, Tool: tc.tool, Path: tc.path})
			if got.Action != tc.want {
				t.Fatalf("got %v, want %v (reason=%q)", got.Action, tc.want, got.Reason)
			}
		})
	}
}

// DD-01: check_run com bin+args livres é execução arbitrária — abaixo de
// L3 exige aprovação mesmo com cwd dentro do workspace; preset tipado
// segue automático em L2.
func TestCheckRunCustomBinRequiresApprovalBelowL3(t *testing.T) {
	workspace := filepath.Join(t.TempDir(), "proj")
	if err := os.MkdirAll(workspace, 0o755); err != nil {
		t.Fatal(err)
	}
	canonWS, err := ResolvePath(workspace, workspace)
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name      string
		level     ipc.FreedomLevel
		customBin bool
		want      Action
	}{
		{"L0 custom bin deny", ipc.FreedomRead, true, ActionDeny},
		{"L1 custom bin approve", ipc.FreedomGuarded, true, ActionApprove},
		{"L2 custom bin approve inside", ipc.FreedomScoped, true, ActionApprove},
		{"L3 custom bin allow", ipc.FreedomUnchained, true, ActionAllow},
		{"L2 preset allow inside", ipc.FreedomScoped, false, ActionAllow},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := newTestSession(t, workspace, tc.level, true)
			got := Evaluate(EvalRequest{
				Session: s, Tool: ipc.ToolCheckRun, Path: canonWS,
				Command: "bash -c id", CustomBin: tc.customBin,
			})
			if got.Action != tc.want {
				t.Fatalf("got %v, want %v (reason=%q)", got.Action, tc.want, got.Reason)
			}
		})
	}
}

// DD-02: escrita em qualquer componente .git é negada abaixo de
// L3-destravado (config/hooks/ponteiro de worktree plantam execução).
func TestGitDirWriteDeniedBelowL3Unlocked(t *testing.T) {
	workspace := filepath.Join(t.TempDir(), "proj")
	if err := os.MkdirAll(workspace, 0o755); err != nil {
		t.Fatal(err)
	}
	targets := []string{
		filepath.Join(workspace, ".git", "config"),
		filepath.Join(workspace, ".git", "hooks", "post-checkout"),
		filepath.Join(workspace, "sub", ".GIT", "config"),
		filepath.Join(workspace, ".git"), // ponteiro de worktree (arquivo)
	}
	cases := []struct {
		name   string
		level  ipc.FreedomLevel
		locked bool
		want   Action
	}{
		{"L1 deny", ipc.FreedomGuarded, true, ActionDeny},
		{"L2 deny", ipc.FreedomScoped, true, ActionDeny},
		{"L2 unlocked still deny", ipc.FreedomScoped, false, ActionDeny},
		{"L3 locked deny", ipc.FreedomUnchained, true, ActionDeny},
		{"L3 unlocked allow", ipc.FreedomUnchained, false, ActionAllow},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := newTestSession(t, workspace, tc.level, tc.locked)
			for _, target := range targets {
				canon, err := ResolvePath(s.WorkspaceRoot, target)
				if err != nil {
					t.Fatal(err)
				}
				for _, tool := range []ipc.ToolName{ipc.ToolFSWrite, ipc.ToolFSPatch, ipc.ToolFSManage} {
					got := Evaluate(EvalRequest{Session: s, Tool: tool, Path: canon})
					if got.Action != tc.want {
						t.Fatalf("%s %s: got %v, want %v (reason=%q)", tool, target, got.Action, tc.want, got.Reason)
					}
				}
			}
			// Escrita normal no workspace não é afetada.
			normal, err := ResolvePath(s.WorkspaceRoot, filepath.Join(workspace, "main.go"))
			if err != nil {
				t.Fatal(err)
			}
			if tc.level == ipc.FreedomScoped {
				if got := Evaluate(EvalRequest{Session: s, Tool: ipc.ToolFSWrite, Path: normal}); got.Action != ActionAllow {
					t.Fatalf("escrita normal em L2 devia ser Allow, got %v (%q)", got.Action, got.Reason)
				}
			}
		})
	}
	if !HasGitPathComponent(`C:\proj\.git\config`) || HasGitPathComponent("/proj/.github/workflows/ci.yml") {
		t.Fatal("HasGitPathComponent falhou em caso básico")
	}
}

// DD-08: sintaxe Windows — ADS, ponto/espaço final e nomes reservados são
// rejeitados; drive prefix é o único ':' legal. Roda em qualquer OS
// porque a função é pura; no Windows ela é ligada no ResolvePath.
func TestWindowsPathSyntaxRejectsADSAndReserved(t *testing.T) {
	bad := []string{
		`.env::$DATA`,
		`id_rsa::$DATA`,
		`pasta::$DATA\arquivo.txt`,
		`C:\proj\.env::$DATA`,
		`arquivo.txt:stream`,
		"CON", "con.txt", `pasta\NUL`, "aux.go", "COM1", "lpt9.txt", "PRN",
		"arquivo.", `pasta \arquivo.txt`, "nome ",
	}
	for _, p := range bad {
		if err := validateWindowsPathSyntax(p); err == nil {
			t.Fatalf("esperava rejeição de %q", p)
		}
	}
	good := []string{
		`C:\Users\B\projeto\main.go`,
		`D:/projeto/.env.example`,
		`pasta\console.txt`,
		"com10.txt",
		`..\fora\arquivo.txt`,
		".github/workflows/ci.yml",
	}
	for _, p := range good {
		if err := validateWindowsPathSyntax(p); err != nil {
			t.Fatalf("não devia rejeitar %q: %v", p, err)
		}
	}
	// Defesa em profundidade: IsProtected enxerga através do sufixo ADS.
	ws := filepath.Join(t.TempDir(), "proj")
	for _, name := range []string{".env::$DATA", "id_rsa::$DATA", ".env.", "private.key "} {
		if !IsProtected(filepath.Join(ws, name), "") {
			t.Fatalf("IsProtected devia bloquear %q", name)
		}
	}
	if runtime.GOOS == "windows" {
		if _, err := ResolvePath(ws, `.env::$DATA`); err == nil {
			t.Fatal("ResolvePath no Windows devia rejeitar ADS")
		}
		if _, err := ResolvePath(ws, "CON"); err == nil {
			t.Fatal("ResolvePath no Windows devia rejeitar nome reservado")
		}
	}
}

// DD-13: sugestão de allowlist presa ao subcomando; "git *"/"make *"
// num clique liberava push/config/alvo arbitrário.
func TestSuggestCommandPatternSubcommand(t *testing.T) {
	cases := map[string]string{
		"git status":                  "git status",
		"git status --short":          "git status *",
		"git log --oneline":           "git log *",
		"git push origin main":        "",
		"git config user.name":        "",
		"git checkout main":           "",
		"git":                         "",
		"docker ps":                   "docker ps",
		"docker run alpine":           "",
		"docker inspect web":          "",
		"npm test":                    "npm test",
		"npm run build":               "",
		"go test ./...":               "go test *",
		"go test -exec=evil ./...":    "",
		"go build ./...":              "",
		"go build -o evil .":          "",
		"go run .":                    "",
		"cargo test":                  "",
		"cargo build":                 "",
		"make build":                  "",
		"git branch":                  "",
		"git branch -D feature":       "",
		"git branch -m novo":          "",
		"kubectl get pods":            "kubectl get pods",
		"kubectl get pods -o wide":    "kubectl get pods *",
		"kubectl get secret":          "",
		"kubectl get secrets -o yaml": "",
		"kubectl describe secret x":   "",
		"kubectl delete pod x":        "",
		"pytest -q":                   "pytest *",
		"pytest":                      "pytest",
	}
	for cmd, want := range cases {
		if got := suggestCommandPattern(cmd); got != want {
			t.Errorf("suggestCommandPattern(%q) = %q, esperava %q", cmd, got, want)
		}
	}
}

// DD-17: nomes/caminhos de credencial que faltavam na lista protegida.
func TestProtectedPathsCompleted(t *testing.T) {
	ws := t.TempDir()
	protected := []string{
		".git-credentials", ".pypirc", ".vault-token", ".pgpass",
		"id_ecdsa", "id_dsa", "chave.ppk", "cert.p12", "store.keystore",
		filepath.Join(".cargo", "credentials.toml"),
		filepath.Join(".config", "containers", "auth.json"),
	}
	for _, rel := range protected {
		p := filepath.Join(ws, rel)
		if !IsProtectedWithConfig(p, "", "") {
			t.Errorf("%s deveria ser protegido", rel)
		}
	}
	// Chave pública e arquivo comum não são protegidos pelo nome.
	for _, rel := range []string{"id_ed25519.pub", "main.go", "README.md", "config.json"} {
		if IsProtectedWithConfig(filepath.Join(ws, rel), "", "") {
			t.Errorf("%s não deveria ser protegido pelo nome", rel)
		}
	}
}
