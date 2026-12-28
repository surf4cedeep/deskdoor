package ingress

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"deskdoor/core/internal/ipc"

	"tailscale.com/ipn"
	"tailscale.com/ipn/ipnstate"
	"tailscale.com/tsnet"
)

const (
	nodeBootTimeout       = 25 * time.Second
	staleNodeGrace        = 3500 * time.Millisecond
	staleBrowseGrace      = 1500 * time.Millisecond
	funnelSetupAttempts   = 3
	tlsCertAttempts       = 3
	tlsCertAttemptTimeout = 45 * time.Second
	tlsCertTotalTimeout   = 95 * time.Second
	nodeLogoutTimeout     = 8 * time.Second
)

// IngressError carrega código estruturado + mensagem acionável (causa + próximo passo).
type IngressError struct {
	Code    string
	Message string
	Err     error
}

func (e *IngressError) Error() string { return e.Message }
func (e *IngressError) Unwrap() error { return e.Err }

type TsnetConfig struct {
	StateDir string
	OnStatus func(ipc.IngressStatusPayload)
	// LogoutHook opcional para testes; quando nil usa tsnet.Server + LocalClient.Logout.
	LogoutHook func(ctx context.Context, stateDir, hostname string) error
}

type ResetNodeResult struct {
	OldHostname string `json:"old_hostname"`
	NewHostname string `json:"new_hostname"`
	LoggedOut   bool   `json:"logged_out"`
	LogoutError string `json:"logout_error,omitempty"`
}

type TsnetIngress struct {
	mu         sync.Mutex
	stateDir   string
	hostname   string
	onStatus   func(ipc.IngressStatusPayload)
	logoutHook func(ctx context.Context, stateDir, hostname string) error
	status     ipc.IngressState
	publicURL  string
	srv        *tsnet.Server
	ln         net.Listener
	authCancel context.CancelFunc
}

func DefaultStateDir() (string, error) {
	if custom := strings.TrimSpace(os.Getenv("DESKDOOR_STATE_DIR")); custom != "" {
		return filepath.Clean(custom), nil
	}
	if cfgCustom := strings.TrimSpace(os.Getenv("DESKDOOR_CONFIG_DIR")); cfgCustom != "" {
		return filepath.Join(filepath.Clean(cfgCustom), "tsnet"), nil
	}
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
		stateDir:   dir,
		hostname:   host,
		onStatus:   cfg.OnStatus,
		logoutHook: cfg.LogoutHook,
		status:     ipc.IngressOffline,
	}, nil
}

func (t *TsnetIngress) StateDir() string { return t.stateDir }

func (t *TsnetIngress) Hostname() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.hostname
}

