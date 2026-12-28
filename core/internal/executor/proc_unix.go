//go:build !windows

package executor

import (
	"errors"
	"io"
	"os/exec"
	"syscall"
	"time"
)

// startPlatformProc: PGID próprio — kill no grupo mata a árvore inteira.
func startPlatformProc(command, cwd string, asAdmin bool, admin *AdminVault, stdout, stderr io.Writer) (kill func(), wait func() error, err error) {
	shell := "/bin/bash"
	if _, err := exec.LookPath(shell); err != nil {
		shell = "/bin/sh"
	}
	useSudo := asAdmin && !IsProcessElevated()
	var cmd *exec.Cmd
	var passwordless bool
	var passCopy []byte
	if useSudo {
		if admin == nil {
			return nil, nil, errors.New("modo admin (sudo) não inicializado")
		}
		ok, pwless, cp := admin.Credentials()
		if !ok {
			return nil, nil, errors.New("modo admin (sudo) não desbloqueado no painel do DeskDoor")
		}
		passwordless, passCopy = pwless, cp
		sudoPath, err := resolveSudoPath()
		if err != nil {
			return nil, nil, err
		}
		if passwordless {
			cmd = exec.Command(sudoPath, "-n", "--", shell, "-c", command)
		} else {
			cmd = exec.Command(sudoPath, "-k", "-S", "-p", "", "--", shell, "-c", command)
		}
	} else {
		cmd = exec.Command(shell, "-c", command)
	}
	cmd.Dir = cwd
	cmd.Env = CleanEnv()
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	var stdinPipe io.WriteCloser
	if useSudo && !passwordless {
		stdinPipe, err = cmd.StdinPipe()
		if err != nil {
			return nil, nil, err
		}
	}
	if err := cmd.Start(); err != nil {
		if stdinPipe != nil {
			_ = stdinPipe.Close()
		}
		return nil, nil, err
	}
	if stdinPipe != nil {
		line := make([]byte, len(passCopy)+1)
		copy(line, passCopy)
		line[len(passCopy)] = '\n'
		_, _ = stdinPipe.Write(line)
		zeroBytes(line)
		_ = stdinPipe.Close()
	}
	pgid := cmd.Process.Pid
	kill = func() {
		terminatePGID(pgid, useSudo, passwordless, passCopy, "TERM")
		go func() {
			time.Sleep(1500 * time.Millisecond)
			terminatePGID(pgid, useSudo, passwordless, passCopy, "KILL")
		}()
	}
	wait = func() error {
		err := cmd.Wait()
		if passCopy != nil {
			zeroBytes(passCopy)
		}
		return err
	}
	return kill, wait, nil
}
