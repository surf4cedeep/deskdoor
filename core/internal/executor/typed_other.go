//go:build !windows

package executor

import (
	"os/exec"
	"syscall"
)

// prepareTypedCmd puts the typed runner in its own process group so a
// timeout/cancel kills the whole tree (DD-12), not just the direct PID:
// grandchildren of test/check runners used to survive as orphans and,
// holding stdout open, block cmd.Wait past the timeout.
// afterStart is a no-op on Unix; cleanup SIGKILLs whatever is left in
// the group after Wait (daemonized grandchildren included).
func prepareTypedCmd(cmd *exec.Cmd) (afterStart func() error, cleanup func(), err error) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	killGroup := func() error {
		if cmd.Process == nil {
			return nil
		}
		// Negative PID = whole process group. ESRCH (group already
		// gone) is success for our purposes.
		if err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL); err != nil && err != syscall.ESRCH {
			return err
		}
		return nil
	}
	cmd.Cancel = killGroup
	return func() error { return nil }, func() { _ = killGroup() }, nil
}
