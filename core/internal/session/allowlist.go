package session

import (
	"runtime"
	"strings"
)

// blockedAllowlistExecutables lista interpretadores, shells, launchers e comandos
// destrutivos/de rede que NUNCA podem receber auto-aprovação por padrão em L1_GUARDED.
var blockedAllowlistExecutables = map[string]struct{}{
	"sh": {}, "bash": {}, "zsh": {}, "dash": {}, "fish": {}, "ksh": {}, "csh": {}, "tcsh": {},
	"cmd": {}, "powershell": {}, "pwsh": {},
	"python": {}, "python2": {}, "python3": {}, "py": {},
	"node": {}, "deno": {}, "bun": {},
	"perl": {}, "ruby": {}, "php": {}, "lua": {},
	"awk": {}, "gawk": {}, "nawk": {}, "sed": {},
	"env": {}, "sudo": {}, "su": {}, "doas": {}, "runas": {},
	"xargs": {}, "find": {}, "eval": {}, "exec": {},
	"wscript": {}, "cscript": {}, "mshta": {}, "rundll32": {},
	"reg": {}, "regedit": {}, "sc": {}, "schtasks": {}, "certutil": {}, "bitsadmin": {},
	"curl": {}, "wget": {}, "iwr": {}, "irm": {},
	"nc": {}, "ncat": {}, "netcat": {}, "socat": {},
	"ssh": {}, "scp": {}, "sftp": {}, "rsync": {},
	"rm": {}, "rmdir": {}, "del": {}, "erase": {},
	"chmod": {}, "chown": {}, "dd": {}, "mkfs": {}, "fdisk": {}, "diskpart": {}, "format": {},
	"kill": {}, "pkill": {}, "killall": {}, "taskkill": {},
}

// sensitiveArgSubstrings bloqueia auto-aprovação em L1 quando algum argumento
// referencia segredos, credenciais ou o diretório de configuração do DeskDoor.
var sensitiveArgSubstrings = []string{
	".env",
	".ssh",
	".aws",
	".kube",
	".gnupg",
	".npmrc",
	".pypirc",
	".netrc",
	"id_rsa",
	"id_ed25519",
	".pem",
	".key",
	"deskdoor",
	"tailscaled.state",
	"upstreams.json",
	"vault.dpapi",
}

func hasShellMetachar(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '\n' || c == '\r' || c == 0 || (c < 0x20 && c != '\t') || c == 0x7f {
			return true
		}
		switch c {
		case ';', '|', '&', '>', '<', '`', '$', '(', ')', '{', '}', '%', '^', '!':
			return true
		}
	}
	return false
}

// splitSimpleCommand tokeniza comandos simples com aspas simples/duplas balanceadas.
// Retorna ok=false se houver aspa não fechada ou nenhum token.
func splitSimpleCommand(raw string) ([]string, bool) {
	var tokens []string
	var cur strings.Builder
	inToken := false
	var quote byte

	for i := 0; i < len(raw); i++ {
		c := raw[i]
		if quote != 0 {
			if c == quote {
				quote = 0
				continue
			}
			cur.WriteByte(c)
			continue
		}
		if c == '\'' || c == '"' {
			quote = c
			inToken = true
			continue
		}
		if c == ' ' || c == '\t' {
			if inToken {
				tokens = append(tokens, cur.String())
				cur.Reset()
				inToken = false
			}
			continue
		}
		cur.WriteByte(c)
		inToken = true
	}

	if quote != 0 {
		return nil, false
	}
	if inToken {
		tokens = append(tokens, cur.String())
	}
	if len(tokens) == 0 {
		return nil, false
	}
	return tokens, true
}

func normalizeExecutableName(exe string) (string, bool) {
	if exe == "" {
		return "", false
	}
	// Não permite caminhos relativos/absolutos nem wildcards no executável da allowlist.
	if strings.ContainsAny(exe, `/\*?[`) {
		return "", false
	}
	low := strings.ToLower(exe)
	for _, ext := range []string{".exe", ".bat", ".cmd", ".com", ".ps1"} {
		if strings.HasSuffix(low, ext) {
			low = strings.TrimSuffix(low, ext)
			break
		}
	}
	if low == "" {
		return "", false
	}
	return low, true
}

