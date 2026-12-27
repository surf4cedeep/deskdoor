//go:build windows

package vault

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	cryptprotectUIForbidden = 0x1
	dpapiFileName           = "vault.dpapi.json"
)

var (
	modCrypt32             = windows.NewLazySystemDLL("crypt32.dll")
	procCryptProtectData   = modCrypt32.NewProc("CryptProtectData")
	procCryptUnprotectData = modCrypt32.NewProc("CryptUnprotectData")
)

type dataBlob struct {
	Size uint32
	Data *byte
}

type dpapiStoreFile struct {
	Version int               `json:"version"`
	Items   map[string]string `json:"items"` // key -> base64(DPAPI ciphertext)
}

// DPAPIVault protege segredos usando Windows DPAPI (vinculado ao usuário atual)
// e persiste apenas o texto cifrado dentro do diretório de config protegido do DeskDoor.
type DPAPIVault struct {
	mu   sync.Mutex
	path string
}

func NewSystemVault(configDir string) (Vault, error) {
	if configDir == "" {
		var err error
		configDir, err = DefaultConfigDir()
		if err != nil {
			return nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
		}
	}
	if err := os.MkdirAll(configDir, 0o700); err != nil {
		return nil, fmt.Errorf("%w: falha criando diretório do cofre: %v", ErrUnavailable, err)
	}
	return &DPAPIVault{
		path: filepath.Join(configDir, dpapiFileName),
	}, nil
}

func (v *DPAPIVault) BackendName() string {
	return "windows-dpapi"
}

func (v *DPAPIVault) Available() error {
	probe := []byte("deskdoor-dpapi-probe")
	enc, err := dpapiProtect(probe, entropyForKey("_probe"))
	if err != nil {
		return fmt.Errorf("%w: DPAPI indisponível: %v", ErrUnavailable, err)
	}
	dec, err := dpapiUnprotect(enc, entropyForKey("_probe"))
	ZeroBytes(dec)
	if err != nil {
		return fmt.Errorf("%w: DPAPI indisponível: %v", ErrUnavailable, err)
	}
	return nil
}

func (v *DPAPIVault) Set(key string, secret []byte) error {
	if err := ValidateKey(key); err != nil {
		return err
	}
	v.mu.Lock()
	defer v.mu.Unlock()

	cipherBytes, err := dpapiProtect(secret, entropyForKey(key))
	if err != nil {
		return fmt.Errorf("DPAPI encrypt falhou: %w", err)
	}

	store, err := v.loadLocked()
	if err != nil {
		return err
	}
	store.Items[key] = base64.StdEncoding.EncodeToString(cipherBytes)
	return v.saveLocked(store)
}

func (v *DPAPIVault) Get(key string) ([]byte, error) {
	if err := ValidateKey(key); err != nil {
		return nil, err
	}
	v.mu.Lock()
	defer v.mu.Unlock()

	store, err := v.loadLocked()
	if err != nil {
		return nil, err
	}
	encoded, ok := store.Items[key]
	if !ok {
		return nil, ErrNotFound
	}
	cipherBytes, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return nil, fmt.Errorf("cofre corrompido para %s: %w", key, err)
	}
	plain, err := dpapiUnprotect(cipherBytes, entropyForKey(key))
	if err != nil {
		return nil, fmt.Errorf("DPAPI decrypt falhou para %s: %w", key, err)
	}
	return plain, nil
}

func (v *DPAPIVault) Delete(key string) error {
	if err := ValidateKey(key); err != nil {
		return err
	}
	v.mu.Lock()
	defer v.mu.Unlock()

	store, err := v.loadLocked()
	if err != nil {
		return err
	}
	if _, ok := store.Items[key]; !ok {
		return nil
	}
	delete(store.Items, key)
	return v.saveLocked(store)
}

func (v *DPAPIVault) Has(key string) (bool, error) {
	if err := ValidateKey(key); err != nil {
		return false, err
	}
	v.mu.Lock()
	defer v.mu.Unlock()

	store, err := v.loadLocked()
	if err != nil {
		return false, err
	}
	_, ok := store.Items[key]
	return ok, nil
}

func (v *DPAPIVault) FilePath() string {
	return v.path
}

