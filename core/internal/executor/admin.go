package executor

import (
	"sync"

	"deskdoor/core/internal/ipc"
)

// AdminVault mantém o estado de elevação (UAC no Windows, sudo em RAM no Linux).
type AdminVault struct {
	mu           sync.RWMutex
	unlocked     bool
	passwordless bool
	sudoPass     []byte
}

func NewAdminVault() *AdminVault {
	return &AdminVault{}
}

func (v *AdminVault) Status() ipc.AdminStatusPayload {
	elevated := IsProcessElevated()
	v.mu.RLock()
	unlocked := v.unlocked
	pwless := v.passwordless
	v.mu.RUnlock()

	return ipc.AdminStatusPayload{
		IsElevated:   elevated,
		AdminReady:   elevated || unlocked,
		Method:       platformAdminMethod(),
		Passwordless: pwless,
	}
}

func (v *AdminVault) Ready() bool {
	if IsProcessElevated() {
		return true
	}
	v.mu.RLock()
	defer v.mu.RUnlock()
	return v.unlocked
}

// Credentials devolve uma cópia defensiva da senha sudo em RAM (o chamador deve zerá-la).
func (v *AdminVault) Credentials() (ok bool, passwordless bool, passCopy []byte) {
	v.mu.RLock()
	defer v.mu.RUnlock()
	if !v.unlocked {
		return false, false, nil
	}
	if v.passwordless {
		return true, true, nil
	}
	cp := make([]byte, len(v.sudoPass))
	copy(cp, v.sudoPass)
	return true, false, cp
}

// Lock zera a senha sudo da memória imediatamente.
func (v *AdminVault) Lock() ipc.AdminStatusPayload {
	v.mu.Lock()
	zeroBytes(v.sudoPass)
	v.sudoPass = nil
	v.unlocked = false
	v.passwordless = false
	v.mu.Unlock()
	return v.Status()
}

func zeroBytes(b []byte) {
	for i := range b {
		b[i] = 0
	}
}

