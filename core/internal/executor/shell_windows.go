//go:build windows

package executor

import (
	"context"
	"errors"
	"io"
	"os/exec"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

func runPlatformShell(
	ctx context.Context,
	command, cwd string,
	asAdmin bool,
	_ *AdminVault,
	stdout, stderr io.Writer,
) (waitErr error, startErr error) {
	if asAdmin && !IsProcessElevated() {
		return nil, errors.New("modo admin solicitado, mas o DeskDoor não está elevado via UAC")
	}

	shell := "pwsh.exe"
	if _, err := exec.LookPath(shell); err != nil {
		shell = "powershell.exe"
	}

	wrapped := "[Console]::OutputEncoding = [System.Text.Encoding]::UTF8; " + command
	cmd := exec.Command(shell, "-NoProfile", "-NonInteractive", "-Command", wrapped)
	cmd.Dir = cwd
	cmd.Env = CleanEnv()
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: windows.CREATE_NO_WINDOW,
	}

	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return nil, err
	}
	defer windows.CloseHandle(job)

	var info windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err := windows.SetInformationJobObject(
		job,
		windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)),
		uint32(unsafe.Sizeof(info)),
	); err != nil {
		return nil, err
	}

	if err := cmd.Start(); err != nil {
		return nil, err
	}

	if procH, err := windows.OpenProcess(
		windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE,
		false,
		uint32(cmd.Process.Pid),
	); err == nil {
		_ = windows.AssignProcessToJobObject(job, procH)
		_ = windows.CloseHandle(procH)
	}

	done := make(chan error, 1)
	go func() {
		done <- cmd.Wait()
	}()

	select {
	case err := <-done:
		return err, nil
	case <-ctx.Done():
		_ = windows.TerminateJobObject(job, 1)
		return <-done, nil
	}
}
