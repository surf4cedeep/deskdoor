//go:build linux

package vault

import (
	"errors"
	"testing"
)

func TestLinuxSecretServiceFailsClosedWithoutDBus(t *testing.T) {
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "")
	v, err := NewSystemVault(t.TempDir())
	if err != nil {
		t.Fatalf("NewSystemVault: %v", err)
	}
	if err := v.Available(); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("esperava ErrUnavailable sem DBUS_SESSION_BUS_ADDRESS, obteve %v", err)
	}
	if err := v.Set("k", []byte("segredo")); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("Set deveria falhar fechado sem chaveiro, obteve %v", err)
	}
	if _, err := v.Get("k"); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("Get deveria falhar fechado sem chaveiro, obteve %v", err)
	}
}
