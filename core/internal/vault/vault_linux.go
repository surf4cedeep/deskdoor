//go:build linux

package vault

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"

	"github.com/godbus/dbus/v5"
)

const (
	secretServiceBus    = "org.freedesktop.secrets"
	secretServicePath   = dbus.ObjectPath("/org/freedesktop/secrets")
	defaultCollection   = dbus.ObjectPath("/org/freedesktop/secrets/aliases/default")
	ifaceService        = "org.freedesktop.Secret.Service"
	ifaceCollection     = "org.freedesktop.Secret.Collection"
	ifaceItem           = "org.freedesktop.Secret.Item"
	ifaceSession        = "org.freedesktop.Secret.Session"
	secretAttrAppKey    = "application"
	secretAttrAppVal    = "deskdoor"
	secretAttrItemKey   = "key"
	secretContentType   = "text/plain; charset=utf8"
	errNoKeyringMessage = "Secret Service (org.freedesktop.secrets) indisponível no Linux; operação recusada em modo fail-closed"
)

type dbusSecret struct {
	Session     dbus.ObjectPath
	Parameters  []byte
	Value       []byte
	ContentType string
}

// SecretServiceVault armazena credenciais exclusivamente via FreeDesktop Secret Service (D-Bus).
// Sem D-Bus de sessão ou sem daemon de chaveiro (gnome-keyring/KWallet/etc.), falha fechado.
type SecretServiceVault struct {
	mu sync.Mutex
}

func NewSystemVault(_ string) (Vault, error) {
	return &SecretServiceVault{}, nil
}

func (v *SecretServiceVault) BackendName() string {
	return "linux-secret-service"
}

func (v *SecretServiceVault) Available() error {
	v.mu.Lock()
	defer v.mu.Unlock()

	conn, sessionPath, err := v.openSessionLocked()
	if err != nil {
		return err
	}
	defer v.closeSessionLocked(conn, sessionPath)

	if err := v.ensureDefaultCollectionUnlocked(conn); err != nil {
		return err
	}
	return nil
}

func (v *SecretServiceVault) Set(key string, secret []byte) error {
	if err := ValidateKey(key); err != nil {
		return err
	}
	v.mu.Lock()
	defer v.mu.Unlock()

	conn, sessionPath, err := v.openSessionLocked()
	if err != nil {
		return err
	}
	defer v.closeSessionLocked(conn, sessionPath)

	if err := v.ensureDefaultCollectionUnlocked(conn); err != nil {
		return err
	}

	props := map[string]dbus.Variant{
		ifaceItem + ".Label": dbus.MakeVariant("DeskDoor: " + key),
		ifaceItem + ".Attributes": dbus.MakeVariant(map[string]string{
			secretAttrAppKey:  secretAttrAppVal,
			secretAttrItemKey: key,
		}),
	}
	sec := dbusSecret{
		Session:     sessionPath,
		Parameters:  []byte{},
		Value:       append([]byte(nil), secret...),
		ContentType: secretContentType,
	}
	defer ZeroBytes(sec.Value)

	var itemPath dbus.ObjectPath
	var promptPath dbus.ObjectPath
	colObj := conn.Object(secretServiceBus, defaultCollection)
	call := colObj.Call(ifaceCollection+".CreateItem", 0, props, sec, true)
	if err := call.Store(&itemPath, &promptPath); err != nil {
		return fmt.Errorf("%w: CreateItem falhou: %v", ErrUnavailable, err)
	}
	if promptPath != "" && promptPath != "/" {
		return fmt.Errorf("%w: chaveiro exige prompt interativo não atendido", ErrUnavailable)
	}
	if itemPath == "" || itemPath == "/" {
		return fmt.Errorf("%w: Secret Service não retornou item criado", ErrUnavailable)
	}
	return nil
}

func (v *SecretServiceVault) Get(key string) ([]byte, error) {
	if err := ValidateKey(key); err != nil {
		return nil, err
	}
	v.mu.Lock()
	defer v.mu.Unlock()

	conn, sessionPath, err := v.openSessionLocked()
	if err != nil {
		return nil, err
	}
	defer v.closeSessionLocked(conn, sessionPath)

	if err := v.ensureDefaultCollectionUnlocked(conn); err != nil {
		return nil, err
	}

	items, err := v.searchItemsLocked(conn, key)
	if err != nil {
		return nil, err
	}
	if len(items) == 0 {
		return nil, ErrNotFound
	}

	svc := conn.Object(secretServiceBus, secretServicePath)
	var secrets map[dbus.ObjectPath]dbusSecret
	if err := svc.Call(ifaceService+".GetSecrets", 0, []dbus.ObjectPath{items[0]}, sessionPath).Store(&secrets); err != nil {
		return nil, fmt.Errorf("%w: GetSecrets falhou: %v", ErrUnavailable, err)
	}
	sec, ok := secrets[items[0]]
	if !ok {
		return nil, ErrNotFound
	}
	out := make([]byte, len(sec.Value))
	copy(out, sec.Value)
	ZeroBytes(sec.Value)
	return out, nil
}

