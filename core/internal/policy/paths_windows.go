//go:build windows

package policy

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
)

func validatePlatformPath(raw string) error {
	// Bloqueia caminhos UNC (\\servidor\share) e dispositivos Win32 (\\.\ ou \\?\)
	if strings.HasPrefix(raw, `\\`) || strings.HasPrefix(raw, `//`) {
		return errors.New("caminhos UNC ou de dispositivo Windows não são permitidos")
	}
	return nil
}

func normalizeForCompare(p string) string {
	return strings.ToLower(p)
}

func platformProtectedPaths() []string {
	paths := commonHomeProtected()
	if appData := os.Getenv("APPDATA"); appData != "" {
		paths = append(paths,
			filepath.Join(appData, "Microsoft", "Credentials"),
			filepath.Join(appData, "Microsoft", "Protect"),
		)
	}
	if localAppData := os.Getenv("LOCALAPPDATA"); localAppData != "" {
		paths = append(paths,
			filepath.Join(localAppData, "Google", "Chrome", "User Data"),
			filepath.Join(localAppData, "Microsoft", "Edge", "User Data"),
		)
	}
	return paths
}
