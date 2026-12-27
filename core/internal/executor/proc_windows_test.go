//go:build windows

package executor

import (
	"fmt"

	"golang.org/x/sys/windows"
)

func spawnPersistentChildCommand(pidFile string) string {
	return fmt.Sprintf(
		`$p = Start-Process powershell.exe -ArgumentList '-NoProfile','-NonInteractive','-Command','Start-Sleep -Seconds 30' -WindowStyle Hidden -PassThru; `+
			`Set-Content -Path '%s' -Value $p.Id -NoNewline; `+
			`Wait-Process -Id $p.Id`,
		pidFile,
	)
}

func largeOutputCommand() string {
	return `[Console]::Write('A' * 90000)`
}

func isProcessAlive(pid int) bool {
	const stillActive = 259
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return false
	}
	defer windows.CloseHandle(h)

	var code uint32
	if err := windows.GetExitCodeProcess(h, &code); err != nil {
		return false
	}
	return code == stillActive
}
