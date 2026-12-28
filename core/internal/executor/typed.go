package executor

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	maxTypedOutputBytes = 64 * 1024
	maxSearchFileBytes  = 512 * 1024
	maxSearchResultsCap = 200
)

type SearchMatch struct {
	Path    string   `json:"path"`
	Line    int      `json:"line"`
	Text    string   `json:"text"`
	Context []string `json:"context,omitempty"`
}

type SearchResult struct {
	Matches      []SearchMatch `json:"matches"`
	Files        []string      `json:"files,omitempty"`
	FilesScanned int           `json:"files_scanned"`
	Truncated    bool          `json:"truncated"`
}

type SearchOptions struct {
	Root          string
	Query         string
	Regex         bool
	CaseSensitive bool
	MaxResults    int
	FileGlob      string
	ContextLines  int
	FilesOnly     bool
	SkipPath      func(absPath string) bool
}

var defaultSkipDirs = map[string]bool{
	".git":         true,
	"node_modules": true,
	"target":       true,
	"dist":         true,
	"vendor":       true,
	".venv":        true,
	"__pycache__":  true,
}

// FSSearch executa busca textual/regex em Go puro dentro de Root (zero shell, zero processo filho),
// pulando diretórios pesados e qualquer arquivo bloqueado por SkipPath.
func FSSearch(opts SearchOptions) (SearchResult, error) {
	query := opts.Query
	if strings.TrimSpace(query) == "" {
		return SearchResult{}, errors.New("query é obrigatório em fs_search")
	}
	maxRes := opts.MaxResults
	if maxRes <= 0 {
		maxRes = 50
	}
	if maxRes > maxSearchResultsCap {
		maxRes = maxSearchResultsCap
	}

	var re *regexp.Regexp
	if opts.Regex {
		pat := query
		if !opts.CaseSensitive {
			pat = "(?i)" + pat
		}
		var err error
		re, err = regexp.Compile(pat)
		if err != nil {
			return SearchResult{}, fmt.Errorf("regex inválida: %w", err)
		}
	}
	needle := query
	if !opts.CaseSensitive {
		needle = strings.ToLower(needle)
	}

	res := SearchResult{Matches: make([]SearchMatch, 0, 16)}
	errStop := errors.New("stop")

	walkErr := filepath.WalkDir(opts.Root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if opts.SkipPath != nil && opts.SkipPath(path) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			if path != opts.Root && defaultSkipDirs[d.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		info, err := d.Info()
		if err != nil || info.Size() <= 0 || info.Size() > maxSearchFileBytes {
			return nil
		}

		f, err := os.Open(path)
		if err != nil {
			return nil
		}
		defer f.Close()

		// Ignora arquivos binários (byte NUL nos primeiros 512 bytes).
		var probe [512]byte
		n, _ := f.Read(probe[:])
		if bytes.IndexByte(probe[:n], 0) >= 0 {
			return nil
		}
		if _, err := f.Seek(0, 0); err != nil {
			return nil
		}

		rel, err := filepath.Rel(opts.Root, path)
		if err != nil {
			rel = path
		}
		rel = filepath.ToSlash(rel)
		if opts.FileGlob != "" && !matchGlob(opts.FileGlob, rel) && !matchGlob(opts.FileGlob, filepath.Base(rel)) {
			return nil
		}
		res.FilesScanned++

		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 0, 16*1024), 256*1024)
		var lines []string
		for sc.Scan() {
			lines = append(lines, sc.Text())
		}
		ctxN := opts.ContextLines
		if ctxN < 0 {
			ctxN = 0
		}
		if ctxN > 5 {
			ctxN = 5
		}
		fileHit := false
		for idx, line := range lines {
			matched := false
			if re != nil {
				matched = re.MatchString(line)
			} else if opts.CaseSensitive {
				matched = strings.Contains(line, needle)
			} else {
				matched = strings.Contains(strings.ToLower(line), needle)
			}
			if !matched {
				continue
			}
			if opts.FilesOnly {
				fileHit = true
				break
			}
			text := line
			if len(text) > 300 {
				text = text[:300] + "…"
			}
			m := SearchMatch{Path: rel, Line: idx + 1, Text: text}
			if ctxN > 0 {
				lo := idx - ctxN
				if lo < 0 {
					lo = 0
				}
				hi := idx + ctxN + 1
				if hi > len(lines) {
					hi = len(lines)
				}
				for j := lo; j < hi; j++ {
					if j == idx {
						continue
					}
					cl := lines[j]
					if len(cl) > 300 {
						cl = cl[:300] + "…"
					}
					m.Context = append(m.Context, cl)
				}
			}
			res.Matches = append(res.Matches, m)
			if len(res.Matches) >= maxRes {
				res.Truncated = true
				return errStop
			}
		}
		if opts.FilesOnly && fileHit {
			res.Files = append(res.Files, rel)
			if len(res.Files) >= maxRes {
				res.Truncated = true
				return errStop
			}
		}
		return nil
	})
	if walkErr != nil && !errors.Is(walkErr, errStop) {
		return SearchResult{}, walkErr
	}
	return res, nil
}

