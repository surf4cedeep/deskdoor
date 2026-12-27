//go:build windows

package executor

import (
	"context"
	"errors"

	"deskdoor/core/internal/ipc"
	"golang.org/x/sys/windows"
)

func IsProcessElevated() bool {
	return windows.GetCurrentProcessToken().IsElevated()
}

func platformAdminMethod() string {
	return "uac"
}

func (v *AdminVault) Unlock(_ context.Context, _ string) (ipc.AdminStatusPayload, error) {
	if IsProcessElevated() {
		return v.Status(), nil
	}
	return v.Status(), errors.New("no Windows, clique em Admin (UAC) para elevar o DeskDoor")
}

