//go:build linux

package executor

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"time"

	"deskdoor/core/internal/ipc"
)

func IsProcessElevated() bool {
	return os.Geteuid() == 0
}

func platformAdminMethod() string {
	if IsProcessElevated() {
		return "root"
	}
	return "sudo"
}

func (v *AdminVault) Unlock(ctx context.Context, password string) (ipc.AdminStatusPayload, error) {
	if IsProcessElevated() {
		return v.Status(), nil
	}

	checkCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	sudoPath, err := resolveSudoPath()
	if err != nil {
		return v.Status(), err
	}

	// 1. Tenta NOPASSWD antes de exigir senha.
	if err := exec.CommandContext(checkCtx, sudoPath, "-n", "true").Run(); err == nil {
		v.mu.Lock()
		zeroBytes(v.sudoPass)
		v.sudoPass = nil
		v.unlocked = true
		v.passwordless = true
		v.mu.Unlock()
		return v.Status(), nil
	}

	if password == "" {
		return v.Status(), errors.New("PASSWORD_REQUIRED")
	}

	// 2. Valida senha sem depender de TTY nem gravar nada em disco.
	buf := append([]byte(password), '\n')
	defer zeroBytes(buf)

	cmd := exec.CommandContext(checkCtx, sudoPath, "-k", "-S", "-p", "", "true")
	cmd.Stdin = bytes.NewReader(buf)
	if err := cmd.Run(); err != nil {
		return v.Status(), errors.New("senha sudo incorreta ou usuário sem permissão sudo")
	}

	saved := []byte(password)
	v.mu.Lock()
	zeroBytes(v.sudoPass)
	v.sudoPass = saved
	v.unlocked = true
	v.passwordless = false
	v.mu.Unlock()

	return v.Status(), nil
}
