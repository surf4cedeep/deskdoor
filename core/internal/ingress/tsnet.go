package ingress

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"deskdoor/core/internal/ipc"

	"tailscale.com/ipn"
	"tailscale.com/tsnet"
)

const funnelBootTimeout = 25 * time.Second

type TsnetConfig struct {
	StateDir string
	OnStatus func(ipc.IngressStatusPayload)
}

type TsnetIngress struct {
	mu        sync.Mutex
	stateDir  string
	hostname  string
	onStatus  func(ipc.IngressStatusPayload)
	status    ipc.IngressState
	publicURL string
	srv       *tsnet.Server
	ln        net.Listener
}

func DefaultStateDir() (string, error) {
	cfgDir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(cfgDir, "deskdoor", "tsnet"), nil
}

func NewTsnetIngress(cfg TsnetConfig) (*TsnetIngress, error) {
	dir := cfg.StateDir
	if dir == "" {
		var err error
		dir, err = DefaultStateDir()
		if err != nil {
			return nil, err
		}
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}

	host, err := loadOrCreateHostname(dir)
	if err != nil {
		return nil, err
	}

	return &TsnetIngress{
		stateDir: dir,
		hostname: host,
		onStatus: cfg.OnStatus,
		status:   ipc.IngressOffline,
	}, nil
}

func (t *TsnetIngress) StateDir() string { return t.stateDir }
func (t *TsnetIngress) Hostname() string { return t.hostname }

func (t *TsnetIngress) HasSavedState() bool {
	info, err := os.Stat(filepath.Join(t.stateDir, "tailscaled.state"))
	return err == nil && info.Size() > 0
}

func (t *TsnetIngress) Status() ipc.IngressState {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.status
}

func (t *TsnetIngress) PublicURL() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.publicURL
}

// Authenticate realiza o login inicial (AuthURL interativa ou AuthKey) e fecha o nó
// assim que autentica, mantendo o DeskDoor OFFLINE até a primeira sessão ser criada.
func (t *TsnetIngress) Authenticate(ctx context.Context, authKey string) error {
	t.mu.Lock()
	if t.srv != nil {
		t.mu.Unlock()
		return errors.New("nó já está ativo")
	}
	t.status = ipc.IngressConnecting
	t.mu.Unlock()

	t.emitStatus(ipc.IngressStatusPayload{Status: ipc.IngressConnecting})

	srv := t.newServer(authKey)
	if err := srv.Start(); err != nil {
		t.setError("TSNET_START_FAILED", err.Error())
		return err
	}
	defer srv.Close()

	lc, err := srv.LocalClient()
	if err != nil {
		t.setError("TSNET_LOCALCLIENT_FAILED", err.Error())
		return err
	}

	watchCtx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()

	watcher, err := lc.WatchIPNBus(watchCtx, ipn.NotifyInitialState)
	if err != nil {
		t.setError("TSNET_WATCH_FAILED", err.Error())
		return err
	}
	defer watcher.Close()

	lastAuthURL := ""
	for {
		n, err := watcher.Next()
		if err != nil {
			t.setError("AUTH_ABORTED", err.Error())
			return err
		}
		if n.ErrMessage != nil && *n.ErrMessage != "" {
			t.setError("TSNET_BACKEND_ERROR", *n.ErrMessage)
			return errors.New(*n.ErrMessage)
		}
		if n.BrowseToURL != nil && *n.BrowseToURL != "" && *n.BrowseToURL != lastAuthURL {
			lastAuthURL = *n.BrowseToURL
			t.emitStatus(ipc.IngressStatusPayload{
				Status:  ipc.IngressConnecting,
				AuthURL: lastAuthURL,
			})
		}
		if n.State != nil && *n.State == ipn.Running {
			break
		}
	}

	t.mu.Lock()
	t.status = ipc.IngressOffline
	t.publicURL = ""
	t.mu.Unlock()
	t.emitStatus(ipc.IngressStatusPayload{Status: ipc.IngressOffline})
	return nil
}

