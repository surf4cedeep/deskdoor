//go:build windows

package executor

import (
	"os/exec"
	"syscall"
)

func configureTypedCmd(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
}
