//go:build !windows

package executor

import (
	"errors"
	"os"
	"syscall"
	"testing"
	"time"
)

type fakeInfo struct {
	mode os.FileMode
	uid  uint32
}

func (f fakeInfo) Name() string       { return "sudo" }
func (f fakeInfo) Size() int64        { return 1 }
func (f fakeInfo) Mode() os.FileMode  { return f.mode }
func (f fakeInfo) ModTime() time.Time { return time.Time{} }
func (f fakeInfo) IsDir() bool        { return f.mode.IsDir() }
func (f fakeInfo) Sys() any           { return &syscall.Stat_t{Uid: f.uid} }

// DD-11: sudo só absoluto, do root e setuid; qualquer outra coisa
// falha fechado em vez de cair para o PATH.
func TestResolveSudoFailClosed(t *testing.T) {
	good := fakeInfo{mode: 0o755 | os.ModeSetuid, uid: 0}
	stat := func(files map[string]fakeInfo) func(string) (os.FileInfo, error) {
		return func(path string) (os.FileInfo, error) {
			if info, ok := files[path]; ok {
				return info, nil
			}
			return nil, errors.New("not found")
		}
	}
	cands := []string{"/usr/bin/sudo", "/bin/sudo"}

	if got, err := resolveSudoFrom(cands, stat(map[string]fakeInfo{"/bin/sudo": good})); err != nil || got != "/bin/sudo" {
		t.Fatalf("sudo válido recusado: %q %v", got, err)
	}
	bad := map[string]map[string]fakeInfo{
		"ausente":        {},
		"sem setuid":     {"/usr/bin/sudo": {mode: 0o755, uid: 0}},
		"dono usuário":   {"/usr/bin/sudo": {mode: 0o755 | os.ModeSetuid, uid: 1000}},
		"não executável": {"/usr/bin/sudo": {mode: 0o644 | os.ModeSetuid, uid: 0}},
		"diretório":      {"/usr/bin/sudo": {mode: os.ModeDir | 0o755 | os.ModeSetuid, uid: 0}},
	}
	for name, files := range bad {
		if got, err := resolveSudoFrom(cands, stat(files)); err == nil {
			t.Errorf("%s: aceitou %q, esperava fail-closed", name, got)
		}
	}
}