type TypedExecResult struct {
	Command    string `json:"command"`
	Stdout     string `json:"stdout"`
	Stderr     string `json:"stderr"`
	ExitCode   int    `json:"exit_code"`
	DurationMS int64  `json:"duration_ms"`
	Truncated  bool   `json:"truncated"`
	TimedOut   bool   `json:"timed_out"`
}

type cappedBuf struct {
	mu        sync.Mutex
	buf       bytes.Buffer
	limit     int
	truncated bool
}

func (c *cappedBuf) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	rem := c.limit - c.buf.Len()
	if rem <= 0 {
		c.truncated = true
		return len(p), nil
	}
	if len(p) > rem {
		c.buf.Write(p[:rem])
		c.truncated = true
		return len(p), nil
	}
	c.buf.Write(p)
	return len(p), nil
}

func runDirectBinary(ctx context.Context, cwd, bin string, args []string, timeout time.Duration) (TypedExecResult, error) {
	if timeout <= 0 {
		timeout = 60 * time.Second
	}
	if timeout > 300*time.Second {
		timeout = 300 * time.Second
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	cmd := exec.CommandContext(runCtx, bin, args...)
	cmd.Dir = cwd
	cmd.Env = CleanEnv()
	// DD-12: grupo de processos (Unix) / Job Object (Windows) com
	// Cancel matando a árvore inteira. WaitDelay curto é o teto de
	// retorno quando um neto fora da árvore segura o pipe de saída:
	// sem ele, cmd.Wait bloqueava muito além do timeout.
	cmd.WaitDelay = 2 * time.Second
	afterStart, cleanup, err := prepareTypedCmd(cmd)
	if err != nil {
		return TypedExecResult{}, err
	}
	defer cleanup()

	outW := &cappedBuf{limit: maxTypedOutputBytes}
	errW := &cappedBuf{limit: maxTypedOutputBytes}
	cmd.Stdout = outW
	cmd.Stderr = errW

	start := time.Now()
	if err := cmd.Start(); err != nil {
		return TypedExecResult{}, err
	}
	if err := afterStart(); err != nil {
		// Ex.: falha ao atribuir/retomar no Job Object (Windows): o
		// processo pode estar suspenso e fora da árvore, então o
		// Cancel sozinho (TerminateJobObject vazio) não o alcança e
		// o Wait penduraria para sempre, nem o timeout salvaria.
		// Fail-closed: mata o PID direto, cancela a árvore e espera.
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		_ = cmd.Cancel()
		_ = cmd.Wait()
		return TypedExecResult{}, err
	}
	if runCtx.Err() != nil {
		// Cancel/timeout venceu durante o afterStart (ex.: antes da
		// atribuição ao Job Object): o Cancel do watcher pode ter
		// batido numa árvore ainda vazia. Re-dispara agora que o
		// processo está dentro dela.
		_ = cmd.Cancel()
	}
	err = cmd.Wait()
	// Nada da árvore sobrevive ao retorno (neto daemonizado incluso).
	cleanup()
	dur := time.Since(start).Milliseconds()

	res := TypedExecResult{
		Command:    strings.TrimSpace(bin + " " + strings.Join(args, " ")),
		Stdout:     outW.buf.String(),
		Stderr:     errW.buf.String(),
		DurationMS: dur,
		Truncated:  outW.truncated || errW.truncated,
		TimedOut:   errors.Is(runCtx.Err(), context.DeadlineExceeded),
	}
	if err != nil {
		if errors.Is(err, exec.ErrWaitDelay) && ctx.Err() == nil && !res.TimedOut {
			// O processo terminou; só o pipe ficou aberto por um
			// neto (já morto no cleanup). Vale o exit code real.
			if cmd.ProcessState != nil {
				res.ExitCode = cmd.ProcessState.ExitCode()
			}
			return res, nil
		}
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			res.ExitCode = exitErr.ExitCode()
			if ctx.Err() != nil {
				res.ExitCode = -1
			}
			return res, nil
		}
		if res.TimedOut || ctx.Err() != nil {
			res.ExitCode = -1
			return res, nil
		}
		return res, err
	}
	return res, nil
}

