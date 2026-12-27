package executor

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"deskdoor/core/internal/ipc"
	"deskdoor/core/internal/session"
)

func testSess() *session.Session {
	m := session.NewManager(session.Hooks{})
	s, _ := m.Create(ipc.SessionCreatePayload{Label: "t", FreedomLevel: ipc.FreedomScoped}, os.TempDir())
	return s
}

func TestGlobAndSearchUpgrade(t *testing.T) {
	dir := t.TempDir()
	_ = os.MkdirAll(filepath.Join(dir, "a", "b"), 0755)
	_ = os.WriteFile(filepath.Join(dir, "a", "b", "x.go"), []byte("package x\n// needle here\nvar y=1\n"), 0644)
	_ = os.WriteFile(filepath.Join(dir, "a", "y.txt"), []byte("needle\n"), 0644)
	_ = os.WriteFile(filepath.Join(dir, ".gitignore"), []byte("ignored/\n"), 0644)
	_ = os.MkdirAll(filepath.Join(dir, "ignored"), 0755)
	_ = os.WriteFile(filepath.Join(dir, "ignored", "z.go"), []byte("package z\n"), 0644)

	g, err := FSGlob(dir, "**/*.go", 100, false, nil)
	if err != nil || len(g.Matches) != 1 || g.Matches[0] != "a/b/x.go" {
		t.Fatalf("glob: %+v %v", g, err)
	}
	r, err := FSSearch(SearchOptions{Root: dir, Query: "needle", FileGlob: "**/*.go", ContextLines: 1})
	if err != nil || len(r.Matches) != 1 || len(r.Matches[0].Context) != 2 {
		t.Fatalf("search ctx: %+v %v", r, err)
	}
	r2, _ := FSSearch(SearchOptions{Root: dir, Query: "needle", FilesOnly: true})
	if len(r2.Files) != 2 {
		t.Fatalf("files_only: %+v", r2)
	}
}

func TestPatchAtomicAndManage(t *testing.T) {
	dir := t.TempDir()
	f1 := filepath.Join(dir, "1.txt")
	f2 := filepath.Join(dir, "2.txt")
	_ = os.WriteFile(f1, []byte("a a b\n"), 0644)
	_ = os.WriteFile(f2, []byte("hello\n"), 0644)
	// falha de validação não toca nada
	if _, err := PreparePatch([]PatchFile{{Path: f1, Edits: []PatchEdit{{OldText: "zzz", NewText: "q"}}}}); err == nil {
		t.Fatal("patch inválido devia falhar")
	}
	plan, err := PreparePatch([]PatchFile{
		{Path: f1, Edits: []PatchEdit{{OldText: "a", NewText: "A", ReplaceAll: true}}},
		{Path: f2, Edits: []PatchEdit{{OldText: "hello", NewText: "ola"}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ApplyPatch(testSess(), "evt_t", plan); err != nil {
		t.Fatal(err)
	}
	b1, _ := os.ReadFile(f1)
	b2, _ := os.ReadFile(f2)
	if string(b1) != "A A b\n" || string(b2) != "ola\n" {
		t.Fatalf("patch: %q %q", b1, b2)
	}
	// manage move + delete
	dest := filepath.Join(dir, "3.txt")
	mp, err := PrepareManage("move", f2, dest, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ApplyManage(testSess(), "evt_m", mp); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dest); err != nil {
		t.Fatal(err)
	}
	dp, _ := PrepareManage("delete", dest, "", false)
	if _, err := ApplyManage(testSess(), "evt_d", dp); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dest); !os.IsNotExist(err) {
		t.Fatal("delete falhou")
	}
}

func TestReadImageResize(t *testing.T) {
	dir := t.TempDir()
	img := image.NewRGBA(image.Rect(0, 0, 2000, 1000))
	for y := 0; y < 1000; y++ {
		for x := 0; x < 2000; x++ {
			img.Set(x, y, color.RGBA{uint8(x % 255), uint8(y % 255), 128, 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "big.png")
	_ = os.WriteFile(p, buf.Bytes(), 0644)
	res, err := FSReadImage(p)
	if err != nil {
		t.Fatal(err)
	}
	if res.Width > 1280 || res.Bytes > 512*1024 || res.DataB64 == "" {
		t.Fatalf("image: %+v", res)
	}
}

func TestCheckRunPresetAndCustom(t *testing.T) {
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module x\n\ngo 1.23\n"), 0644)
	_ = os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\nfunc main(){}\n"), 0644)
	if _, err := CheckRun(context.Background(), CheckRunOptions{Dir: dir, Preset: "bogus"}); err == nil {
		t.Fatal("preset inválido devia falhar")
	}
	if _, err := CheckRun(context.Background(), CheckRunOptions{Dir: dir, Bin: "a/b"}); err == nil {
		t.Fatal("bin com caminho devia falhar")
	}
	// go pode não estar no PATH do ambiente de teste: só valida detecção se rodar
	res, err := CheckRun(context.Background(), CheckRunOptions{Dir: dir, Preset: "typecheck", TimeoutSec: 60})
	if err == nil && res.ExitCode != 0 {
		t.Fatalf("typecheck: %+v", res)
	}
}

func TestProcLifecycle(t *testing.T) {
	pm := NewProcManager()
	cmd := "echo hello-proc; sleep 30"
	if strings.Contains(strings.ToLower(os.Getenv("OS")), "windows") {
		cmd = "Write-Output hello-proc; Start-Sleep 30"
	}
	info, err := pm.Start("sess1", cmd, os.TempDir(), false, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	var out string
	for time.Now().Before(deadline) {
		r, _ := pm.Read("sess1", info.ID, 0, 0)
		out = r.Stdout
		if strings.Contains(out, "hello-proc") {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !strings.Contains(out, "hello-proc") {
		t.Fatalf("proc stdout: %q", out)
	}
	stopped, err := pm.Stop("sess1", info.ID)
	if err != nil || stopped.Running {
		t.Fatalf("proc stop: %+v %v", stopped, err)
	}
	if _, err := pm.Read("outra", info.ID, 0, 0); err == nil {
		t.Fatal("proc de outra sessão devia ser invisível")
	}
}
