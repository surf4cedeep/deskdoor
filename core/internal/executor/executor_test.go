package executor

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"deskdoor/core/internal/ipc"
	"deskdoor/core/internal/session"
)

func newExecSession(t *testing.T, root string) *session.Session {
	t.Helper()
	mgr := session.NewManager(session.Hooks{})
	t.Cleanup(mgr.Close)

	s, err := mgr.Create(ipc.SessionCreatePayload{
		Label:                "exec-test",
		WorkspaceRoot:        root,
		FreedomLevel:         ipc.FreedomScoped,
		TTLMinutes:           30,
		ProtectedPathsLocked: true,
	}, root)
	if err != nil {
		t.Fatalf("mgr.Create: %v", err)
	}
	return s
}

func TestFSReadBinaryAndLineRange(t *testing.T) {
	dir := t.TempDir()

	// Arquivo binário (contém byte NUL) deve ser recusado.
	binPath := filepath.Join(dir, "blob.bin")
	if err := os.WriteFile(binPath, []byte{0x7f, 'E', 'L', 'F', 0x00, 0x01}, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := FSRead(binPath, 1, 50); err == nil {
		t.Fatal("esperava erro ao ler arquivo binário")
	}

	// Leitura paginada por faixa de linhas.
	txtPath := filepath.Join(dir, "lines.txt")
	if err := os.WriteFile(txtPath, []byte("l1\nl2\nl3\nl4\nl5"), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := FSRead(txtPath, 2, 2)
	if err != nil {
		t.Fatalf("FSRead: %v", err)
	}
	if res.Content != "l2\nl3" || !res.Truncated || res.TotalLines != 5 {
		t.Fatalf("resultado inesperado: %+v", res)
	}
}

func TestFSWriteReplaceAndUndoRollback(t *testing.T) {
	dir := t.TempDir()
	s := newExecSession(t, dir)

	// 1. Criação de arquivo novo -> RevertWrite deve apagar o arquivo.
	createdPath := filepath.Join(dir, "sub", "new.txt")
	planNew, err := PrepareWrite(createdPath, "overwrite", "linha 1\nlinha 2\n", "")
	if err != nil {
		t.Fatalf("PrepareWrite novo: %v", err)
	}
	rev, err := ApplyWrite(s, "evt_new", planNew)
	if err != nil || !rev {
		t.Fatalf("ApplyWrite novo: rev=%v err=%v", rev, err)
	}
	if _, err := os.Stat(createdPath); err != nil {
		t.Fatalf("arquivo criado deveria existir: %v", err)
	}

	if _, err := RevertWrite(s, "evt_new"); err != nil {
		t.Fatalf("RevertWrite novo: %v", err)
	}
	if _, err := os.Stat(createdPath); !os.IsNotExist(err) {
		t.Fatalf("esperava arquivo removido após undo, stat err=%v", err)
	}

	// 2. Edição pontual (replace) -> RevertWrite restaura conteúdo original byte a byte.
	editPath := filepath.Join(dir, "app.txt")
	original := []byte("alpha\nbeta\ngamma\n")
	if err := os.WriteFile(editPath, original, 0o644); err != nil {
		t.Fatal(err)
	}

	planEdit, err := PrepareWrite(editPath, "replace", "BETA_EDITADO", "beta")
	if err != nil {
		t.Fatalf("PrepareWrite replace: %v", err)
	}
	if !strings.Contains(planEdit.Diff, "-beta") || !strings.Contains(planEdit.Diff, "+BETA_EDITADO") {
		t.Fatalf("diff inesperado:\n%s", planEdit.Diff)
	}
	if rev, err := ApplyWrite(s, "evt_edit", planEdit); err != nil || !rev {
		t.Fatalf("ApplyWrite replace: rev=%v err=%v", rev, err)
	}

	if _, err := RevertWrite(s, "evt_edit"); err != nil {
		t.Fatalf("RevertWrite replace: %v", err)
	}
	got, err := os.ReadFile(editPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, original) {
		t.Fatalf("conteúdo após undo divergiu: got=%q want=%q", got, original)
	}

	// 3. Reverter duas vezes deve falhar.
	if _, err := RevertWrite(s, "evt_edit"); err == nil {
		t.Fatal("esperava erro ao tentar reverter a mesma escrita duas vezes")
	}

	// 4. old_text duplicado deve ser recusado para evitar edição ambígua.
	dupPath := filepath.Join(dir, "dup.txt")
	_ = os.WriteFile(dupPath, []byte("x\nx\n"), 0o644)
	if _, err := PrepareWrite(dupPath, "replace", "y", "x"); err == nil {
		t.Fatal("esperava erro para old_text ambíguo")
	}
}

func TestRunShellOutputCap(t *testing.T) {
	dir := t.TempDir()
	res, err := RunShell(context.Background(), largeOutputCommand(), dir, 15*time.Second)
	if err != nil {
		t.Fatalf("RunShell: %v", err)
	}
	if !res.Truncated {
		t.Fatalf("esperava Truncated=true para saída > 64 KB (len=%d)", len(res.Stdout))
	}
	if len(res.Stdout) > MaxShellOutputBytes {
		t.Fatalf("saída excedeu limite: %d > %d", len(res.Stdout), MaxShellOutputBytes)
	}
}

func TestRunShellKillsProcessTree(t *testing.T) {
	dir := t.TempDir()
	pidFile := filepath.Join(dir, "child.pid")

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	type outcome struct {
		res ShellResult
		err error
	}
	done := make(chan outcome, 1)

	go func() {
		r, e := RunShell(ctx, spawnPersistentChildCommand(pidFile), dir, 30*time.Second)
		done <- outcome{res: r, err: e}
	}()

	// Aguarda o processo filho gravar seu PID antes de disparar o cancelamento (simula STOP ALL).
	// Dois PowerShell frios no caminho (shell + filho) sob carga
	// do runner: folga larga para o PID existir, asserção igual.
	childPID := waitForPIDFile(t, pidFile, 20*time.Second)
	if !isProcessAlive(childPID) {
		t.Fatalf("processo filho %d deveria estar vivo antes do cancelamento", childPID)
	}

	cancel()

	select {
	case out := <-done:
		if out.err != nil {
			t.Fatalf("RunShell retornou erro inesperado: %v", out.err)
		}
		if !out.res.Cancelled {
			t.Fatalf("esperava Cancelled=true, obteve %+v", out.res)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("RunShell não encerrou após cancelamento do contexto")
	}

	// Confirma que o processo filho (não apenas o shell pai) foi derrubado.
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if !isProcessAlive(childPID) {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("processo filho órfão %d continuou vivo após encerrar árvore de processos", childPID)
}

func waitForPIDFile(t *testing.T, path string, maxWait time.Duration) int {
	t.Helper()
	deadline := time.Now().Add(maxWait)
	for time.Now().Before(deadline) {
		if raw, err := os.ReadFile(path); err == nil {
			txt := strings.TrimSpace(string(raw))
			if pid, err := strconv.Atoi(txt); err == nil && pid > 0 {
				return pid
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("timeout aguardando PID do processo filho em %s", path)
	return 0
}

// DD-14: PrepareWrite/Patch recusam arquivo acima do teto antes de
// ler (arquivo esparso: se lesse, alocaria 21 MB à toa; o erro tem
// que vir do tamanho, não de conteúdo).
func TestPrepareWriteCapBeforeRead(t *testing.T) {
	dir := t.TempDir()
	big := filepath.Join(dir, "big.txt")
	f, err := os.Create(big)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(MaxPrepareBytes + 1); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()

	if _, err := PrepareWrite(big, "overwrite", "x", ""); err == nil {
		t.Fatal("PrepareWrite aceitou arquivo acima do teto")
	}
	if _, err := PreparePatch([]PatchFile{{Path: big, Edits: []PatchEdit{{OldText: "a", NewText: "b"}}}}); err == nil {
		t.Fatal("PreparePatch aceitou arquivo acima do teto")
	}
	if _, err := PrepareWrite(filepath.Join(dir, "novo.txt"), "overwrite", strings.Repeat("x", MaxPrepareBytes+1), ""); err == nil {
		t.Fatal("PrepareWrite aceitou conteúdo acima do teto")
	}
	// Arquivo normal continua preparando.
	small := filepath.Join(dir, "small.txt")
	_ = os.WriteFile(small, []byte("oi\n"), 0o600)
	if _, err := PrepareWrite(small, "overwrite", "tchau\n", ""); err != nil {
		t.Fatalf("PrepareWrite normal recusado: %v", err)
	}
}
