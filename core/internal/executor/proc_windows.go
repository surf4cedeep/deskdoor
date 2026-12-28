//go:build windows

package executor

import (
	"errors"
	"io"
	"os/exec"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// startPlatformProc: Job Object KILL_ON_JOB_CLOSE — fechar o job mata a árvore inteira.
func startPlatformProc(command, cwd string, asAdmin bool, _ *AdminVault, stdout, stderr io.Writer) (kill func(), wait func() error, err error) {
	if asAdmin && !IsProcessElevated() {
		return nil, nil, errors.New("modo admin solicitado, mas o DeskDoor não está elevado via UAC")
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
	// Suspenso até entrar no job: filho spawnado antes da
	// atribuição nasceria fora da árvore e sobreviveria ao stop.
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW | windows.CREATE_SUSPENDED}

	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return nil, nil, err
	}
	var info windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))); err != nil {
		_ = windows.CloseHandle(job)
		return nil, nil, err
	}
	if err := cmd.Start(); err != nil {
		_ = windows.CloseHandle(job)
		return nil, nil, err
	}
	// Fail-closed: sem job não há garantia de matar a árvore, e
	// processo suspenso sem retomada nunca produziria saída.
	if err := assignToJobAndResume(job, cmd.Process.Pid); err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		_ = windows.CloseHandle(job)
		return nil, nil, err
	}
	var closeOnce sync.Once
	closeJob := func() { closeOnce.Do(func() { _ = windows.CloseHandle(job) }) }
	kill = func() {
		_ = windows.TerminateJobObject(job, 1)
		closeJob()
	}
	wait = func() error {
		err := cmd.Wait()
		closeJob()
		return err
	}
	return kill, wait, nil
}