// validTailscaleAuthURL aceita só https em host da Tailscale
// (login.tailscale.com e subdomínios). Sem userinfo, sem porta
// estranha, sem espaço/controle (DD-16).
func validTailscaleAuthURL(raw string) bool {
	if raw != strings.TrimSpace(raw) || strings.ContainsAny(raw, " \t\r\n\x00") {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil {
		return false
	}
	host := strings.ToLower(u.Hostname())
	if host != "tailscale.com" && !strings.HasSuffix(host, ".tailscale.com") {
		return false
	}
	if port := u.Port(); port != "" && port != "443" {
		return false
	}
	return true
}

func (t *TsnetIngress) HasSavedState() bool {
	return hasAuthenticatedStateFile(filepath.Join(t.stateDir, "tailscaled.state"))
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
	if t.authCancel != nil {
		t.authCancel()
		t.authCancel = nil
	}
	watchCtx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	t.authCancel = cancel
	t.status = ipc.IngressConnecting
	t.mu.Unlock()

	defer func() {
		cancel()
		t.mu.Lock()
		t.authCancel = nil
		t.mu.Unlock()
	}()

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
			if errors.Is(err, context.Canceled) {
				t.mu.Lock()
				t.status = ipc.IngressOffline
				t.publicURL = ""
				t.mu.Unlock()
				t.emitStatus(ipc.IngressStatusPayload{Status: ipc.IngressOffline})
				return err
			}
			t.setError("AUTH_ABORTED", err.Error())
			return err
		}
		if n.ErrMessage != nil && *n.ErrMessage != "" {
			t.setError("TSNET_BACKEND_ERROR", *n.ErrMessage)
			return errors.New(*n.ErrMessage)
		}
		if n.BrowseToURL != nil && *n.BrowseToURL != "" && *n.BrowseToURL != lastAuthURL {
			if !validTailscaleAuthURL(*n.BrowseToURL) {
				// DD-16: a URL vira link clicável na UI; só https
				// de host Tailscale atravessa. Outra coisa é erro
				// com próximo passo, nunca link.
				msg := "URL de autenticação inesperada recebida do nó Tailscale (esperado https://login.tailscale.com). Próximo passo: tente autenticar de novo; se repetir, clique em \"Criar novo nó\"."
				t.setError("AUTH_URL_INVALID", msg)
				return errors.New(msg)
			}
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

// Start sobe o nó tsnet, detecta estado local obsoleto rapidamente, garante certificado TLS
// (com retry antes de liberar a URL) e abre o ingresso HTTPS público via Funnel na porta 443.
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

	hasSaved := t.HasSavedState()
	srv := t.newServer("")
	if err := srv.Start(); err != nil {
		_ = srv.Close()
		code, msg := classifyFunnelErr(err)
		t.setError(code, msg)
		return nil, "", errors.New(msg)
	}

	lc, err := srv.LocalClient()
	if err != nil {
		_ = srv.Close()
		code, msg := classifyFunnelErr(err)
		t.setError(code, msg)
		return nil, "", errors.New(msg)
	}

	bootCtx, cancelBoot := context.WithTimeout(ctx, nodeBootTimeout)
	watcher, err := lc.WatchIPNBus(bootCtx, ipn.NotifyInitialState|ipn.NotifyNoPrivateKeys)
	if err != nil {
		cancelBoot()
		_ = srv.Close()
		code, msg := classifyFunnelErr(err)
		t.setError(code, msg)
		return nil, "", errors.New(msg)
	}
	st, err := waitForNodeReady(
		bootCtx,
		watcher.Next,
		lc.Status,
		hasSaved,
		staleNodeGrace,
		staleBrowseGrace,
	)
	_ = watcher.Close()
	cancelBoot()
	if err != nil {
		_ = srv.Close()
		code, msg := classifyFunnelErr(err)
		t.setError(code, msg)
		return nil, "", errors.New(msg)
	}

	// Limpa configuração residual de serve antes de registrar o Funnel atual.
	clearCtx, cancelClear := context.WithTimeout(ctx, 5*time.Second)
	_ = lc.SetServeConfig(clearCtx, new(ipn.ServeConfig))
	cancelClear()

	if st != nil && st.CurrentTailnet != nil && !st.CurrentTailnet.MagicDNSEnabled {
		_ = srv.Close()
		msg := "MagicDNS está desativado na sua Tailnet. Próximo passo: ative MagicDNS e HTTPS Certificates na aba DNS do console do Tailscale e tente novamente"
		t.setError("HTTPS_DISABLED", msg)
		return nil, "", errors.New(msg)
	}

	domains := srv.CertDomains()
	if len(domains) == 0 && st != nil {
		domains = st.CertDomains
	}
	if len(domains) == 0 {
		_ = srv.Close()
		msg := "HTTPS Certificates/MagicDNS não estão habilitados na sua Tailnet. Próximo passo: ative MagicDNS e HTTPS Certificates na aba DNS do console do Tailscale e tente novamente"
		t.setError("HTTPS_DISABLED", msg)
		return nil, "", errors.New(msg)
	}
	domain := strings.TrimSuffix(domains[0], ".")

	if st != nil && st.Self != nil {
		if err := ipn.CheckFunnelAccess(443, st.Self); err != nil {
			_ = srv.Close()
			code, msg := classifyFunnelErr(err)
			t.setError(code, msg)
			return nil, "", errors.New(msg)
		}
	}

	// Emite/valida o certificado TLS com retry ANTES de expor a URL ao usuário,
	// evitando stall de ~30-60s (ACME DNS-01) no primeiro handshake do Claude/Gemini.
	certCtx, cancelCert := context.WithTimeout(ctx, tlsCertTotalTimeout)
	err = ensureTLSCertWithRetry(certCtx, domain, tlsCertAttempts, tlsCertAttemptTimeout, 2*time.Second, func(aCtx context.Context, d string) error {
		_, _, cerr := lc.CertPair(aCtx, d)
		return cerr
	})
	cancelCert()
	if err != nil {
		_ = srv.Close()
		code, msg := classifyFunnelErr(err)
		t.setError(code, msg)
		return nil, "", errors.New(msg)
	}

	// ListenFunnel sem FunnelOnly aceita tanto tráfego público via Funnel quanto acessos
	// locais/tailnet (MagicDNS), sempre protegidos pelo token aleatório de 192 bits /mcp/<token>.
	ln, err := listenFunnelWithRetry(ctx, funnelSetupAttempts, 1500*time.Millisecond, func() (net.Listener, error) {
		return srv.ListenFunnel("tcp", ":443")
	})
	if err != nil {
		_ = srv.Close()
		code, msg := classifyFunnelErr(err)
		t.setError(code, msg)
		return nil, "", errors.New(msg)
	}

	pubURL := "https://" + domain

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
	authCancel := t.authCancel
	t.ln = nil
	t.srv = nil
	t.authCancel = nil
	t.publicURL = ""
	t.status = ipc.IngressOffline
	t.mu.Unlock()

	if authCancel != nil {
		authCancel()
	}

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

// ResetNode desconecta o nó antigo da Tailnet (logout best-effort), apaga o estado
// local salvo e gera um novo identificador persistente pronto para autenticação.
func (t *TsnetIngress) ResetNode(ctx context.Context) (ResetNodeResult, error) {
	_ = t.Close()

	oldHostname := t.Hostname()
	hadAuth := t.HasSavedState()
	res := ResetNodeResult{
		OldHostname: oldHostname,
	}

	if hadAuth {
		logoutCtx, cancel := context.WithTimeout(ctx, nodeLogoutTimeout)
		var logoutErr error
		if t.logoutHook != nil {
			logoutErr = t.logoutHook(logoutCtx, t.stateDir, oldHostname)
		} else {
			logoutErr = t.logoutSavedNode(logoutCtx, oldHostname)
		}
		cancel()

		if logoutErr != nil {
			log.Printf("[tsnet] aviso no logout do nó antigo (%s): %v", oldHostname, logoutErr)
			res.LogoutError = logoutErr.Error()
		} else {
			res.LoggedOut = true
		}
	}

	if err := clearStateDirContents(t.stateDir); err != nil {
		return res, fmt.Errorf("falha ao limpar estado do nó antigo: %w", err)
	}

	newHost, err := createFreshHostname(t.stateDir, oldHostname)
	if err != nil {
		return res, fmt.Errorf("falha ao criar identificador do novo nó: %w", err)
	}

	t.mu.Lock()
	t.hostname = newHost
	t.publicURL = ""
	t.status = ipc.IngressOffline
	t.mu.Unlock()

	res.NewHostname = newHost
	t.emitStatus(ipc.IngressStatusPayload{Status: ipc.IngressOffline})
	return res, nil
}

func (t *TsnetIngress) logoutSavedNode(ctx context.Context, hostname string) error {
	srv := &tsnet.Server{
		Hostname:  hostname,
		Dir:       t.stateDir,
		Ephemeral: false,
		Logf:      func(string, ...any) {},
		UserLogf:  func(format string, args ...any) { log.Printf("[tsnet:logout] "+format, args...) },
	}
	defer func() { _ = srv.Close() }()

	if err := srv.Start(); err != nil {
		return err
	}

	lc, err := srv.LocalClient()
	if err != nil {
		return err
	}
	return lc.Logout(ctx)
}

func (t *TsnetIngress) newServer(authKey string) *tsnet.Server {
	return &tsnet.Server{
		Hostname:  t.Hostname(),
		Dir:       t.stateDir,
		AuthKey:   authKey,
		Ephemeral: false,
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

func readStateCache(statePath string) (map[ipn.StateKey][]byte, bool) {
	raw, err := os.ReadFile(statePath)
	if err != nil || len(raw) == 0 {
		return nil, false
	}
	var cache map[ipn.StateKey][]byte
	if err := json.Unmarshal(raw, &cache); err != nil {
		return nil, false
	}
	return cache, true
}

func hasAuthenticatedStateFile(statePath string) bool {
	cache, ok := readStateCache(statePath)
	if !ok {
		return false
	}

	if profBytes, exists := cache[ipn.KnownProfilesStateKey]; exists && len(profBytes) > 0 {
		var profiles map[ipn.ProfileID]ipn.LoginProfile
		if err := json.Unmarshal(profBytes, &profiles); err == nil {
			for _, p := range profiles {
				if p.NodeID == "" {
					continue
				}
				if p.Key != "" {
					if pRaw, ok := cache[p.Key]; ok && len(pRaw) > 0 {
						var prefs ipn.Prefs
						if err := json.Unmarshal(pRaw, &prefs); err == nil && prefs.LoggedOut {
							continue
						}
					}
				}
				return true
			}
			return false
		}
	}

	for k, v := range cache {
		ks := string(k)
		if (strings.HasPrefix(ks, "profile-") || k == ipn.LegacyGlobalDaemonStateKey) && len(v) > 0 {
			var prefs ipn.Prefs
			if err := json.Unmarshal(v, &prefs); err == nil && !prefs.LoggedOut && prefs.Persist != nil && prefs.Persist.NodeID != "" {
				return true
			}
		}
	}
	return false
}

func hostnameFromSavedState(statePath string) string {
	cache, ok := readStateCache(statePath)
	if !ok {
		return ""
	}
	if profBytes, exists := cache[ipn.KnownProfilesStateKey]; exists && len(profBytes) > 0 {
		var profiles map[ipn.ProfileID]ipn.LoginProfile
		if err := json.Unmarshal(profBytes, &profiles); err == nil {
			for _, p := range profiles {
				if p.NodeID == "" || p.Key == "" {
					continue
				}
				if pRaw, ok := cache[p.Key]; ok && len(pRaw) > 0 {
					var prefs ipn.Prefs
					if err := json.Unmarshal(pRaw, &prefs); err == nil && !prefs.LoggedOut {
						if h := strings.TrimSpace(prefs.Hostname); h != "" {
							return h
						}
					}
				}
			}
		}
	}
	for k, v := range cache {
		ks := string(k)
		if (strings.HasPrefix(ks, "profile-") || k == ipn.LegacyGlobalDaemonStateKey) && len(v) > 0 {
			var prefs ipn.Prefs
			if err := json.Unmarshal(v, &prefs); err == nil && !prefs.LoggedOut && prefs.Persist != nil && prefs.Persist.NodeID != "" {
				if h := strings.TrimSpace(prefs.Hostname); h != "" {
					return h
				}
			}
		}
	}
	return ""
}

func writeHostnameAtomic(dir, host string) error {
	p := filepath.Join(dir, "hostname.txt")
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, []byte(host), 0600); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

func loadOrCreateHostname(dir string) (string, error) {
	p := filepath.Join(dir, "hostname.txt")
	if b, err := os.ReadFile(p); err == nil {
		if h := strings.TrimSpace(string(b)); h != "" {
			return h, nil
		}
	}
	if h := hostnameFromSavedState(filepath.Join(dir, "tailscaled.state")); h != "" {
		if err := writeHostnameAtomic(dir, h); err != nil {
			return "", err
		}
		return h, nil
	}
	return createFreshHostname(dir, "")
}

func createFreshHostname(dir, avoid string) (string, error) {
	for i := 0; i < 8; i++ {
		raw := make([]byte, 3)
		if _, err := rand.Read(raw); err != nil {
			return "", err
		}
		h := "deskdoor-" + hex.EncodeToString(raw)
		if h != avoid {
			if err := writeHostnameAtomic(dir, h); err != nil {
				return "", err
			}
			return h, nil
		}
	}
	return "", errors.New("falha ao gerar hostname distinto")
}

func removeWithRetry(target string) error {
	var lastErr error
	for i := 0; i < 10; i++ {
		err := os.RemoveAll(target)
		if err == nil || os.IsNotExist(err) {
			return nil
		}
		lastErr = err
		time.Sleep(50 * time.Millisecond)
	}
	return lastErr
}

func isDisposableTsnetLog(name string) bool {
	low := strings.ToLower(name)
	return strings.HasPrefix(low, "tailscaled.log") && strings.HasSuffix(low, ".txt")
}

func clearStateDirContents(dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return os.MkdirAll(dir, 0700)
		}
		return err
	}
	for _, entry := range entries {
		name := entry.Name()
		target := filepath.Join(dir, name)
		if err := removeWithRetry(target); err != nil {
			if isDisposableTsnetLog(name) {
				// No Windows, o buffer filch do tsnet pode manter handle aberto nos arquivos
				// tailscaled.log*.txt até o fim do processo; não impede a troca limpa do nó.
				_ = os.Truncate(target, 0)
				log.Printf("[tsnet] aviso: arquivo de log %s ainda em uso pelo SO, ignorado na limpeza: %v", name, err)
				continue
			}
			return err
		}
	}
	return os.MkdirAll(dir, 0700)
}

type notifyEvent struct {
	n   ipn.Notify
	err error
}

// waitForNodeReady acompanha o IPN bus do tsnet e detecta rapidamente quando o estado
// local salvo ficou obsoleto/removido no Tailscale (NeedsLogin / NeedsMachineAuth),
// evitando esperar 25s por um timeout genérico.
func waitForNodeReady(
	ctx context.Context,
	next func() (ipn.Notify, error),
	statusFn func(context.Context) (*ipnstate.Status, error),
	hasSavedState bool,
	grace time.Duration,
	browseGrace time.Duration,
) (*ipnstate.Status, error) {
	evCh := make(chan notifyEvent, 4)
	go func() {
		defer close(evCh)
		for {
			n, err := next()
			select {
			case evCh <- notifyEvent{n: n, err: err}:
			case <-ctx.Done():
				return
			}
			if err != nil {
				return
			}
		}
	}()

	var (
		staleTimer   *time.Timer
		staleTimerCh <-chan time.Time
		staleKind    string
	)
	stopStaleTimer := func() {
		if staleTimer != nil {
			if !staleTimer.Stop() {
				select {
				case <-staleTimer.C:
				default:
				}
			}
			staleTimer = nil
			staleTimerCh = nil
		}
		staleKind = ""
	}
	defer stopStaleTimer()

	armStaleTimer := func(kind string, d time.Duration) {
		if staleTimer != nil && staleKind == kind {
			if d < grace {
				stopStaleTimer()
			} else {
				return
			}
		} else if staleTimer != nil {
			stopStaleTimer()
		}
		staleKind = kind
		staleTimer = time.NewTimer(d)
		staleTimerCh = staleTimer.C
	}

	for {
		select {
		case <-ctx.Done():
			return nil, &IngressError{
				Code:    "FUNNEL_TIMEOUT",
				Message: "Timeout conectando o nó à Tailnet. Próximo passo: verifique sua conexão com a internet e, se o nó foi apagado no Tailscale, clique em \"Criar novo nó\".",
				Err:     ctx.Err(),
			}

		case <-staleTimerCh:
			if staleKind == "machine_auth" {
				return nil, &IngressError{
					Code:    "NODE_NEEDS_MACHINE_AUTH",
					Message: "Nó aguardando aprovação de dispositivo no console do Tailscale. Próximo passo: aprove este nó na lista Machines do Tailscale ou clique em \"Criar novo nó\".",
				}
			}
			return nil, &IngressError{
				Code:    "NODE_STATE_STALE",
				Message: "Estado local do nó está obsoleto ou foi removido no Tailscale (o nó exige reautenticação). Próximo passo: clique em \"Criar novo nó\" para limpar o estado antigo e autenticar novamente.",
			}

		case ev, ok := <-evCh:
			if !ok {
				return nil, &IngressError{
					Code:    "FUNNEL_TIMEOUT",
					Message: "Conexão de controle com a Tailnet encerrada antes do nó ficar pronto. Próximo passo: tente novamente ou clique em \"Criar novo nó\".",
				}
			}
			if ev.err != nil {
				if errors.Is(ev.err, context.DeadlineExceeded) {
					return nil, &IngressError{
						Code:    "FUNNEL_TIMEOUT",
						Message: "Timeout conectando o nó à Tailnet. Próximo passo: verifique sua conexão com a internet e, se o nó foi apagado no Tailscale, clique em \"Criar novo nó\".",
						Err:     ev.err,
					}
				}
				return nil, ev.err
			}
			n := ev.n
			if n.ErrMessage != nil && strings.TrimSpace(*n.ErrMessage) != "" {
				return nil, &IngressError{
					Code:    "TSNET_BACKEND_ERROR",
					Message: fmt.Sprintf("Erro no nó Tailscale: %s. Próximo passo: se o nó foi revogado ou removido, clique em \"Criar novo nó\".", strings.TrimSpace(*n.ErrMessage)),
				}
			}
			if hasSavedState && n.BrowseToURL != nil && strings.TrimSpace(*n.BrowseToURL) != "" {
				armStaleTimer("needs_login", browseGrace)
			}
			if n.State != nil {
				switch *n.State {
				case ipn.Running:
					stopStaleTimer()
					st, err := statusFn(ctx)
					if err != nil {
						return nil, err
					}
					if st == nil || len(st.TailscaleIPs) == 0 {
						return nil, errors.New("tsnet: nó em execução mas sem IP Tailscale atribuído")
					}
					return st, nil
				case ipn.NeedsLogin:
					if hasSavedState {
						armStaleTimer("needs_login", grace)
					}
				case ipn.NeedsMachineAuth:
					armStaleTimer("machine_auth", grace)
				case ipn.Stopped:
					if hasSavedState {
						armStaleTimer("needs_login", grace)
					}
				}
			}
		}
	}
}

func isDeterministicIngressErr(err error) bool {
	if err == nil {
		return false
	}
	var ie *IngressError
	if errors.As(err, &ie) {
		switch ie.Code {
		case "NODE_STATE_STALE", "NODE_NEEDS_MACHINE_AUTH", "FUNNEL_ACL_DENIED", "HTTPS_DISABLED":
			return true
		}
	}
	low := strings.ToLower(err.Error())
	return strings.Contains(low, "acl") ||
		strings.Contains(low, "not allowed") ||
		strings.Contains(low, "funnel not available") ||
		strings.Contains(low, "https must be enabled") ||
		strings.Contains(low, "magicdns")
}

func ensureTLSCertWithRetry(
	ctx context.Context,
	domain string,
	attempts int,
	attemptTimeout time.Duration,
	baseBackoff time.Duration,
	fetchCert func(context.Context, string) error,
) error {
	if attempts < 1 {
		attempts = 1
	}
	var lastErr error
	for i := 1; i <= attempts; i++ {
		if ctx.Err() != nil {
			lastErr = ctx.Err()
			break
		}
		aCtx, cancel := context.WithTimeout(ctx, attemptTimeout)
		err := fetchCert(aCtx, domain)
		cancel()
		if err == nil {
			return nil
		}
		lastErr = err
		log.Printf("[tsnet] emissão/validação de certificado TLS para %s falhou (tentativa %d/%d): %v", domain, i, attempts, err)
		if isDeterministicIngressErr(err) || i == attempts {
			break
		}
		wait := baseBackoff * time.Duration(i)
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			lastErr = ctx.Err()
			i = attempts
		case <-timer.C:
		}
	}

	if errors.Is(lastErr, context.DeadlineExceeded) || (lastErr != nil && (strings.Contains(strings.ToLower(lastErr.Error()), "deadline") || strings.Contains(strings.ToLower(lastErr.Error()), "timeout"))) {
		return &IngressError{
			Code:    "TLS_CERT_TIMEOUT",
			Message: fmt.Sprintf("Timeout emitindo certificado TLS Let's Encrypt para %s após %d tentativa(s). Próximo passo: confirme MagicDNS e HTTPS Certificates na aba DNS do Tailscale e tente criar a sessão novamente.", domain, attempts),
			Err:     lastErr,
		}
	}
	if lastErr != nil && isDeterministicIngressErr(lastErr) {
		return &IngressError{
			Code:    "HTTPS_DISABLED",
			Message: fmt.Sprintf("Certificado TLS indisponível para %s (%s). Próximo passo: ative MagicDNS e HTTPS Certificates na aba DNS do console do Tailscale.", domain, lastErr.Error()),
			Err:     lastErr,
		}
	}
	return &IngressError{
		Code:    "TLS_CERT_FAILED",
		Message: fmt.Sprintf("Falha emitindo certificado TLS para %s (%v). Próximo passo: confirme DNS/HTTPS na Tailnet e aguarde 1 minuto se houve emissões repetidas.", domain, lastErr),
		Err:     lastErr,
	}
}

func listenFunnelWithRetry(
	ctx context.Context,
	attempts int,
	baseBackoff time.Duration,
	listenFn func() (net.Listener, error),
) (net.Listener, error) {
	if attempts < 1 {
		attempts = 1
	}
	var lastErr error
	for i := 1; i <= attempts; i++ {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		ln, err := listenFn()
		if err == nil {
			return ln, nil
		}
		lastErr = err
		log.Printf("[tsnet] ListenFunnel falhou (tentativa %d/%d): %v", i, attempts, err)
		if isDeterministicIngressErr(err) || i == attempts {
			break
		}
		timer := time.NewTimer(baseBackoff * time.Duration(i))
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, ctx.Err()
		case <-timer.C:
		}
	}
	return nil, lastErr
}