// Start sobe o nó tsnet e abre o ingresso público HTTPS via Funnel na porta 443.
func (t *TsnetIngress) Start(ctx context.Context) (net.Listener, string, error) {
	t.mu.Lock()
	if t.ln != nil && t.publicURL != "" {
		ln, u := t.ln, t.publicURL
		t.mu.Unlock()
		return ln, u, nil
	}
	t.status = ipc.IngressConnecting
	t.mu.Unlock()

	t.emitStatus(ipc.IngressStatusPayload{Status: ipc.IngressConnecting})

	bootCtx, cancel := context.WithTimeout(ctx, funnelBootTimeout)
	defer cancel()

	srv := t.newServer("")
	st, err := srv.Up(bootCtx)
	if err != nil {
		_ = srv.Close()
		code, msg := classifyFunnelErr(err)
		t.setError(code, msg)
		return nil, "", errors.New(msg)
	}

	domains := srv.CertDomains()
	if len(domains) == 0 && st != nil {
		domains = st.CertDomains
	}
	if len(domains) == 0 {
		_ = srv.Close()
		msg := "HTTPS Certificates/MagicDNS não estão habilitados na sua Tailnet"
		t.setError("HTTPS_DISABLED", msg)
		return nil, "", errors.New(msg)
	}

	// FunnelOnly expõe exclusivamente tráfego público HTTPS via Funnel.
	ln, err := srv.ListenFunnel("tcp", ":443", tsnet.FunnelOnly())
	if err != nil {
		_ = srv.Close()
		code, msg := classifyFunnelErr(err)
		t.setError(code, msg)
		return nil, "", errors.New(msg)
	}

	pubURL := "https://" + strings.TrimSuffix(domains[0], ".")

	t.mu.Lock()
	t.srv = srv
	t.ln = ln
	t.publicURL = pubURL
	t.status = ipc.IngressOnline
	t.mu.Unlock()

	t.emitStatus(ipc.IngressStatusPayload{
		Status:    ipc.IngressOnline,
		PublicURL: pubURL,
	})
	return ln, pubURL, nil
}

func (t *TsnetIngress) Close() error {
	t.mu.Lock()
	ln := t.ln
	srv := t.srv
	t.ln = nil
	t.srv = nil
	t.publicURL = ""
	t.status = ipc.IngressOffline
	t.mu.Unlock()

	var firstErr error
	if ln != nil {
		if err := ln.Close(); err != nil {
			firstErr = err
		}
	}
	if srv != nil {
		if err := srv.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}

	t.emitStatus(ipc.IngressStatusPayload{Status: ipc.IngressOffline})
	return firstErr
}

func (t *TsnetIngress) newServer(authKey string) *tsnet.Server {
	return &tsnet.Server{
		Hostname: t.hostname,
		Dir:      t.stateDir,
		AuthKey:  authKey,
		// Regra absoluta: zero log no stdout (tudo vai para stderr ou é descartado).
		Logf:     func(string, ...any) {},
		UserLogf: func(format string, args ...any) { log.Printf("[tsnet] "+format, args...) },
	}
}

func (t *TsnetIngress) setError(code, msg string) {
	t.mu.Lock()
	t.status = ipc.IngressError
	t.publicURL = ""
	t.mu.Unlock()

	t.emitStatus(ipc.IngressStatusPayload{
		Status:       ipc.IngressError,
		ErrorCode:    code,
		ErrorMessage: msg,
	})
}

func (t *TsnetIngress) emitStatus(p ipc.IngressStatusPayload) {
	if t.onStatus != nil {
		t.onStatus(p)
	}
}

func loadOrCreateHostname(dir string) (string, error) {
	p := filepath.Join(dir, "hostname.txt")
	if b, err := os.ReadFile(p); err == nil {
		if h := strings.TrimSpace(string(b)); h != "" {
			return h, nil
		}
	}
	raw := make([]byte, 3)
	_, _ = rand.Read(raw)
	h := "deskdoor-" + hex.EncodeToString(raw)
	if err := os.WriteFile(p, []byte(h), 0600); err != nil {
		return "", err
	}
	return h, nil
}

func classifyFunnelErr(err error) (string, string) {
	msg := err.Error()
	low := strings.ToLower(msg)
	switch {
	case strings.Contains(low, "funnel"):
		return "FUNNEL_ACL_DENIED", "Funnel bloqueado na ACL da Tailnet: habilite o atributo nodeAttrs funnel para este nó."
	case strings.Contains(low, "deadline") || strings.Contains(low, "timeout"):
		return "FUNNEL_TIMEOUT", "Timeout conectando ao Funnel/emitindo certificado TLS. Verifique MagicDNS e HTTPS na Tailnet."
	default:
		return "FUNNEL_ERROR", fmt.Sprintf("Falha no Funnel: %s", msg)
	}
}
