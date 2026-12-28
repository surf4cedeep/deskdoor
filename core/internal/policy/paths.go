package policy

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// ResolvePath canonicaliza um caminho relativo ao workspace e resolve symlinks/junções,
// mesmo quando o arquivo final ainda não existe (sobe até o ancestral existente).
func ResolvePath(workspaceRoot, rawPath string) (string, error) {
	if strings.TrimSpace(rawPath) == "" {
		rawPath = workspaceRoot
	}
	if err := validatePlatformPath(rawPath); err != nil {
		return "", err
	}

	target := rawPath
	if !filepath.IsAbs(target) {
		target = filepath.Join(workspaceRoot, target)
	}

	abs, err := filepath.Abs(target)
	if err != nil {
		return "", err
	}
	abs = filepath.Clean(abs)

	// Sobe até encontrar um diretório/arquivo existente para aplicar EvalSymlinks.
	curr := abs
	var tail []string
	for {
		resolved, err := filepath.EvalSymlinks(curr)
		if err == nil {
			parts := append([]string{resolved}, reverseStrings(tail)...)
			return filepath.Clean(filepath.Join(parts...)), nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		parent := filepath.Dir(curr)
		if parent == curr {
			return abs, nil
		}
		tail = append(tail, filepath.Base(curr))
		curr = parent
	}
}

// HasGitPathComponent reports whether any component of canonicalPath is
// ".git" (directory or staging worktree pointer file), case-insensitively.
// Writing there can plant executable git config (core.fsmonitor,
// diff.external, hooks) that a later automatic git_read would run, so
// policy denies such writes below L3-unlocked (DD-02).
func HasGitPathComponent(canonicalPath string) bool {
	for _, part := range strings.FieldsFunc(canonicalPath, func(r rune) bool {
		return r == '/' || r == '\\'
	}) {
		if strings.EqualFold(part, ".git") {
			return true
		}
	}
	return false
}

var win32ReservedNames = map[string]bool{
	"CON": true, "PRN": true, "AUX": true, "NUL": true,
	"COM1": true, "COM2": true, "COM3": true, "COM4": true, "COM5": true,
	"COM6": true, "COM7": true, "COM8": true, "COM9": true,
	"LPT1": true, "LPT2": true, "LPT3": true, "LPT4": true, "LPT5": true,
	"LPT6": true, "LPT7": true, "LPT8": true, "LPT9": true,
}

// validateWindowsPathSyntax rejects NTFS alternate-data-stream suffixes
// ("file::$DATA" / "file:stream"), trailing dot/space components and
// reserved Win32 device names (DD-08). Pure function of the raw path so it
// is testable on any OS; only wired into ResolvePath on Windows, where a
// drive prefix ("C:\...") is the one legal colon.
func validateWindowsPathSyntax(raw string) error {
	rest := raw
	// Strip a drive prefix "X:" — the only legal colon in a Windows path.
	if len(rest) >= 2 && rest[1] == ':' &&
		((rest[0] >= 'A' && rest[0] <= 'Z') || (rest[0] >= 'a' && rest[0] <= 'z')) {
		rest = rest[2:]
	}
	for _, part := range strings.FieldsFunc(rest, func(r rune) bool {
		return r == '/' || r == '\\'
	}) {
		if part == "." || part == ".." {
			continue
		}
		if strings.Contains(part, ":") {
			return errors.New("fluxo de dados alternativo NTFS (':') não é permitido em caminhos")
		}
		if strings.HasSuffix(part, ".") || strings.HasSuffix(part, " ") {
			return errors.New("componente de caminho terminado em '.' ou espaço não é permitido no Windows")
		}
		stem := part
		if i := strings.IndexByte(stem, '.'); i >= 0 {
			stem = stem[:i]
		}
		if win32ReservedNames[strings.ToUpper(stem)] {
			return errors.New("nome reservado do Windows não é permitido em caminhos: " + part)
		}
	}
	return nil
}

// IsWithin verifica se target está dentro de root (ambos já canonicalizados).
func IsWithin(root, target string) bool {
	r := normalizeForCompare(filepath.Clean(root))
	t := normalizeForCompare(filepath.Clean(target))

	if r == t {
		return true
	}
	sep := string(filepath.Separator)
	if !strings.HasSuffix(r, sep) {
		r += sep
	}
	return strings.HasPrefix(t, r)
}

// IsDeskDoorConfigPath verifica se o caminho cai dentro do diretório de configuração
// do DeskDoor inteiro (upstreams.json, cofre DPAPI, tsnet, etc.) — sempre bloqueado no policy.
func IsDeskDoorConfigPath(canonicalPath, configDir, tsnetDir string) bool {
	dirs := deskDoorConfigDirs(configDir, tsnetDir)
	for _, d := range dirs {
		if d == "" {
			continue
		}
		if resolved, err := ResolvePath(d, d); err == nil {
			if IsWithin(resolved, canonicalPath) {
				return true
			}
		} else if IsWithin(d, canonicalPath) {
			return true
		}
	}
	return false
}

func deskDoorConfigDirs(configDir, tsnetDir string) []string {
	var dirs []string
	if configDir != "" {
		dirs = append(dirs, configDir)
	}
	if tsnetDir != "" {
		dirs = append(dirs, tsnetDir)
	}
	if envCfg := strings.TrimSpace(os.Getenv("DESKDOOR_CONFIG_DIR")); envCfg != "" {
		dirs = append(dirs, filepath.Clean(envCfg))
	}
	if envState := strings.TrimSpace(os.Getenv("DESKDOOR_STATE_DIR")); envState != "" {
		dirs = append(dirs, filepath.Clean(envState))
	}
	if userCfg, err := os.UserConfigDir(); err == nil && userCfg != "" {
		dirs = append(dirs, filepath.Join(userCfg, "deskdoor"))
	}
	return dirs
}

// IsProtected checa diretórios blindados (incluindo todo o diretório de config do DeskDoor)
// e nomes de arquivos secretos.
func IsProtected(canonicalPath, tsnetDir string) bool {
	return IsProtectedWithConfig(canonicalPath, "", tsnetDir)
}

func IsProtectedWithConfig(canonicalPath, configDir, tsnetDir string) bool {
	if IsDeskDoorConfigPath(canonicalPath, configDir, tsnetDir) {
		return true
	}

	// Normalize away an NTFS ADS suffix / trailing dot-space so that
	// ".env::$DATA" or ".env." cannot dodge the name check (DD-08).
	// ResolvePath already rejects these on Windows; this is defense in
	// depth for paths built by other callers.
	base := strings.ToLower(filepath.Base(canonicalPath))
	if i := strings.IndexByte(base, ':'); i >= 0 {
		base = base[:i]
	}
	base = strings.TrimRight(base, ". ")
	if isProtectedBaseName(base) {
		return true
	}
	// Arquivos de credencial identificados pelo caminho, não só pelo
	// nome (DD-17): cargo, containers, gcloud.
	slash := strings.ToLower(strings.ReplaceAll(canonicalPath, "\\", "/"))
	for _, suffix := range []string{
		"/.cargo/credentials", "/.cargo/credentials.toml",
		"/containers/auth.json", "/.config/gcloud/credentials.db",
		"/.docker/config.json",
	} {
		if strings.HasSuffix(slash, suffix) {
			return true
		}
	}

	for _, dir := range platformProtectedPaths() {
		if resolved, err := ResolvePath(dir, dir); err == nil {
			if IsWithin(resolved, canonicalPath) {
				return true
			}
		} else if IsWithin(dir, canonicalPath) {
			return true
		}
	}
	return false
}

// isProtectedBaseName casa nomes de arquivo de segredo em qualquer
// pasta (DD-17). Chave privada SSH é id_* sem .pub; certificado/
// keystore por extensão.
func isProtectedBaseName(base string) bool {
	switch base {
	case ".env", ".npmrc", ".netrc", ".pypirc", ".git-credentials",
		".vault-token", ".pgpass", ".boto", ".s3cfg", ".dockercfg":
		return true
	}
	if strings.HasPrefix(base, ".env.") {
		return true
	}
	if strings.HasPrefix(base, "id_") && !strings.HasSuffix(base, ".pub") {
		return true
	}
	for _, ext := range []string{".pem", ".key", ".ppk", ".p12", ".pfx", ".keystore", ".jks"} {
		if strings.HasSuffix(base, ext) {
			return true
		}
	}
	return false
}

func commonHomeProtected() []string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return nil
	}
	return []string{
		filepath.Join(home, ".ssh"),
		filepath.Join(home, ".aws"),
		filepath.Join(home, ".gnupg"),
		filepath.Join(home, ".kube"),
		filepath.Join(home, ".docker", "config.json"),
		filepath.Join(home, ".azure"),
		filepath.Join(home, ".config", "gcloud"),
		filepath.Join(home, ".config", "gh"),
		filepath.Join(home, ".config", "1Password"),
		filepath.Join(home, ".config", "Bitwarden"),
		filepath.Join(home, ".config", "op"),
		filepath.Join(home, ".npmrc"),
		filepath.Join(home, ".config", "npm"),
		filepath.Join(home, ".git-credentials"),
		filepath.Join(home, ".pypirc"),
		filepath.Join(home, ".vault-token"),
		filepath.Join(home, ".pgpass"),
		filepath.Join(home, ".cargo", "credentials"),
		filepath.Join(home, ".cargo", "credentials.toml"),
		filepath.Join(home, ".config", "containers"),
		filepath.Join(home, ".password-store"),
	}
}

func reverseStrings(in []string) []string {
	out := make([]string, len(in))
	for i := range in {
		out[len(in)-1-i] = in[i]
	}
	return out
}
