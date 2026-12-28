//go:build linux

package executor

import (
	"fmt"
	"time"
)

const typedKillTimeout = 400 * time.Millisecond

// typedGrandchildCmd sobe um neto longevo (sleep 30) que herda o
// stdout do pai. Com exitParent, o pai sai na hora e só o neto segura
// o pipe; sem, o pai espera o neto (timeout/cancel têm que matar os dois).
func typedGrandchildCmd(pidFile string, exitParent bool) (string, []string) {
	script := fmt.Sprintf("sleep 30 & echo $! > %q; echo started", pidFile)
	if !exitParent {
		script += "; wait"
	}
	return "/bin/sh", []string{"-c", script}
}
