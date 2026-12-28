package staging

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Workspace representa um git worktree efêmero isolado para uma sessão do DeskDoor.
type Workspace struct {
	RepoRoot           string
	OriginalWorkspace  string
	StageParentDir     string
	StageRepoDir       string
	EffectiveWorkspace string
	Branch             string

	mu        sync.Mutex
	closeOnce sync.Once
	closed    bool
}

type DiffResult struct {
	Branch       string `json:"branch"`
	StageDir     string `json:"stage_dir"`
	FilesChanged int    `json:"files_changed"`
	Insertions   int    `json:"insertions"`
	Deletions    int    `json:"deletions"`
	HasChanges   bool   `json:"has_changes"`
	Patch        string `json:"patch"`
}

type ApplyResult struct {
	Applied      bool   `json:"applied"`
	Branch       string `json:"branch"`
	FilesChanged int    `json:"files_changed"`
	Insertions   int    `json:"insertions"`
	Deletions    int    `json:"deletions"`
}

// gitHardeningArgs neutraliza diretivas executáveis do .git/config
// (fsmonitor, hooks como post-checkout, diff externo) em todo git do
// staging: o repo do dono pode conter config hostil e nenhuma operação
// daqui pode executá-la (DD-02).
func gitHardeningArgs() []string {
	hooksPath := "/dev/null"
	if runtime.GOOS == "windows" {
		hooksPath = "NUL"
	}
	return []string{
		"--no-pager",
		"-c", "core.fsmonitor=false",
		"-c", "core.hooksPath=" + hooksPath,
		"-c", "diff.external=",
		"-c", "core.pager=cat",
	}
}

func runGit(ctx context.Context, dir string, stdin []byte, args ...string) (string, error) {
	fullArgs := append(gitHardeningArgs(), "-C", dir)
	fullArgs = append(fullArgs, args...)
	cmd := exec.CommandContext(ctx, "git", fullArgs...)
	cmd.Env = cleanGitEnv()
	configureCmd(cmd)
	if stdin != nil {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	if err := cmd.Run(); err != nil {
		errMsg := strings.TrimSpace(errBuf.String())
		if errMsg == "" {
			errMsg = err.Error()
		}
		return outBuf.String(), fmt.Errorf("git %s: %s", strings.Join(args, " "), errMsg)
	}
	return outBuf.String(), nil
}

// Create cria um git worktree efêmero em diretório temporário com branch dedicada
// a partir de HEAD, mantendo o repositório real do usuário intocado.
func Create(ctx context.Context, workspaceRoot, sessionTag string) (*Workspace, error) {
	if _, err := exec.LookPath("git"); err != nil {
		return nil, errors.New("git não encontrado no PATH; instale o Git para usar Staging Git")
	}

	opCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()

	topOut, err := runGit(opCtx, workspaceRoot, nil, "rev-parse", "--show-toplevel")
	if err != nil {
		return nil, fmt.Errorf("pasta selecionada não é um repositório Git válido (%w)", err)
	}
	repoRoot := filepath.Clean(strings.TrimSpace(topOut))
	if eval, err := filepath.EvalSymlinks(repoRoot); err == nil {
		repoRoot = eval
	}

	if _, err := runGit(opCtx, repoRoot, nil, "rev-parse", "--verify", "HEAD"); err != nil {
		return nil, errors.New("repositório Git sem commit inicial (HEAD inexistente); faça ao menos um commit para usar Staging Git")
	}

	canonWS := filepath.Clean(workspaceRoot)
	if eval, err := filepath.EvalSymlinks(canonWS); err == nil {
		canonWS = eval
	}
	relSub, err := filepath.Rel(repoRoot, canonWS)
	if err != nil || strings.HasPrefix(relSub, "..") {
		relSub = "."
	}

	tag := sanitizeTag(sessionTag)
	if tag == "" {
		raw := make([]byte, 4)
		_, _ = rand.Read(raw)
		tag = hex.EncodeToString(raw)
	}
	branch := "deskdoor/stage-" + tag

	parentDir, err := os.MkdirTemp("", "deskdoor-stage-"+tag+"-")
	if err != nil {
		return nil, fmt.Errorf("falha criando diretório temporário de staging: %w", err)
	}
	stageRepoDir := filepath.Join(parentDir, "worktree")

	if _, err := runGit(opCtx, repoRoot, nil, "worktree", "add", "-b", branch, stageRepoDir, "HEAD"); err != nil {
		_ = os.RemoveAll(parentDir)
		return nil, fmt.Errorf("falha criando git worktree de staging: %w", err)
	}

	if eval, err := filepath.EvalSymlinks(stageRepoDir); err == nil {
		stageRepoDir = eval
	}
	effectiveWS := stageRepoDir
	if relSub != "" && relSub != "." {
		effectiveWS = filepath.Join(stageRepoDir, relSub)
	}

	return &Workspace{
		RepoRoot:           repoRoot,
		OriginalWorkspace:  canonWS,
		StageParentDir:     parentDir,
		StageRepoDir:       stageRepoDir,
		EffectiveWorkspace: effectiveWS,
		Branch:             branch,
	}, nil
}

// Diff calcula o patch completo (incluindo arquivos novos) entre HEAD e o worktree efêmero.
func (w *Workspace) Diff(ctx context.Context) (DiffResult, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return DiffResult{}, errors.New("staging já encerrado")
	}

	opCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()

	// Marca arquivos novos (untracked) como intent-to-add no índice do worktree efêmero
	// para que apareçam no git diff HEAD e sejam aplicáveis via git apply.
	if _, err := runGit(opCtx, w.StageRepoDir, nil, "add", "-N", "--", "."); err != nil {
		return DiffResult{}, err
	}

	patch, err := runGit(opCtx, w.StageRepoDir, nil, "diff", "--binary", "--no-ext-diff", "--no-textconv", "HEAD")
	if err != nil {
		return DiffResult{}, err
	}
	numstat, err := runGit(opCtx, w.StageRepoDir, nil, "diff", "--numstat", "HEAD")
	if err != nil {
		return DiffResult{}, err
	}

	files, ins, dels := parseNumstat(numstat)
	return DiffResult{
		Branch:       w.Branch,
		StageDir:     w.StageRepoDir,
		FilesChanged: files,
		Insertions:   ins,
		Deletions:    dels,
		HasChanges:   strings.TrimSpace(patch) != "",
		Patch:        patch,
	}, nil
}

