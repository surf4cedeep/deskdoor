package executor

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestFSSearchFindsMatchesAndSkipsProtected(t *testing.T) {
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\n// FIND_ME_TOKEN\n"), 0o600)
	_ = os.WriteFile(filepath.Join(dir, ".env"), []byte("SECRET=FIND_ME_TOKEN\n"), 0o600)

	res, err := FSSearch(SearchOptions{
		Root:  dir,
		Query: "FIND_ME_TOKEN",
		SkipPath: func(p string) bool {
			return filepath.Base(p) == ".env"
		},
	})
	if err != nil {
		t.Fatalf("FSSearch: %v", err)
	}
	if len(res.Matches) != 1 || res.Matches[0].Path != "main.go" || res.Matches[0].Line != 2 {
		t.Fatalf("esperava 1 match só em main.go:2 (pulando .env), obteve %+v", res)
	}
}

func TestGitReadStatusLogAndRejectsFlagInjection(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git não disponível no PATH")
	}
	dir := t.TempDir()
	ctx := context.Background()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		configureTypedCmd(cmd)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v (%s)", args, err, string(out))
		}
	}
	run("init")
	run("config", "user.email", "t@deskdoor.local")
	run("config", "user.name", "DeskDoor")
	_ = os.WriteFile(filepath.Join(dir, "a.txt"), []byte("hello\n"), 0o600)
	run("add", ".")
	run("commit", "-m", "first")

	st, err := GitRead(ctx, GitReadOptions{Dir: dir, Op: "status"})
	if err != nil || st.ExitCode != 0 {
		t.Fatalf("GitRead status falhou: err=%v res=%+v", err, st)
	}
	lg, err := GitRead(ctx, GitReadOptions{Dir: dir, Op: "log", Limit: 5})
	if err != nil || !strings.Contains(lg.Stdout, "first") {
		t.Fatalf("GitRead log inesperado: err=%v res=%+v", err, lg)
	}
	if _, err := GitRead(ctx, GitReadOptions{Dir: dir, Op: "diff", Path: "--output=/tmp/pwn"}); err == nil {
		t.Fatal("esperava bloqueio de flag injection em git_read diff path")
	}
	if _, err := GitRead(ctx, GitReadOptions{Dir: dir, Op: "push"}); err == nil {
		t.Fatal("esperava bloqueio de operação não-leitura em git_read")
	}
}

func TestTestRunGoAndRejectsUnsafeInputs(t *testing.T) {
	ctx := context.Background()
	if _, err := TestRun(ctx, TestRunOptions{Dir: t.TempDir(), Runner: "bash"}); err == nil {
		t.Fatal("esperava rejeição de runner não permitido")
	}
	if _, err := TestRun(ctx, TestRunOptions{Dir: t.TempDir(), Runner: "go", Target: "-exec=whoami"}); err == nil {
		t.Fatal("esperava rejeição de flag injection no target")
	}
	if _, err := TestRun(ctx, TestRunOptions{Dir: t.TempDir(), Runner: "go", Filter: "TestA; whoami"}); err == nil {
		t.Fatal("esperava rejeição de metacaractere no filter")
	}
}
