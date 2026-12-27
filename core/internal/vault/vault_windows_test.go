//go:build windows

package vault

import (
	"bytes"
	"errors"
	"os"
	"testing"
)

func TestSystemVaultDPAPIRoundTripAndNoPlaintextOnDisk(t *testing.T) {
	dir := t.TempDir()
	v, err := NewSystemVault(dir)
	if err != nil {
		t.Fatalf("NewSystemVault: %v", err)
	}
	if v.BackendName() != "windows-dpapi" {
		t.Fatalf("BackendName=%q, esperava windows-dpapi", v.BackendName())
	}
	if err := v.Available(); err != nil {
		t.Fatalf("Available: %v", err)
	}

	secret := []byte("sk-super-secret-deskdoor-99887766")
	key := "upstream/up_test/auth"
	if err := v.Set(key, secret); err != nil {
		t.Fatalf("Set: %v", err)
	}

	has, err := v.Has(key)
	if err != nil || !has {
		t.Fatalf("Has: has=%v err=%v", has, err)
	}

	// Confirma que o texto plano do segredo NÃO existe no disco.
	dpapiVault := v.(*DPAPIVault)
	onDisk, err := os.ReadFile(dpapiVault.FilePath())
	if err != nil {
		t.Fatalf("ReadFile(%s): %v", dpapiVault.FilePath(), err)
	}
	if bytes.Contains(onDisk, secret) {
		t.Fatal("segredo em texto claro vazou no arquivo do cofre!")
	}

	got, err := v.Get(key)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if !bytes.Equal(got, secret) {
		t.Fatalf("Get retornou %q, esperava %q", got, secret)
	}
	ZeroBytes(got)

	// Reabrir o cofre no mesmo diretório mantém o segredo.
	v2, err := NewSystemVault(dir)
	if err != nil {
		t.Fatalf("NewSystemVault #2: %v", err)
	}
	got2, err := v2.Get(key)
	if err != nil || !bytes.Equal(got2, secret) {
		t.Fatalf("Get após reabertura falhou: got=%q err=%v", got2, err)
	}

	// Delete remove o segredo.
	if err := v2.Delete(key); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := v2.Get(key); !errors.Is(err, ErrNotFound) {
		t.Fatalf("esperava ErrNotFound após Delete, obteve %v", err)
	}
}
