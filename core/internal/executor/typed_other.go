//go:build !windows

package executor

import "os/exec"

func configureTypedCmd(_ *exec.Cmd) {}