func argEscapesOrTouchesSensitive(arg string) bool {
	if arg == "" {
		return false
	}
	// Bloqueia path traversal (..), home (~), caminhos absolutos (/, \, C:\, \\server).
	if strings.HasPrefix(arg, "~") || strings.HasPrefix(arg, "/") || strings.HasPrefix(arg, `\`) {
		return true
	}
	if len(arg) >= 2 && ((arg[0] >= 'A' && arg[0] <= 'Z') || (arg[0] >= 'a' && arg[0] <= 'z')) && arg[1] == ':' {
		return true
	}
	norm := strings.ReplaceAll(arg, `\`, "/")
	for _, seg := range strings.Split(norm, "/") {
		if seg == ".." {
			return true
		}
	}
	low := strings.ToLower(norm)
	for _, sub := range sensitiveArgSubstrings {
		if strings.Contains(low, sub) {
			return true
		}
	}
	return false
}

// hasDangerousToolArgs bloqueia auto-aprovação de formas perigosas de
// ferramentas multi-subcomando, mesmo com padrão salvo manualmente:
// o padrão sugerido é preso ao subcomando, mas os argumentos depois
// dele variam ("go test *" não pode liberar "go test -exec=...").
// Vale para padrão e para comando (MatchSafeAllowPattern exige os dois).
func hasDangerousToolArgs(exe string, tokens []string) bool {
	if len(tokens) < 2 {
		return false
	}
	sub := strings.ToLower(tokens[1])
	args := tokens[2:]
	flagName := func(a string) string {
		if i := strings.IndexByte(a, '='); i >= 0 {
			return a[:i]
		}
		return a
	}
	switch exe {
	case "kubectl":
		if sub == "get" || sub == "describe" {
			// Sem recurso preso, ou recurso que expõe segredo, nunca
			// auto-aprova: "kubectl get *", "kubectl get secret".
			if len(args) == 0 || args[0] == "*" || strings.HasPrefix(args[0], "-") {
				return true
			}
			res := strings.ToLower(args[0])
			if i := strings.IndexByte(res, '/'); i >= 0 {
				res = res[:i]
			}
			for _, bad := range []string{"secret", "configmap", "serviceaccount", "token", "all"} {
				if res == bad || res == bad+"s" || strings.Contains(res, ","+bad) || strings.HasPrefix(res, bad+",") {
					return true
				}
			}
		}
	case "git":
		for _, a := range args {
			// --output escreve arquivo; --ext-diff executa driver externo.
			if a == "--ext-diff" || flagName(a) == "--output" {
				return true
			}
		}
		if sub == "branch" {
			for _, a := range args {
				switch flagName(a) {
				case "-D", "-d", "-m", "-M", "-f", "-c", "-C", "-u",
					"--force", "--delete", "--move", "--copy",
					"--edit-description", "--set-upstream-to", "--unset-upstream":
					return true
				}
			}
		}
	case "docker":
		// inspect expõe Env/config completa do container (segredos).
		if sub == "inspect" {
			return true
		}
	case "go":
		// build escreve binário (-o) e roda codegen; sem auto-aprovação.
		if sub == "build" {
			return true
		}
		for _, a := range args {
			switch flagName(a) {
			case "-exec", "-toolexec", "-vettool", "-o",
				"-ldflags", "-gcflags", "-asmflags", "-overlay":
				return true
			}
		}
	case "cargo":
		// Qualquer subcomando de compilação executa build.rs/scripts
		// do workspace antes de qualquer teste rodar.
		switch sub {
		case "build", "check", "clippy", "test", "run", "bench", "doc":
			return true
		}
	}
	return false
}

// IsSafeAllowPattern valida se um padrão de allowlist L1 é seguro para ser salvo.
func IsSafeAllowPattern(pattern string) bool {
	pattern = strings.TrimSpace(pattern)
	if pattern == "" || hasShellMetachar(pattern) {
		return false
	}
	tokens, ok := splitSimpleCommand(pattern)
	if !ok {
		return false
	}
	normExe, ok := normalizeExecutableName(tokens[0])
	if !ok {
		return false
	}
	if _, blocked := blockedAllowlistExecutables[normExe]; blocked {
		return false
	}
	if hasDangerousToolArgs(normExe, tokens) {
		return false
	}
	// Wildcard "*" só é permitido como último token inteiro (ex.: "pytest *", "go test *").
	for i := 1; i < len(tokens); i++ {
		tok := tokens[i]
		if tok == "*" {
			if i != len(tokens)-1 {
				return false
			}
			continue
		}
		if strings.ContainsAny(tok, "*?[") {
			return false
		}
	}
	return true
}

// IsSafeSimpleCommandForAllowlist verifica se o comando é um comando simples sem
// encadeamento, redirecionamento, subshell, escape de workspace ou alvos sensíveis.
func IsSafeSimpleCommandForAllowlist(command string) bool {
	command = strings.TrimSpace(command)
	if command == "" || hasShellMetachar(command) {
		return false
	}
	tokens, ok := splitSimpleCommand(command)
	if !ok {
		return false
	}
	normExe, ok := normalizeExecutableName(tokens[0])
	if !ok {
		return false
	}
	if _, blocked := blockedAllowlistExecutables[normExe]; blocked {
		return false
	}
	if hasDangerousToolArgs(normExe, tokens) {
		return false
	}
	for _, arg := range tokens[1:] {
		if argEscapesOrTouchesSensitive(arg) {
			return false
		}
	}
	return true
}

func sameExecutable(a, b string) bool {
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

// MatchSafeAllowPattern compara um comando seguro contra um padrão seguro da allowlist L1.
func MatchSafeAllowPattern(pattern, command string) bool {
	if !IsSafeAllowPattern(pattern) || !IsSafeSimpleCommandForAllowlist(command) {
		return false
	}
	patTokens, ok := splitSimpleCommand(strings.TrimSpace(pattern))
	if !ok {
		return false
	}
	cmdTokens, ok := splitSimpleCommand(strings.TrimSpace(command))
	if !ok {
		return false
	}
	if !sameExecutable(patTokens[0], cmdTokens[0]) {
		return false
	}

	hasTrailingWildcard := len(patTokens) >= 2 && patTokens[len(patTokens)-1] == "*"
	if hasTrailingWildcard {
		fixedPrefix := patTokens[1 : len(patTokens)-1]
		if len(cmdTokens)-1 < len(fixedPrefix) {
			return false
		}
		for i, want := range fixedPrefix {
			if cmdTokens[1+i] != want {
				return false
			}
		}
		return true
	}

	if len(cmdTokens) != len(patTokens) {
		return false
	}
	for i := 1; i < len(patTokens); i++ {
		if cmdTokens[i] != patTokens[i] {
			return false
		}
	}
	return true
}