// ApplyToOrigin valida com `git apply --check` e aplica o patch do worktree no repositório real.
func (w *Workspace) ApplyToOrigin(ctx context.Context) (ApplyResult, error) {
	diffRes, err := w.Diff(ctx)
	if err != nil {
		return ApplyResult{}, err
	}
	if !diffRes.HasChanges {
		return ApplyResult{
			Applied: false,
			Branch:  w.Branch,
		}, nil
	}

	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return ApplyResult{}, errors.New("staging já encerrado")
	}

	opCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()

	patchBytes := []byte(diffRes.Patch)
	if _, err := runGit(opCtx, w.RepoRoot, patchBytes, "apply", "--check", "--whitespace=nowarn", "-"); err != nil {
		return ApplyResult{}, fmt.Errorf("conflito ao validar patch no repositório real (nenhum arquivo alterado): %w", err)
	}
	if _, err := runGit(opCtx, w.RepoRoot, patchBytes, "apply", "--whitespace=nowarn", "-"); err != nil {
		return ApplyResult{}, fmt.Errorf("falha ao aplicar patch no repositório real: %w", err)
	}

	return ApplyResult{
		Applied:      true,
		Branch:       w.Branch,
		FilesChanged: diffRes.FilesChanged,
		Insertions:   diffRes.Insertions,
		Deletions:    diffRes.Deletions,
	}, nil
}

// Discard descarta todas as alterações locais no worktree efêmero sem fechar a sessão.
func (w *Workspace) Discard(ctx context.Context) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return errors.New("staging já encerrado")
	}

	opCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()

	if _, err := runGit(opCtx, w.StageRepoDir, nil, "reset", "--hard", "HEAD"); err != nil {
		return err
	}
	_, err := runGit(opCtx, w.StageRepoDir, nil, "clean", "-fd")
	return err
}

// Cleanup remove o git worktree, apaga a branch efêmera e limpa o diretório temporário.
// Idempotente; seguro para chamar em session.kill, expiração TTL ou STOP ALL.
func (w *Workspace) Cleanup() {
	w.closeOnce.Do(func() {
		w.mu.Lock()
		w.closed = true
		w.mu.Unlock()

		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()

		_, _ = runGit(ctx, w.RepoRoot, nil, "worktree", "remove", "--force", w.StageRepoDir)
		_, _ = runGit(ctx, w.RepoRoot, nil, "worktree", "prune")
		_, _ = runGit(ctx, w.RepoRoot, nil, "branch", "-D", w.Branch)

		for i := 0; i < 8; i++ {
			if err := os.RemoveAll(w.StageParentDir); err == nil || os.IsNotExist(err) {
				break
			}
			time.Sleep(60 * time.Millisecond)
		}
	})
}

func parseNumstat(raw string) (files, ins, dels int) {
	for _, line := range strings.Split(strings.TrimSpace(raw), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		parts := strings.Split(line, "\t")
		if len(parts) < 3 {
			continue
		}
		files++
		if n, err := strconv.Atoi(parts[0]); err == nil {
			ins += n
		}
		if n, err := strconv.Atoi(parts[1]); err == nil {
			dels += n
		}
	}
	return files, ins, dels
}

func sanitizeTag(in string) string {
	var b strings.Builder
	for i := 0; i < len(in); i++ {
		c := in[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_' {
			b.WriteByte(c)
		}
	}
	return b.String()
}

// cleanGitEnv: git filho sem segredos do ambiente do dono.
func cleanGitEnv() []string {
	allow := []string{"PATH", "PATHEXT", "HOME", "USER", "USERPROFILE", "HOMEDRIVE", "HOMEPATH", "APPDATA", "LOCALAPPDATA", "SYSTEMROOT", "WINDIR", "TEMP", "TMP", "TMPDIR", "LANG", "LC_ALL", "TERM"}
	out := []string{}
	for _, n := range allow {
		if v, ok := os.LookupEnv(n); ok {
			out = append(out, n+"="+v)
		}
	}
	sort.Strings(out)
	return out
}
