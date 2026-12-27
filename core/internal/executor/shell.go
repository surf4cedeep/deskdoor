package executor

import (
	"bytes"
	"context"
	"errors"
	"os/exec"
	"sync"
	"time"
)

const (
	DefaultShellTimeout = 60 * time.Second
	MaxShellOutputBytes = 64 * 1024 // 64 KB
)

type ShellResult struct {
	Stdout     string
	Stderr     string
	ExitCode   int
	DurationMS int64
	Truncated  bool
	TimedOut   bool
	Cancelled  bool
}

type cappedBuffer struct {
	mu        sync.Mutex
	buf       bytes.Buffer
	limit     int
	truncated bool
}

func (c *cappedBuffer) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	rem := c.limit - c.buf.Len()
	if rem <= 0 {
		c.truncated = true
		return len(p), nil
	}
	if len(p) > rem {
		c.buf.Write(p[:rem])
		c.truncated = true
		return len(p), nil
	}
	c.buf.Write(p)
	return len(p), nil
}

func (c *cappedBuffer) String() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.buf.String()
}

func (c *cappedBuffer) Truncated() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.truncated
}

func RunShell(parentCtx context.Context, command, cwd string, timeout time.Duration) (ShellResult, error) {
	return RunShellElevated(parentCtx, command, cwd, timeout, false, nil)
}

func RunShellElevated(
	parentCtx context.Context,
	command, cwd string,
	timeout time.Duration,
	asAdmin bool,
	admin *AdminVault,
) (ShellResult, error) {
	if timeout <= 0 {
		timeout = DefaultShellTimeout
	}
	ctx, cancel := context.WithTimeout(parentCtx, timeout)
	defer cancel()

	stdout := &cappedBuffer{limit: MaxShellOutputBytes}
	stderr := &cappedBuffer{limit: MaxShellOutputBytes}

	start := time.Now()
	waitErr, err := runPlatformShell(ctx, command, cwd, asAdmin, admin, stdout, stderr)
	dur := time.Since(start).Milliseconds()
	if err != nil {
		return ShellResult{DurationMS: dur}, err
	}

	res := ShellResult{
		Stdout:     stdout.String(),
		Stderr:     stderr.String(),
		DurationMS: dur,
		Truncated:  stdout.Truncated() || stderr.Truncated(),
	}

	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		res.TimedOut = true
		res.ExitCode = -1
		return res, nil
	}
	if errors.Is(ctx.Err(), context.Canceled) {
		res.Cancelled = true
		res.ExitCode = -1
		return res, nil
	}

	if waitErr != nil {
		var exitErr *exec.ExitError
		if errors.As(waitErr, &exitErr) {
			res.ExitCode = exitErr.ExitCode()
		} else {
			res.ExitCode = -1
		}
	}
	return res, nil
}

