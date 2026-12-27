package executor

import (
	"os"
	"sort"
	"strings"
)

// CleanEnv devolve só variáveis operacionais/toolchain conhecidas.
// Segredos do ambiente do dono (tokens, chaves de nuvem) nunca vão pros filhos.
func CleanEnv() []string {
	allow := []string{
		"PATH", "PATHEXT", "HOME", "USER", "LOGNAME", "USERPROFILE", "HOMEDRIVE", "HOMEPATH",
		"APPDATA", "LOCALAPPDATA", "PROGRAMFILES", "PROGRAMFILES(X86)", "COMMONPROGRAMFILES",
		"SYSTEMROOT", "SYSTEMDRIVE", "WINDIR", "COMSPEC", "TEMP", "TMP", "TMPDIR",
		"LANG", "LC_ALL", "LC_CTYPE", "TERM", "SHELL", "XDG_CACHE_HOME", "XDG_RUNTIME_DIR", "XDG_CONFIG_HOME",
		"OS", "NUMBER_OF_PROCESSORS", "PROCESSOR_ARCHITECTURE",
		"GOPATH", "GOROOT", "GOCACHE", "CARGO_HOME", "RUSTUP_HOME", "JAVA_HOME", "DOTNET_ROOT",
		"VIRTUAL_ENV", "NODE_ENV", "CI",
	}
	seen := map[string]bool{}
	out := []string{}
	for _, name := range allow {
		up := strings.ToUpper(name)
		if seen[up] {
			continue
		}
		seen[up] = true
		if v, ok := os.LookupEnv(name); ok {
			out = append(out, name+"="+v)
		}
	}
	sort.Strings(out)
	return out
}
