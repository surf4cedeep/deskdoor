package vault

import (
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
)

var (
	ErrNotFound    = errors.New("segredo não encontrado no cofre")
	ErrUnavailable = errors.New("cofre do sistema indisponível")
	ErrInvalidKey  = errors.New("chave de cofre inválida")
)

// Vault define o contrato do cofre de credenciais do sistema.
// No Windows usa DPAPI (CryptProtectData/CryptUnprotectData); no Linux usa Secret Service
// via D-Bus e falha fechado quando nenhum chaveiro está disponível.
type Vault interface {
	Set(key string, secret []byte) error
	Get(key string) ([]byte, error)
	Delete(key string) error
	Has(key string) (bool, error)
	BackendName() string
	Available() error
}

// DefaultConfigDir retorna o diretório raiz de configuração do DeskDoor.
// Pode ser sobrescrito por DESKDOOR_CONFIG_DIR em testes isolados.
func DefaultConfigDir() (string, error) {
	if custom := strings.TrimSpace(os.Getenv("DESKDOOR_CONFIG_DIR")); custom != "" {
		return filepath.Clean(custom), nil
	}
	cfgDir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(cfgDir, "deskdoor"), nil
}

// ValidateKey garante chaves determinísticas, curtas e sem caracteres de controle.
func ValidateKey(key string) error {
	if key == "" || len(key) > 256 {
		return ErrInvalidKey
	}
	for _, r := range key {
		if r < 0x21 || r > 0x7e {
			return ErrInvalidKey
		}
	}
	return nil
}

// ZeroBytes limpa um slice de bytes em RAM após o uso.
func ZeroBytes(b []byte) {
	for i := range b {
		b[i] = 0
	}
}

// Redactor remove ocorrências de segredos ativos em RAM antes de enviar textos ao frontend/stream/log.
type Redactor struct {
	mu      sync.RWMutex
	secrets map[string]struct{}
}

func NewRedactor() *Redactor {
	return &Redactor{
		secrets: make(map[string]struct{}),
	}
}

func (r *Redactor) Add(secret []byte) {
	if r == nil || len(secret) == 0 {
		return
	}
	s := string(secret)
	if len(strings.TrimSpace(s)) < 4 {
		return
	}
	r.mu.Lock()
	r.secrets[s] = struct{}{}
	r.mu.Unlock()
}

func (r *Redactor) Clear() {
	if r == nil {
		return
	}
	r.mu.Lock()
	clear(r.secrets)
	r.mu.Unlock()
}

func (r *Redactor) Scrub(input string) string {
	if r == nil || input == "" {
		return input
	}
	r.mu.RLock()
	if len(r.secrets) == 0 {
		r.mu.RUnlock()
		return input
	}
	list := make([]string, 0, len(r.secrets))
	for s := range r.secrets {
		list = append(list, s)
	}
	r.mu.RUnlock()

	// Substitui segredos mais longos primeiro para evitar vazamento parcial.
	sort.Slice(list, func(i, j int) bool { return len(list[i]) > len(list[j]) })
	out := input
	for _, s := range list {
		out = strings.ReplaceAll(out, s, "[SEGREDO_REDIGIDO]")
	}
	return out
}

// MemoryVault é um cofre em memória exclusivamente para testes automatizados.
type MemoryVault struct {
	mu   sync.RWMutex
	data map[string][]byte
}

func NewMemoryVault() *MemoryVault {
	return &MemoryVault{data: make(map[string][]byte)}
}

func (m *MemoryVault) BackendName() string { return "memory-test" }
func (m *MemoryVault) Available() error    { return nil }

func (m *MemoryVault) Set(key string, secret []byte) error {
	if err := ValidateKey(key); err != nil {
		return err
	}
	cp := make([]byte, len(secret))
	copy(cp, secret)
	m.mu.Lock()
	if old, ok := m.data[key]; ok {
		ZeroBytes(old)
	}
	m.data[key] = cp
	m.mu.Unlock()
	return nil
}

func (m *MemoryVault) Get(key string) ([]byte, error) {
	if err := ValidateKey(key); err != nil {
		return nil, err
	}
	m.mu.RLock()
	val, ok := m.data[key]
	m.mu.RUnlock()
	if !ok {
		return nil, ErrNotFound
	}
	cp := make([]byte, len(val))
	copy(cp, val)
	return cp, nil
}

func (m *MemoryVault) Delete(key string) error {
	if err := ValidateKey(key); err != nil {
		return err
	}
	m.mu.Lock()
	if old, ok := m.data[key]; ok {
		ZeroBytes(old)
		delete(m.data, key)
	}
	m.mu.Unlock()
	return nil
}

func (m *MemoryVault) Has(key string) (bool, error) {
	if err := ValidateKey(key); err != nil {
		return false, err
	}
	m.mu.RLock()
	_, ok := m.data[key]
	m.mu.RUnlock()
	return ok, nil
}

// UnavailableVault simula falha fechada (ex.: Linux sem Secret Service).
type UnavailableVault struct {
	Reason string
}

func (u *UnavailableVault) err() error {
	if u.Reason == "" {
		return ErrUnavailable
	}
	return errors.Join(ErrUnavailable, errors.New(u.Reason))
}

func (u *UnavailableVault) BackendName() string        { return "unavailable" }
func (u *UnavailableVault) Available() error           { return u.err() }
func (u *UnavailableVault) Set(string, []byte) error   { return u.err() }
func (u *UnavailableVault) Get(string) ([]byte, error) { return nil, u.err() }
func (u *UnavailableVault) Delete(string) error        { return u.err() }
func (u *UnavailableVault) Has(string) (bool, error)   { return false, u.err() }
