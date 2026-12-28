//go:build linux

package executor

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"syscall"
	"time"
)

func runPlatformShell(
	ctx context.Context,
	command, cwd string,
	asAdmin bool,
	admin *AdminVault,
	stdout, stderr io.Writer,
) (waitErr error, startErr error) {
	shell := "/bin/bash"
	if _, err := exec.LookPath(shell); err != nil {
		shell = "/bin/sh"
	}

	useSudo := asAdmin && !IsProcessElevated()
	var (
		cmd          *exec.Cmd
		passwordless bool
		passCopy     []byte
	)

	if useSudo {
		if admin == nil {
			return nil, errors.New("modo admin (sudo) não inicializado")
		}
		ok, pwless, cp := admin.Credentials()
		if !ok {
			return nil, errors.New("modo admin (sudo) não desbloqueado no painel do DeskDoor")
		}
		passwordless = pwless
		passCopy = cp
		defer zeroBytes(passCopy)

		sudoPath, err := resolveSudoPath()
		if err != nil {
			return nil, err
		}
		if passwordless {
			cmd = exec.Command(sudoPath, "-n", "--", shell, "-c", command)
		} else {
			// -k força leitura da linha 1 do stdin pelo sudo, garantindo que a senha nunca vaze ao bash filho.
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
		var err error
		stdinPipe, err = cmd.StdinPipe()
		if err != nil {
			return nil, err
		}
	}

	if err := cmd.Start(); err != nil {
		if stdinPipe != nil {
			_ = stdinPipe.Close()
		}
		return nil, err
	}

	if stdinPipe != nil {
		line := make([]byte, len(passCopy)+1)
		copy(line, passCopy)
		line[len(passCopy)] = '\n'
		_, _ = stdinPipe.Write(line)
		zeroBytes(line)
		_ = stdinPipe.Close()
	}

	done := make(chan error, 1)
	go func() {
		done <- cmd.Wait()
	}()

	select {
	case err := <-done:
		return err, nil
	case <-ctx.Done():
		pgid := cmd.Process.Pid
		terminatePGID(pgid, useSudo, passwordless, passCopy, "TERM")

		select {
		case err := <-done:
			return err, nil
		case <-time.After(1500 * time.Millisecond):
			terminatePGID(pgid, useSudo, passwordless, passCopy, "KILL")
			return <-done, nil
		}
	}
}

func terminatePGID(pgid int, useSudo, passwordless bool, pass []byte, sig string) {
	if !useSudo {
		s := syscall.SIGTERM
		if sig == "KILL" {
			s = syscall.SIGKILL
		}
		_ = syscall.Kill(-pgid, s)
		return
	}

	// Processo filho rodou sob UID 0 via sudo: precisa de sudo para sinalizar o grupo sem EPERM.
	target := fmt.Sprintf("-%d", pgid)
	sudoPath, err := resolveSudoPath()
	if err != nil {
		return
	}
	var kcmd *exec.Cmd
	if passwordless {
		kcmd = exec.Command(sudoPath, "-n", "--", killBinaryPath(), "-"+sig, "--", target)
	} else {
		kcmd = exec.Command(sudoPath, "-k", "-S", "-p", "", "--", killBinaryPath(), "-"+sig, "--", target)
		buf := make([]byte, len(pass)+1)
		copy(buf, pass)
		buf[len(pass)] = '\n'
		kcmd.Stdin = bytes.NewReader(buf)
		defer zeroBytes(buf)
	}
	_ = kcmd.Run()
}
