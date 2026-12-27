//go:build linux

package executor

import (
	"fmt"
	"syscall"
)

func spawnPersistentChildCommand(pidFile string) string {
	return fmt.Sprintf("sleep 30 & echo $! > %q; wait", pidFile)
}

func largeOutputCommand() string {
	return "head -c 90000 /dev/zero | tr '\\0' 'A'"
}

func isProcessAlive(pid int) bool {
	err := syscall.Kill(pid, 0)
	return err == nil || err == syscall.EPERM
}