func (v *DPAPIVault) loadLocked() (*dpapiStoreFile, error) {
	raw, err := os.ReadFile(v.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return &dpapiStoreFile{Version: 1, Items: make(map[string]string)}, nil
		}
		return nil, err
	}
	if len(raw) == 0 {
		return &dpapiStoreFile{Version: 1, Items: make(map[string]string)}, nil
	}
	var st dpapiStoreFile
	if err := json.Unmarshal(raw, &st); err != nil {
		return nil, fmt.Errorf("falha lendo arquivo do cofre DPAPI: %w", err)
	}
	if st.Items == nil {
		st.Items = make(map[string]string)
	}
	if st.Version == 0 {
		st.Version = 1
	}
	return &st, nil
}

func (v *DPAPIVault) saveLocked(store *dpapiStoreFile) error {
	if err := os.MkdirAll(filepath.Dir(v.path), 0o700); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(store, "", "  ")
	if err != nil {
		return err
	}
	tmp := v.path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	_ = os.Chmod(tmp, 0o600)
	if err := os.Rename(tmp, v.path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func entropyForKey(key string) []byte {
	return []byte("deskdoor-mcp-vault-v1:" + key)
}

func makeBlob(data []byte) dataBlob {
	if len(data) == 0 {
		return dataBlob{}
	}
	return dataBlob{
		Size: uint32(len(data)),
		Data: &data[0],
	}
}

func dpapiProtect(plain, entropy []byte) ([]byte, error) {
	if err := procCryptProtectData.Find(); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	// DPAPI aceita buffer vazio se passarmos ponteiro não-nulo de tamanho 0 ou 1 byte;
	// garantimos buffer válido mesmo para segredo vazio.
	var inBlob dataBlob
	if len(plain) > 0 {
		inBlob = makeBlob(plain)
	} else {
		var zero byte
		inBlob = dataBlob{Size: 0, Data: &zero}
	}
	entBlob := makeBlob(entropy)
	var outBlob dataBlob

	r1, _, callErr := procCryptProtectData.Call(
		uintptr(unsafe.Pointer(&inBlob)),
		0, // szDataDescr
		uintptr(unsafe.Pointer(&entBlob)),
		0, // pvReserved
		0, // pPromptStruct
		uintptr(cryptprotectUIForbidden),
		uintptr(unsafe.Pointer(&outBlob)),
	)
	if r1 == 0 {
		return nil, fmt.Errorf("CryptProtectData: %w", callErr)
	}
	defer func() {
		if outBlob.Data != nil {
			_, _ = windows.LocalFree(windows.Handle(uintptr(unsafe.Pointer(outBlob.Data))))
		}
	}()

	out := make([]byte, outBlob.Size)
	if outBlob.Size > 0 {
		src := unsafe.Slice(outBlob.Data, outBlob.Size)
		copy(out, src)
	}
	return out, nil
}

func dpapiUnprotect(cipherBytes, entropy []byte) ([]byte, error) {
	if err := procCryptUnprotectData.Find(); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	if len(cipherBytes) == 0 {
		return nil, errors.New("ciphertext vazio")
	}
	inBlob := makeBlob(cipherBytes)
	entBlob := makeBlob(entropy)
	var outBlob dataBlob

	r1, _, callErr := procCryptUnprotectData.Call(
		uintptr(unsafe.Pointer(&inBlob)),
		0, // ppszDataDescr
		uintptr(unsafe.Pointer(&entBlob)),
		0, // pvReserved
		0, // pPromptStruct
		uintptr(cryptprotectUIForbidden),
		uintptr(unsafe.Pointer(&outBlob)),
	)
	if r1 == 0 {
		return nil, fmt.Errorf("CryptUnprotectData: %w", callErr)
	}
	defer func() {
		if outBlob.Data != nil {
			src := unsafe.Slice(outBlob.Data, outBlob.Size)
			ZeroBytes(src)
			_, _ = windows.LocalFree(windows.Handle(uintptr(unsafe.Pointer(outBlob.Data))))
		}
	}()

	out := make([]byte, outBlob.Size)
	if outBlob.Size > 0 {
		src := unsafe.Slice(outBlob.Data, outBlob.Size)
		copy(out, src)
	}
	return out, nil
}