type GitReadOptions struct {
	Dir    string
	Op     string // "status" | "diff" | "log" | "branch"
	Path   string // opcional para diff (relativo, sem "-" inicial)
	Staged bool   // opcional para diff (--cached)
	Limit  int    // opcional para log (1..50, padrão 10)
}

func validateSafeRelToken(val string) error {
	if strings.ContainsAny(val, "\n\r\x00;|&><`$(){}%^!") {
		return errors.New("argumento contém caracteres inválidos")
	}
	if strings.HasPrefix(val, "-") {
		return errors.New("argumento não pode começar com '-'")
	}
	if strings.HasPrefix(val, "~") || strings.HasPrefix(val, "/") || strings.HasPrefix(val, `\`) {
		return errors.New("caminho absoluto ou '~' não permitido em ação tipada")
	}
	if len(val) >= 2 && ((val[0] >= 'A' && val[0] <= 'Z') || (val[0] >= 'a' && val[0] <= 'z')) && val[1] == ':' {
		return errors.New("caminho com drive não permitido em ação tipada")
	}
	norm := strings.ReplaceAll(val, `\`, "/")
	for _, seg := range strings.Split(norm, "/") {
		if seg == ".." {
			return errors.New("path traversal '..' não permitido em ação tipada")
		}
	}
	return nil
}

// gitHardeningArgs neutraliza diretivas executáveis do .git/config local
// (fsmonitor, hooks, diff externo) em todo git invocado pelo DeskDoor:
// git_read é automático até em L0, então config hostil não pode virar
// execução (DD-02).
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

// GitRead executa operações Git estritamente somente-leitura sem invocar shell.
func GitRead(ctx context.Context, opts GitReadOptions) (TypedExecResult, error) {
	if _, err := exec.LookPath("git"); err != nil {
		return TypedExecResult{}, errors.New("git não encontrado no PATH")
	}
	var args []string
	switch opts.Op {
	case "status":
		args = []string{"status", "--short", "--branch"}
	case "diff":
		args = []string{"diff", "--no-color", "--no-ext-diff", "--no-textconv"}
		if opts.Staged {
			args = append(args, "--cached")
		}
		if p := strings.TrimSpace(opts.Path); p != "" {
			if err := validateSafeRelToken(p); err != nil {
				return TypedExecResult{}, err
			}
			args = append(args, "--", p)
		}
	case "log":
		limit := opts.Limit
		if limit <= 0 {
			limit = 10
		}
		if limit > 50 {
			limit = 50
		}
		args = []string{"log", "-n", strconv.Itoa(limit), "--oneline", "--no-decorate"}
	case "branch":
		args = []string{"branch", "--list", "--no-color"}
	default:
		return TypedExecResult{}, fmt.Errorf("operação git_read inválida %q (use: status, diff, log, branch)", opts.Op)
	}
	return runDirectBinary(ctx, opts.Dir, "git", append(gitHardeningArgs(), args...), 20*time.Second)
}

type TestRunOptions struct {
	Dir        string
	Runner     string // "go" | "cargo" | "npm" | "pytest"
	Target     string // opcional (ex.: "./...", "tests/unit.py")
	Filter     string // opcional (ex.: nome do teste)
	Verbose    bool
	TimeoutSec int
}

// TestRun executa suíte de testes diretamente pelo binário do runner (zero shell, argv validado).
func TestRun(ctx context.Context, opts TestRunOptions) (TypedExecResult, error) {
	target := strings.TrimSpace(opts.Target)
	filter := strings.TrimSpace(opts.Filter)

	if target != "" {
		if err := validateSafeRelToken(target); err != nil {
			return TypedExecResult{}, fmt.Errorf("target inválido: %w", err)
		}
	}
	if filter != "" {
		if len(filter) > 128 || strings.HasPrefix(filter, "-") || strings.ContainsAny(filter, "\n\r\x00;|&><`$(){}%^!") {
			return TypedExecResult{}, errors.New("filter inválido em test_run")
		}
	}

	var bin string
	var args []string

	switch opts.Runner {
	case "go":
		bin = "go"
		args = []string{"test"}
		if opts.Verbose {
			args = append(args, "-v")
		}
		if filter != "" {
			args = append(args, "-run", filter)
		}
		if target != "" {
			args = append(args, target)
		} else {
			args = append(args, "./...")
		}
	case "cargo":
		bin = "cargo"
		args = []string{"test"}
		if filter != "" {
			args = append(args, filter)
		}
	case "npm":
		bin = "npm"
		if runtime.GOOS == "windows" {
			bin = "npm.cmd"
		}
		args = []string{"test"}
	case "pytest":
		bin = "pytest"
		args = []string{}
		if opts.Verbose {
			args = append(args, "-v")
		}
		if filter != "" {
			args = append(args, "-k", filter)
		}
		if target != "" {
			args = append(args, target)
		}
	default:
		return TypedExecResult{}, fmt.Errorf("runner inválido %q (use: go, cargo, npm, pytest)", opts.Runner)
	}

	timeout := time.Duration(opts.TimeoutSec) * time.Second
	if timeout <= 0 {
		timeout = 60 * time.Second
	}
	return runDirectBinary(ctx, opts.Dir, bin, args, timeout)
}

