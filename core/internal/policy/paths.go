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

	base := strings.ToLower(filepath.Base(canonicalPath))
	if base == ".env" || strings.HasPrefix(base, ".env.") ||
		strings.HasSuffix(base, ".pem") || strings.HasSuffix(base, ".key") ||
		base == "id_rsa" || base == "id_ed25519" || base == ".npmrc" || base == ".netrc" {
		return true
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
	}
}

func reverseStrings(in []string) []string {
	out := make([]string, len(in))
	for i := range in {
		out[len(in)-1-i] = in[i]
	}
	return out
}
