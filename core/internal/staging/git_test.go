package staging

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func initTempGitRepo(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git não disponível no PATH")
	}
	dir := t.TempDir()
	ctx := context.Background()
	mustGit := func(args ...string) {
		t.Helper()
		if _, err := runGit(ctx, dir, nil, args...); err != nil {
			t.Fatalf("git %v: %v", args, err)
		}
	}
	mustGit("init")
	mustGit("config", "user.email", "test@deskdoor.local")
	mustGit("config", "user.name", "DeskDoor Test")
	if err := os.WriteFile(filepath.Join(dir, "app.txt"), []byte("v1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	mustGit("add", ".")
	mustGit("commit", "-m", "initial")
	return dir
}

func TestStagingLifecycleIsolateDiffApplyDiscardAndZeroOrphans(t *testing.T) {
	ctx := context.Background()
	repo := initTempGitRepo(t)

	ws, err := Create(ctx, repo, "sess_abc123")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	defer ws.Cleanup()

	// 1. Edita arquivo existente + cria arquivo novo dentro do worktree isolado.
	if err := os.WriteFile(filepath.Join(ws.EffectiveWorkspace, "app.txt"), []byte("v2-staged\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws.EffectiveWorkspace, "novo.txt"), []byte("created-in-stage\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Repo original DEVE permanecer 100% intocado antes de ApplyToOrigin.
	origBytes, err := os.ReadFile(filepath.Join(repo, "app.txt"))
	if err != nil || string(origBytes) != "v1\n" {
		t.Fatalf("repo original foi modificado antes do Apply: %q (err=%v)", string(origBytes), err)
	}
	if _, err := os.Stat(filepath.Join(repo, "novo.txt")); !os.IsNotExist(err) {
		t.Fatalf("arquivo novo não deveria existir no repo original antes do Apply")
	}

	// 2. Diff deve listar ambos os arquivos (editado + novo).
	diff, err := ws.Diff(ctx)
	if err != nil {
		t.Fatalf("Diff: %v", err)
	}
	if !diff.HasChanges || diff.FilesChanged != 2 {
		t.Fatalf("esperava 2 arquivos alterados no diff, obteve %+v", diff)
	}

	// 3. ApplyToOrigin aplica no repo real.
	applied, err := ws.ApplyToOrigin(ctx)
	if err != nil {
		t.Fatalf("ApplyToOrigin: %v", err)
	}
	if !applied.Applied || applied.FilesChanged != 2 {
		t.Fatalf("ApplyToOrigin inesperado: %+v", applied)
	}

	origAfter, _ := os.ReadFile(filepath.Join(repo, "app.txt"))
	novoAfter, _ := os.ReadFile(filepath.Join(repo, "novo.txt"))
	if strings.TrimSpace(string(origAfter)) != "v2-staged" || strings.TrimSpace(string(novoAfter)) != "created-in-stage" {
		t.Fatalf("ApplyToOrigin não refletiu mudanças no repo real: app=%q novo=%q", string(origAfter), string(novoAfter))
	}

	// 4. Discard limpa o worktree efêmero.
	if err := ws.Discard(ctx); err != nil {
		t.Fatalf("Discard: %v", err)
	}
	diffAfterDiscard, err := ws.Diff(ctx)
	if err != nil {
		t.Fatalf("Diff após Discard: %v", err)
	}
	if diffAfterDiscard.HasChanges {
		t.Fatalf("esperava worktree limpo após Discard, obteve %+v", diffAfterDiscard)
	}

	// 5. Cleanup remove worktree, branch efêmera e pasta temporária (zero órfãos).
	ws.Cleanup()
	if _, err := os.Stat(ws.StageParentDir); !os.IsNotExist(err) {
		t.Fatalf("StageParentDir ainda existe após Cleanup: %s", ws.StageParentDir)
	}
	branches, _ := runGit(ctx, repo, nil, "branch", "--list", ws.Branch)
	if strings.TrimSpace(branches) != "" {
		t.Fatalf("branch efêmera órfã após Cleanup: %q", branches)
	}
	wtList, _ := runGit(ctx, repo, nil, "worktree", "list", "--porcelain")
	if strings.Contains(wtList, ws.Branch) {
		t.Fatalf("worktree órfão listado após Cleanup:\n%s", wtList)
	}
}

func TestStagingRejectsNonGitDirectory(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git não disponível no PATH")
	}
	nonGit := t.TempDir()
	if _, err := Create(context.Background(), nonGit, "nope"); err == nil {
		t.Fatal("esperava erro ao criar staging em diretório fora de repo Git")
	}
}

// DD-02: staging não executa hooks nem fsmonitor do repo do dono
// (worktree add dispararia post-checkout sem o hardening).
func TestStagingIgnoresHostileHooksAndConfig(t *testing.T) {
	ctx := context.Background()
	repo := initTempGitRepo(t)
	marker := filepath.Join(repo, "PWNED")
	hook := filepath.Join(repo, ".git", "hooks", "post-checkout")
	if err := os.MkdirAll(filepath.Dir(hook), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(hook, []byte("#!/bin/sh\ntouch \""+marker+"\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(repo, "evil.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\ntouch \""+marker+"\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := runGit(ctx, repo, nil, "config", "core.fsmonitor", script); err != nil {
		t.Fatal(err)
	}
	if _, err := runGit(ctx, repo, nil, "config", "diff.external", script); err != nil {
		t.Fatal(err)
	}

	ws, err := Create(ctx, repo, "sess_hostile")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	defer ws.Cleanup()
	if err := os.WriteFile(filepath.Join(ws.EffectiveWorkspace, "app.txt"), []byte("v2\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	diff, err := ws.Diff(ctx)
	if err != nil {
		t.Fatalf("Diff: %v", err)
	}
	if !diff.HasChanges || !strings.Contains(diff.Patch, "v2") {
		t.Fatalf("diff inesperado: %+v", diff)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("hook/config hostil foi executado pelo staging (marker existe, err=%v)", err)
	}
}
