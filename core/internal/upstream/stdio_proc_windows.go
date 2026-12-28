//go:build windows

package upstream

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"sort"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

type isolatedProc struct {
	job windows.Handle
	pid int
}

var windowsSafeEnvAllowlist = []string{
	"PATH",
	"PATHEXT",
	"SYSTEMROOT",
	"SYSTEMDRIVE",
	"WINDIR",
	"COMSPEC",
	"TEMP",
	"TMP",
	"USERPROFILE",
	"HOMEDRIVE",
	"HOMEPATH",
	"APPDATA",
	"LOCALAPPDATA",
	"PROGRAMFILES",
	"PROGRAMFILES(X86)",
	"COMMONPROGRAMFILES",
	"OS",
	"NUMBER_OF_PROCESSORS",
	"PROCESSOR_ARCHITECTURE",
}

func buildCleanEnv(plain map[string]string, secrets map[string][]byte) []string {
	envMap := make(map[string]string, len(windowsSafeEnvAllowlist)+len(plain)+len(secrets))
	keyCase := make(map[string]string, len(windowsSafeEnvAllowlist)+len(plain)+len(secrets))

	setVar := func(k, v string) {
		up := strings.ToUpper(k)
		envMap[up] = v
		keyCase[up] = k
	}

	for _, name := range windowsSafeEnvAllowlist {
		if val, ok := os.LookupEnv(name); ok {
			setVar(name, val)
		}
	}
	for k, v := range plain {
		setVar(k, v)
	}
	for k, v := range secrets {
		setVar(k, string(v))
	}

	keys := make([]string, 0, len(envMap))
	for up := range envMap {
		keys = append(keys, up)
	}
	sort.Strings(keys)

	out := make([]string, 0, len(keys))
	for _, up := range keys {
		out = append(out, keyCase[up]+"="+envMap[up])
	}
	return out
}

func startIsolatedProcess(cmd *exec.Cmd) (*isolatedProc, error) {
	// Suspenso até entrar no job: um upstream rápido pode spawnar
	// um neto antes da atribuição (basta o pai ser desescalonado
	// entre Start e Assign) e esse neto nasceria fora da árvore,
	// sobrevivendo ao Close como órfão.
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: windows.CREATE_NO_WINDOW | windows.CREATE_SUSPENDED,
	}

	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return nil, err
	}

	var info windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err := windows.SetInformationJobObject(
		job,
		windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)),
		uint32(unsafe.Sizeof(info)),
	); err != nil {
		_ = windows.CloseHandle(job)
		return nil, err
	}

	if err := cmd.Start(); err != nil {
		_ = windows.CloseHandle(job)
		return nil, err
	}

	pid := cmd.Process.Pid
	procH, err := windows.OpenProcess(
		windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE,
		false,
		uint32(pid),
	)
	if err != nil {
		_ = cmd.Process.Kill()
		_ = windows.CloseHandle(job)
		return nil, err
	}
	assignErr := windows.AssignProcessToJobObject(job, procH)
	_ = windows.CloseHandle(procH)
	if assignErr != nil {
		_ = cmd.Process.Kill()
		_ = windows.CloseHandle(job)
		return nil, assignErr
	}
	// Fail-closed: suspenso sem retomada penduraria o cliente para
	// sempre; mata o PID direto (a árvore ainda está vazia).
	if err := resumeProcessThreads(uint32(pid)); err != nil {
		_ = cmd.Process.Kill()
		_ = windows.CloseHandle(job)
		return nil, err
	}

	return &isolatedProc{job: job, pid: pid}, nil
}

// resumeProcessThreads retoma todas as threads de um processo criado
// com CREATE_SUSPENDED. Qualquer erro é fail-closed no chamador.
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
				return fmt.Errorf("abrir thread do upstream: %w", err)
			}
			_, resumeErr := windows.ResumeThread(th)
			_ = windows.CloseHandle(th)
			if resumeErr != nil {
				return fmt.Errorf("retomar upstream suspenso: %w", resumeErr)
			}
			resumed++
		}
		entry.Size = uint32(unsafe.Sizeof(entry))
	}
	if resumed == 0 {
		return errors.New("nenhuma thread encontrada para retomar o upstream")
	}
	return nil
}

func (p *isolatedProc) KillTree() {
	if p == nil {
		return
	}
	if p.job != 0 {
		_ = windows.TerminateJobObject(p.job, 1)
		_ = windows.CloseHandle(p.job)
		p.job = 0
	}
}