// ---------- check_run ----------

type CheckRunOptions struct {
	Dir        string
	Preset     string // build|typecheck|lint|test
	Runner     string // auto|go|cargo|npm|pnpm|bun|pytest|dotnet|make (vazio=auto)
	Bin        string // ação customizada: binário simples no PATH (sem shell)
	Args       []string
	TimeoutSec int
}

func detectRunner(dir string) string {
	for _, c := range []struct{ file, runner string }{
		{"go.mod", "go"}, {"Cargo.toml", "cargo"}, {"package.json", "npm"},
		{"pyproject.toml", "pytest"}, {"requirements.txt", "pytest"}, {"Makefile", "make"},
	} {
		if _, err := os.Stat(filepath.Join(dir, c.file)); err == nil {
			return c.runner
		}
	}
	if entries, err := os.ReadDir(dir); err == nil {
		for _, e := range entries {
			if strings.HasSuffix(e.Name(), ".csproj") || strings.HasSuffix(e.Name(), ".sln") {
				return "dotnet"
			}
		}
	}
	return ""
}

func presetCommand(preset, runner string) (string, []string, error) {
	win := runtime.GOOS == "windows"
	npmBin := func(n string) string {
		if win && (n == "npm" || n == "pnpm" || n == "bun") {
			return n + ".cmd"
		}
		return n
	}
	switch runner {
	case "go":
		switch preset {
		case "build":
			return "go", []string{"build", "./..."}, nil
		case "typecheck":
			return "go", []string{"vet", "./..."}, nil
		case "lint":
			return "go", []string{"vet", "./..."}, nil
		case "test":
			return "go", []string{"test", "./..."}, nil
		}
	case "cargo":
		switch preset {
		case "build":
			return "cargo", []string{"build"}, nil
		case "typecheck":
			return "cargo", []string{"check"}, nil
		case "lint":
			return "cargo", []string{"clippy", "--", "-D", "warnings"}, nil
		case "test":
			return "cargo", []string{"test"}, nil
		}
	case "npm", "pnpm", "bun":
		// scripts do package.json: build/typecheck/lint/test
		return npmBin(runner), []string{"run", preset}, nil
	case "pytest":
		switch preset {
		case "test":
			return "pytest", []string{}, nil
		case "lint":
			return "ruff", []string{"check", "."}, nil
		case "typecheck":
			return "mypy", []string{"."}, nil
		case "build":
			return "python", []string{"-m", "compileall", "-q", "."}, nil
		}
	case "dotnet":
		switch preset {
		case "build", "typecheck":
			return "dotnet", []string{"build"}, nil
		case "lint":
			return "dotnet", []string{"format", "--verify-no-changes"}, nil
		case "test":
			return "dotnet", []string{"test"}, nil
		}
	case "make":
		return "make", []string{preset}, nil
	}
	return "", nil, fmt.Errorf("preset/runner inválido: %s/%s", preset, runner)
}