func classifyFunnelErr(err error) (string, string) {
	if err == nil {
		return "", ""
	}
	var ie *IngressError
	if errors.As(err, &ie) && ie.Code != "" {
		return ie.Code, ie.Message
	}
	msg := err.Error()
	low := strings.ToLower(msg)
	switch {
	case strings.Contains(low, "https") && (strings.Contains(low, "enable") || strings.Contains(low, "magicdns")):
		return "HTTPS_DISABLED", "MagicDNS ou HTTPS Certificates estão desativados na Tailnet. Próximo passo: ative MagicDNS e HTTPS Certificates na aba DNS do console do Tailscale e tente novamente"
	case strings.Contains(low, "funnel") && (strings.Contains(low, "not allowed") || strings.Contains(low, "acl") || strings.Contains(low, "nodeattr") || strings.Contains(low, "capability") || strings.Contains(low, "not enabled")):
		return "FUNNEL_ACL_DENIED", "Funnel bloqueado na ACL da Tailnet para este nó. Próximo passo: habilite nodeAttrs funnel na ACL do Tailscale (Access Controls) e tente novamente."
	case strings.Contains(low, "funnel"):
		return "FUNNEL_ACL_DENIED", fmt.Sprintf("Funnel indisponível na Tailnet (%s). Próximo passo: confirme que nodeAttrs funnel está liberado na ACL e HTTPS está ativo na aba DNS do Tailscale.", msg)
	case strings.Contains(low, "deadline") || strings.Contains(low, "timeout"):
		return "FUNNEL_TIMEOUT", "Timeout conectando ao Funnel/emitindo certificado TLS. Próximo passo: confirme MagicDNS e HTTPS na Tailnet; se o nó foi removido no Tailscale, clique em \"Criar novo nó\"."
	default:
		return "FUNNEL_ERROR", fmt.Sprintf("Falha no Funnel: %s. Próximo passo: verifique a conexão e o status do nó no console do Tailscale (ou clique em \"Criar novo nó\").", msg)
	}
}
