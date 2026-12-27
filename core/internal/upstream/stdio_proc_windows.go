//go:build windows

package upstream

import (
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
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: windows.CREATE_NO_WINDOW,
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

	return &isolatedProc{job: job, pid: pid}, nil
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