// CheckRun: preset tipado ou bin+args configurável, sempre exec direto sem shell.
func CheckRun(ctx context.Context, opts CheckRunOptions) (TypedExecResult, error) {
	timeout := time.Duration(opts.TimeoutSec) * time.Second
	if timeout <= 0 {
		timeout = 120 * time.Second
	}
	if bin := strings.TrimSpace(opts.Bin); bin != "" {
		if strings.ContainsAny(bin, `/\`) || strings.ContainsAny(bin, " \t\n\r;|&><`$(){}") {
			return TypedExecResult{}, errors.New("bin deve ser nome simples de binário no PATH (sem caminho/shell)")
		}
		if len(opts.Args) > 32 {
			return TypedExecResult{}, errors.New("args acima de 32 itens")
		}
		for _, a := range opts.Args {
			if len(a) > 512 || strings.ContainsAny(a, "\n\r\x00") {
				return TypedExecResult{}, errors.New("arg inválido em check_run")
			}
		}
		return runDirectBinary(ctx, opts.Dir, bin, opts.Args, timeout)
	}
	preset := strings.TrimSpace(opts.Preset)
	switch preset {
	case "build", "typecheck", "lint", "test":
	default:
		return TypedExecResult{}, fmt.Errorf("preset inválido %q (use: build, typecheck, lint, test) ou bin+args", preset)
	}
	runner := strings.TrimSpace(opts.Runner)
	if runner == "" || runner == "auto" {
		runner = detectRunner(opts.Dir)
		if runner == "" {
			return TypedExecResult{}, errors.New("nenhum projeto detectado no cwd (go.mod/Cargo.toml/package.json/pyproject/Makefile/.csproj); informe runner ou bin+args")
		}
	}
	bin, args, err := presetCommand(preset, runner)
	if err != nil {
		return TypedExecResult{}, err
	}
	if len(opts.Args) > 0 {
		for _, a := range opts.Args {
			// Preset é ação tipada: arg extra é alvo/caminho, nunca flag.
			// Flag livre aqui vira execução arbitrária (ex.: go test
			// -exec, cargo --config, npm --prefix) sem aprovação (DD-01).
			if len(a) > 512 || strings.ContainsAny(a, "\n\r\x00;|&><`$(){}") || strings.HasPrefix(a, "-") {
				return TypedExecResult{}, errors.New("arg extra inválido em check_run preset (flags não são permitidas; use bin+args com aprovação)")
			}
		}
		args = append(args, opts.Args...)
	}
	return runDirectBinary(ctx, opts.Dir, bin, args, timeout)
}
