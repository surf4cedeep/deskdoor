//go:build linux

package upstream

import (
	"os"
	"os/exec"
	"sort"
	"syscall"
	"time"
)

type isolatedProc struct {
	pgid int
}

var linuxSafeEnvAllowlist = []string{
	"PATH",
	"HOME",
	"USER",
	"LOGNAME",
	"LANG",
	"LC_ALL",
	"LC_CTYPE",
	"TERM",
	"TMPDIR",
	"XDG_CACHE_HOME",
	"XDG_RUNTIME_DIR",
}

func buildCleanEnv(plain map[string]string, secrets map[string][]byte) []string {
	envMap := make(map[string]string, len(linuxSafeEnvAllowlist)+len(plain)+len(secrets))

	for _, name := range linuxSafeEnvAllowlist {
		if val, ok := os.LookupEnv(name); ok {
			envMap[name] = val
		}
	}
	for k, v := range plain {
		envMap[k] = v
	}
	for k, v := range secrets {
		envMap[k] = string(v)
	}

	keys := make([]string, 0, len(envMap))
	for k := range envMap {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	out := make([]string, 0, len(keys))
	for _, k := range keys {
		out = append(out, k+"="+envMap[k])
	}
	return out
}

func startIsolatedProcess(cmd *exec.Cmd) (*isolatedProc, error) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Setpgid:   true,
		Pdeathsig: syscall.SIGTERM,
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return &isolatedProc{pgid: cmd.Process.Pid}, nil
}

func (p *isolatedProc) KillTree() {
	if p == nil || p.pgid <= 0 {
		return
	}
	_ = syscall.Kill(-p.pgid, syscall.SIGTERM)
	time.Sleep(150 * time.Millisecond)
	_ = syscall.Kill(-p.pgid, syscall.SIGKILL)
}
