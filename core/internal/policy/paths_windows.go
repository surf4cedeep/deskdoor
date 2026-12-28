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
	// NTFS ADS (".env::$DATA"), ponto/espaço final e nomes reservados
	// (CON, NUL, COM1...) contornam checagens por nome ou travam o open.
	return validateWindowsPathSyntax(raw)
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
			filepath.Join(appData, "1Password"),
			filepath.Join(appData, "Bitwarden"),
			filepath.Join(appData, "GitHub CLI"),
			filepath.Join(appData, "gcloud"),
			filepath.Join(appData, "Mozilla", "Firefox"),
			filepath.Join(appData, "Opera Software"),
		)
	}
	if localAppData := os.Getenv("LOCALAPPDATA"); localAppData != "" {
		paths = append(paths,
			filepath.Join(localAppData, "Google", "Chrome", "User Data"),
			filepath.Join(localAppData, "Microsoft", "Edge", "User Data"),
			filepath.Join(localAppData, "1Password"),
			filepath.Join(localAppData, "Bitwarden"),
			filepath.Join(localAppData, "npm-cache"),
			filepath.Join(localAppData, "BraveSoftware"),
			filepath.Join(localAppData, "Vivaldi"),
			filepath.Join(localAppData, "Mozilla", "Firefox"),
		)
	}
	return paths
}
