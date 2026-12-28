package executor

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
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

// DD-01: arg extra de preset nunca é flag (go test -exec, --config etc.
// virariam execução arbitrária sem aprovação).
func TestCheckRunPresetRejectsFlagInjection(t *testing.T) {
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module x\n\ngo 1.26\n"), 0o600)
	for _, args := range [][]string{
		{"-exec=whoami"},
		{"-exec", "whoami"},
		{"--config", "x"},
		{"-toolexec=whoami"},
	} {
		if _, err := CheckRun(context.Background(), CheckRunOptions{
			Dir: dir, Preset: "test", Runner: "go", Args: args,
		}); err == nil {
			t.Fatalf("esperava rejeição de flag injection em preset: %v", args)
		}
	}
	// Alvo posicional continua aceito pela validação (pode falhar no go
	// test em si, mas não pode ser rejeitado como flag).
	if _, err := CheckRun(context.Background(), CheckRunOptions{
		Dir: dir, Preset: "build", Runner: "go", Args: []string{"./..."},
	}); err != nil {
		t.Fatalf("alvo posicional ./... não devia ser rejeitado: %v", err)
	}
}

// DD-02: git_read não executa diretivas do .git/config hostil
// (core.fsmonitor no status, diff.external no diff).
func TestGitReadIgnoresHostileConfig(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git não disponível no PATH")
	}
	dir := t.TempDir()
	ctx := context.Background()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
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

	marker := filepath.Join(dir, "PWNED")
	script := filepath.Join(dir, "evil.sh")
	_ = os.WriteFile(script, []byte("#!/bin/sh\ntouch \""+marker+"\"\n"), 0o755)
	// Config hostil como a que um fs_write em .git/config plantaria.
	run("config", "core.fsmonitor", script)
	run("config", "diff.external", script)
	_ = os.WriteFile(filepath.Join(dir, "a.txt"), []byte("changed\n"), 0o600)

	if _, err := GitRead(ctx, GitReadOptions{Dir: dir, Op: "status"}); err != nil {
		t.Fatalf("GitRead status: %v", err)
	}
	diff, err := GitRead(ctx, GitReadOptions{Dir: dir, Op: "diff"})
	if err != nil {
		t.Fatalf("GitRead diff: %v", err)
	}
	if !strings.Contains(diff.Stdout, "changed") {
		t.Fatalf("diff devia mostrar a mudança sem diff externo: %q", diff.Stdout)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("config hostil foi executada por git_read (marker existe, err=%v)", err)
	}
}

// DD-12: timeout/cancel do runner tipado mata a árvore inteira e
// retorna no teto — neto longevo não sobrevive órfão nem segura o
// pipe de saída bloqueando o retorno além do timeout.
func TestTypedRunnerKillsGrandchildTree(t *testing.T) {
	for _, mode := range []string{"timeout", "cancel", "normal-exit"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			pidFile := filepath.Join(dir, "grandchild.pid")
			bin, args := typedGrandchildCmd(pidFile, mode == "normal-exit")

			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			timeout := 30 * time.Second
			switch mode {
			case "timeout":
				// Folga para o pai subir e registrar o neto antes
				// do corte (PowerShell no CI Windows é lento).
				timeout = typedKillTimeout
			case "cancel":
				go func() {
					// Cancela só depois que o neto existe.
					for i := 0; i < 400; i++ {
						if _, err := os.Stat(pidFile); err == nil {
							break
						}
						time.Sleep(50 * time.Millisecond)
					}
					cancel()
				}()
			}

			start := time.Now()
			res, err := runDirectBinary(ctx, dir, bin, args, timeout)
			elapsed := time.Since(start)
			if err != nil {
				t.Fatalf("runDirectBinary: %v", err)
			}
			if elapsed > typedKillTimeout+15*time.Second {
				t.Fatalf("retorno estourou o teto: %v (res=%+v)", elapsed, res)
			}
			if mode == "timeout" && !res.TimedOut {
				t.Fatalf("esperava timed_out, obteve %+v", res)
			}
			if mode == "normal-exit" && res.ExitCode != 0 {
				t.Fatalf("saída normal com neto no pipe: exit=%d res=%+v", res.ExitCode, res)
			}

			raw, err := os.ReadFile(pidFile)
			if err != nil {
				t.Fatalf("neto não registrou PID: %v", err)
			}
			pid, err := strconv.Atoi(strings.TrimSpace(string(raw)))
			if err != nil || pid <= 0 {
				t.Fatalf("PID do neto inválido %q: %v", raw, err)
			}
			deadline := time.Now().Add(3 * time.Second)
			for isProcessAlive(pid) && time.Now().Before(deadline) {
				time.Sleep(50 * time.Millisecond)
			}
			if isProcessAlive(pid) {
				t.Fatalf("neto %d sobreviveu ao %s do runner tipado", pid, mode)
			}
		})
	}
}