func (v *SecretServiceVault) Delete(key string) error {
	if err := ValidateKey(key); err != nil {
		return err
	}
	v.mu.Lock()
	defer v.mu.Unlock()

	conn, sessionPath, err := v.openSessionLocked()
	if err != nil {
		return err
	}
	defer v.closeSessionLocked(conn, sessionPath)

	if err := v.ensureDefaultCollectionUnlocked(conn); err != nil {
		return err
	}

	items, err := v.searchItemsLocked(conn, key)
	if err != nil {
		return err
	}
	for _, itemPath := range items {
		var promptPath dbus.ObjectPath
		obj := conn.Object(secretServiceBus, itemPath)
		if err := obj.Call(ifaceItem+".Delete", 0).Store(&promptPath); err != nil {
			return fmt.Errorf("%w: Delete falhou: %v", ErrUnavailable, err)
		}
		if promptPath != "" && promptPath != "/" {
			return fmt.Errorf("%w: exclusão no chaveiro exige prompt interativo", ErrUnavailable)
		}
	}
	return nil
}

func (v *SecretServiceVault) Has(key string) (bool, error) {
	if err := ValidateKey(key); err != nil {
		return false, err
	}
	v.mu.Lock()
	defer v.mu.Unlock()

	conn, sessionPath, err := v.openSessionLocked()
	if err != nil {
		return false, err
	}
	defer v.closeSessionLocked(conn, sessionPath)

	if err := v.ensureDefaultCollectionUnlocked(conn); err != nil {
		return false, err
	}

	items, err := v.searchItemsLocked(conn, key)
	if err != nil {
		return false, err
	}
	return len(items) > 0, nil
}

func (v *SecretServiceVault) openSessionLocked() (*dbus.Conn, dbus.ObjectPath, error) {
	if strings.TrimSpace(os.Getenv("DBUS_SESSION_BUS_ADDRESS")) == "" {
		return nil, "", fmt.Errorf("%w: %s (DBUS_SESSION_BUS_ADDRESS ausente)", ErrUnavailable, errNoKeyringMessage)
	}
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		return nil, "", fmt.Errorf("%w: %s (%v)", ErrUnavailable, errNoKeyringMessage, err)
	}

	var hasOwner bool
	if err := conn.BusObject().Call("org.freedesktop.DBus.NameHasOwner", 0, secretServiceBus).Store(&hasOwner); err != nil || !hasOwner {
		_ = conn.Close()
		return nil, "", fmt.Errorf("%w: %s", ErrUnavailable, errNoKeyringMessage)
	}

	svc := conn.Object(secretServiceBus, secretServicePath)
	var output dbus.Variant
	var sessionPath dbus.ObjectPath
	if err := svc.Call(ifaceService+".OpenSession", 0, "plain", dbus.MakeVariant("")).Store(&output, &sessionPath); err != nil {
		_ = conn.Close()
		return nil, "", fmt.Errorf("%w: OpenSession falhou (%v)", ErrUnavailable, err)
	}
	return conn, sessionPath, nil
}

func (v *SecretServiceVault) closeSessionLocked(conn *dbus.Conn, sessionPath dbus.ObjectPath) {
	if conn == nil {
		return
	}
	if sessionPath != "" && sessionPath != "/" {
		_ = conn.Object(secretServiceBus, sessionPath).Call(ifaceSession+".Close", 0).Err
	}
	_ = conn.Close()
}

func (v *SecretServiceVault) ensureDefaultCollectionUnlocked(conn *dbus.Conn) error {
	col := conn.Object(secretServiceBus, defaultCollection)
	prop, err := col.GetProperty(ifaceCollection + ".Locked")
	if err != nil {
		return fmt.Errorf("%w: coleção padrão do Secret Service ausente (%v)", ErrUnavailable, err)
	}
	locked, ok := prop.Value().(bool)
	if !ok {
		return fmt.Errorf("%w: propriedade Locked inválida no Secret Service", ErrUnavailable)
	}
	if !locked {
		return nil
	}

	svc := conn.Object(secretServiceBus, secretServicePath)
	var unlocked []dbus.ObjectPath
	var promptPath dbus.ObjectPath
	if err := svc.Call(ifaceService+".Unlock", 0, []dbus.ObjectPath{defaultCollection}).Store(&unlocked, &promptPath); err != nil {
		return fmt.Errorf("%w: falha ao destravar chaveiro Linux (%v)", ErrUnavailable, err)
	}
	if len(unlocked) == 0 || (promptPath != "" && promptPath != "/") {
		return fmt.Errorf("%w: chaveiro Linux está trancado; destrave sua sessão gráfica", ErrUnavailable)
	}
	return nil
}

func (v *SecretServiceVault) searchItemsLocked(conn *dbus.Conn, key string) ([]dbus.ObjectPath, error) {
	attrs := map[string]string{
		secretAttrAppKey:  secretAttrAppVal,
		secretAttrItemKey: key,
	}
	svc := conn.Object(secretServiceBus, secretServicePath)
	var unlocked, locked []dbus.ObjectPath
	if err := svc.Call(ifaceService+".SearchItems", 0, attrs).Store(&unlocked, &locked); err != nil {
		return nil, fmt.Errorf("%w: SearchItems falhou (%v)", ErrUnavailable, err)
	}
	if len(unlocked) > 0 {
		return unlocked, nil
	}
	if len(locked) > 0 {
		return nil, errors.Join(ErrUnavailable, errors.New("item no chaveiro Linux está trancado"))
	}
	return nil, nil
}
