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

// IsProtected checa diretórios blindados (incluindo tsnetDir) e nomes de arquivos secretos.
func IsProtected(canonicalPath, tsnetDir string) bool {
	if tsnetDir != "" {
		if resolvedTsnet, err := ResolvePath(tsnetDir, tsnetDir); err == nil {
			if IsWithin(resolvedTsnet, canonicalPath) {
				return true
			}
		}
	}

	base := strings.ToLower(filepath.Base(canonicalPath))
	if base == ".env" || strings.HasPrefix(base, ".env.") ||
		strings.HasSuffix(base, ".pem") || strings.HasSuffix(base, ".key") ||
		base == "id_rsa" || base == "id_ed25519" {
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
	}
}

func reverseStrings(in []string) []string {
	out := make([]string, len(in))
	for i := range in {
		out[len(in)-1-i] = in[i]
	}
	return out
}
