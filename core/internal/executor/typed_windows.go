//go:build windows

package executor

import (
	"errors"
	"fmt"
	"os/exec"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// prepareTypedCmd runs the typed runner inside a Job Object with
// KILL_ON_JOB_CLOSE so a timeout/cancel kills the whole tree (DD-12),
// not just the direct PID. The process is created suspended and only
// resumed after it is assigned to the job, so it cannot spawn a
// grandchild outside the job in between. cleanup closes the job,
// which kills anything still inside it.
func prepareTypedCmd(cmd *exec.Cmd) (afterStart func() error, cleanup func(), err error) {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return nil, nil, fmt.Errorf("criar job object: %w", err)
	}
	var info windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))); err != nil {
		_ = windows.CloseHandle(job)
		return nil, nil, fmt.Errorf("configurar job object: %w", err)
	}

	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: windows.CREATE_NO_WINDOW | windows.CREATE_SUSPENDED,
	}
	var closeOnce sync.Once
	closeJob := func() { closeOnce.Do(func() { _ = windows.CloseHandle(job) }) }
	cmd.Cancel = func() error {
		// Terminate the whole tree now; closing the job in cleanup
		// is the backstop (KILL_ON_JOB_CLOSE). Killing the direct PID
		// is the second backstop: if assignment to the job failed, or
		// Cancel raced ahead of it, TerminateJobObject hits an empty
		// job and the suspended direct process would survive Wait
		// forever.
		jobErr := windows.TerminateJobObject(job, 1)
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		return jobErr
	}
	afterStart = func() error {
		return assignToJobAndResume(job, cmd.Process.Pid)
	}
	return afterStart, closeJob, nil
}

// assignToJobAndResume atribui um processo criado com
// CREATE_SUSPENDED ao job e só então retoma as threads. Sem a
// suspensão, o processo pode spawnar um filho antes da atribuição
// (basta o pai ser desescalonado entre Start e Assign) e esse filho
// nasce fora do job: TerminateJobObject não o alcança e ele fica
// órfão. Erro aqui é fail-closed no chamador, que mata o PID direto.
func assignToJobAndResume(job windows.Handle, pid int) error {
	procH, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(pid))
	if err != nil {
		return fmt.Errorf("abrir processo para o job object: %w", err)
	}
	assignErr := windows.AssignProcessToJobObject(job, procH)
	_ = windows.CloseHandle(procH)
	if assignErr != nil {
		return fmt.Errorf("atribuir processo ao job object: %w", assignErr)
	}
	return resumeProcessThreads(uint32(pid))
}

// resumeProcessThreads resumes every thread of a CREATE_SUSPENDED
// process. Fail-closed: any error leaves the caller to terminate the
// job instead of hanging on a suspended process.
func resumeProcessThreads(pid uint32) error {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPTHREAD, 0)
	if err != nil {
		return fmt.Errorf("snapshot de threads: %w", err)
	}
	defer windows.CloseHandle(snap)

	var entry windows.ThreadEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	resumed := 0
	for err := windows.Thread32First(snap, &entry); ; err = windows.Thread32Next(snap, &entry) {
		if err != nil {
			if errors.Is(err, windows.ERROR_NO_MORE_FILES) {
				break
			}
			return fmt.Errorf("enumerar threads: %w", err)
		}
		if entry.OwnerProcessID == pid {
			th, err := windows.OpenThread(windows.THREAD_SUSPEND_RESUME, false, entry.ThreadID)
			if err != nil {
				return fmt.Errorf("abrir thread do runner: %w", err)
			}
			_, resumeErr := windows.ResumeThread(th)
			_ = windows.CloseHandle(th)
			if resumeErr != nil {
				return fmt.Errorf("retomar runner suspenso: %w", resumeErr)
			}
			resumed++
		}
		entry.Size = uint32(unsafe.Sizeof(entry))
	}
	if resumed == 0 {
		return errors.New("nenhuma thread encontrada para retomar o runner")
	}
	return nil
}
