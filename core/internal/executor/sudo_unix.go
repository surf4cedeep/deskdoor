//go:build !windows

package executor

import (
	"errors"
	"os"
	"syscall"
)

// sudoCandidates são os únicos caminhos aceitos para o sudo (DD-11).
// "sudo" nu via PATH deixava um binário plantado num diretório
// gravável capturar a senha digitada no desbloqueio admin.
var sudoCandidates = []string{"/usr/bin/sudo", "/bin/sudo", "/usr/local/bin/sudo"}

// resolveSudoPath devolve o sudo absoluto, fail-closed: precisa
// existir, ser executável, pertencer ao root e ter setuid (como o
// sudo real). Sem candidato válido, modo admin não roda — nunca cai
// para o PATH.
func resolveSudoPath() (string, error) {
	return resolveSudoFrom(sudoCandidates, os.Stat)
}

func resolveSudoFrom(candidates []string, stat func(string) (os.FileInfo, error)) (string, error) {
	for _, path := range candidates {
		info, err := stat(path)
		if err != nil || info.IsDir() {
			continue
		}
		if info.Mode().Perm()&0o111 == 0 {
			continue
		}
		st, ok := info.Sys().(*syscall.Stat_t)
		if !ok || st.Uid != 0 {
			continue
		}
		if info.Mode()&os.ModeSetuid == 0 {
			continue
		}
		return path, nil
	}
	return "", errors.New("sudo não encontrado em caminho absoluto do sistema (/usr/bin/sudo); modo admin recusado")
}

// killBinaryPath é o kill absoluto para sinalizar grupo sob sudo;
// sem ele, usa o nome nu dentro do sudo (PATH seguro do sudo).
func killBinaryPath() string {
	for _, path := range []string{"/bin/kill", "/usr/bin/kill"} {
		if info, err := os.Stat(path); err == nil && !info.IsDir() && info.Mode().Perm()&0o111 != 0 {
			return path
		}
	}
	return "kill"
}
