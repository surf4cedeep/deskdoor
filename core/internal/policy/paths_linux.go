//go:build linux

package policy

import (
	"os"
	"path/filepath"
)

func validatePlatformPath(_ string) error {
	return nil
}

func normalizeForCompare(p string) string {
	return p
}

func platformProtectedPaths() []string {
	paths := append(commonHomeProtected(), "/etc/shadow", "/etc/gshadow")
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		paths = append(paths,
			filepath.Join(home, ".local", "share", "keyrings"),
			filepath.Join(home, ".config", "google-chrome"),
			filepath.Join(home, ".config", "chromium"),
			filepath.Join(home, ".mozilla"),
			filepath.Join(home, ".local", "share", "1Password"),
			filepath.Join(home, ".local", "share", "Bitwarden"),
			filepath.Join(home, ".config", "BraveSoftware"),
			filepath.Join(home, ".config", "microsoft-edge"),
			filepath.Join(home, ".config", "vivaldi"),
			filepath.Join(home, ".config", "opera"),
		)
	}
	return paths
}
