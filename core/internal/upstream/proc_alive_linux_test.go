//go:build linux

package upstream

import (
	"fmt"
	"os/exec"
	"syscall"
)

func isProcessAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || err == syscall.EPERM
}

func spawnTestGrandchild() (int, error) {
	cmd := exec.Command("/bin/sh", "-c", "sleep 45")
	if err := cmd.Start(); err != nil {
		return 0, fmt.Errorf("spawn grandchild: %w", err)
	}
	return cmd.Process.Pid, nil
}
