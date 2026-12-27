//go:build !windows

package staging

import "os/exec"

func configureCmd(_ *exec.Cmd) {}
