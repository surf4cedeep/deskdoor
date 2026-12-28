//go:build windows

package executor

import "fmt"

// typedGrandchildCmd sobe um neto longevo (Start-Sleep 30) fora do
// processo direto. Com exitParent, o pai sai na hora; sem, o pai
// espera o neto (timeout/cancel têm que matar os dois via Job Object).
func typedGrandchildCmd(pidFile string, exitParent bool) (string, []string) {
	script := fmt.Sprintf(
		`$p = Start-Process powershell.exe -ArgumentList '-NoProfile','-NonInteractive','-Command','Start-Sleep -Seconds 30' -WindowStyle Hidden -PassThru; `+
			`Set-Content -Path '%s' -Value $p.Id -NoNewline; Write-Output started`,
		pidFile,
	)
	if !exitParent {
		script += `; Wait-Process -Id $p.Id`
	}
	return "powershell.exe", []string{"-NoProfile", "-NonInteractive", "-Command", script}
}
