package ingress

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"tailscale.com/ipn"
	"tailscale.com/ipn/ipnstate"
	"tailscale.com/tailcfg"
	"tailscale.com/types/persist"
)

func writeFakeTailscaledState(t *testing.T, dir, hostname, nodeID string, loggedOut bool) {
	t.Helper()
	cache := map[ipn.StateKey][]byte{
		"_machinekey": []byte(`"mkey:test"`),
	}
	if nodeID != "" {
		profID := ipn.ProfileID("prof1")
		profKey := ipn.StateKey("profile-" + string(profID))
		profiles := map[ipn.ProfileID]ipn.LoginProfile{
			profID: {
				ID:     profID,
				Key:    profKey,
				NodeID: tailcfg.StableNodeID(nodeID),
			},
		}
		pb, err := json.Marshal(profiles)
		if err != nil {
			t.Fatalf("marshal profiles: %v", err)
		}
		prefs := ipn.NewPrefs()
		prefs.Hostname = hostname
		prefs.LoggedOut = loggedOut
		prefs.Persist = &persist.Persist{
			NodeID: tailcfg.StableNodeID(nodeID),
		}
		prb, err := json.Marshal(prefs)
		if err != nil {
			t.Fatalf("marshal prefs: %v", err)
		}
		cache[ipn.KnownProfilesStateKey] = pb
		cache[profKey] = prb
	}

	raw, err := json.Marshal(cache)
	if err != nil {
		t.Fatalf("marshal state cache: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "tailscaled.state"), raw, 0600); err != nil {
		t.Fatalf("write tailscaled.state: %v", err)
	}
}

func TestPersistentNodeKeptAcrossReopens(t *testing.T) {
	dir := t.TempDir()

	ing1, err := NewTsnetIngress(TsnetConfig{StateDir: dir})
	if err != nil {
		t.Fatalf("NewTsnetIngress #1: %v", err)
	}
	host1 := ing1.Hostname()
	if host1 == "" {
		t.Fatal("hostname inicial não pode ser vazio")
	}
	if ing1.HasSavedState() {
		t.Fatal("nó recém-criado sem autenticação não pode constar como autenticado")
	}

	// Simula autenticação concluída e salva no stateDir persistente.
	writeFakeTailscaledState(t, dir, host1, "nTEST12345", false)
	if !ing1.HasSavedState() {
		t.Fatal("esperava HasSavedState()==true após estado autenticado salvo")
	}
	_ = ing1.Close()

	// Simula fechar e reabrir (ou reinstalar mantendo stateDir): deve manter exatamente o mesmo nó.
	for reopen := 2; reopen <= 4; reopen++ {
		ingNext, err := NewTsnetIngress(TsnetConfig{StateDir: dir})
		if err != nil {
			t.Fatalf("NewTsnetIngress #%d: %v", reopen, err)
		}
		if ingNext.Hostname() != host1 {
			t.Fatalf("reabertura #%d mudou hostname: %q != %q", reopen, ingNext.Hostname(), host1)
		}
		if !ingNext.HasSavedState() {
			t.Fatalf("reabertura #%d perdeu estado autenticado salvo", reopen)
		}
		_ = ingNext.Close()
	}

	// Mesmo se hostname.txt for apagado, recupera hostname a partir do tailscaled.state salvo.
	if err := os.Remove(filepath.Join(dir, "hostname.txt")); err != nil {
		t.Fatalf("remove hostname.txt: %v", err)
	}
	ingRecovered, err := NewTsnetIngress(TsnetConfig{StateDir: dir})
	if err != nil {
		t.Fatalf("NewTsnetIngress recovery: %v", err)
	}
	if ingRecovered.Hostname() != host1 {
		t.Fatalf("esperava recuperar hostname %q do tailscaled.state, obteve %q", host1, ingRecovered.Hostname())
	}
	if !ingRecovered.HasSavedState() {
		t.Fatal("esperava HasSavedState()==true após recuperação de hostname")
	}
}

func TestHasSavedStateRejectsUnauthenticatedOrLoggedOutState(t *testing.T) {
	dir := t.TempDir()

	// Apenas _machinekey (ex.: login iniciado e abortado antes da aprovação)
	writeFakeTailscaledState(t, dir, "deskdoor-abcdef", "", false)
	ing, err := NewTsnetIngress(TsnetConfig{StateDir: dir})
	if err != nil {
		t.Fatalf("NewTsnetIngress: %v", err)
	}
	if ing.HasSavedState() {
		t.Fatal("estado só com _machinekey não pode contar como autenticado")
	}

	// Perfil marcado como LoggedOut
	writeFakeTailscaledState(t, dir, "deskdoor-abcdef", "nTEST999", true)
	if ing.HasSavedState() {
		t.Fatal("perfil LoggedOut não pode contar como autenticado")
	}

	// Perfil autenticado válido
	writeFakeTailscaledState(t, dir, "deskdoor-abcdef", "nTEST999", false)
	if !ing.HasSavedState() {
		t.Fatal("perfil autenticado válido deve retornar HasSavedState()==true")
	}
}

func TestResetNodeLogsOutOldClearsStateAndCreatesFreshNode(t *testing.T) {
	dir := t.TempDir()
	var loggedOutDir, loggedOutHost string
	logoutCalls := 0

	ing, err := NewTsnetIngress(TsnetConfig{
		StateDir: dir,
		LogoutHook: func(ctx context.Context, stateDir, hostname string) error {
			logoutCalls++
			loggedOutDir = stateDir
			loggedOutHost = hostname
			return nil
		},
	})
	if err != nil {
		t.Fatalf("NewTsnetIngress: %v", err)
	}
	oldHost := ing.Hostname()
	writeFakeTailscaledState(t, dir, oldHost, "nOLDNODE", false)
	if err := os.WriteFile(filepath.Join(dir, "tailscaled.log1.txt"), []byte("log antigo"), 0600); err != nil {
		t.Fatalf("write log: %v", err)
	}

	res, err := ing.ResetNode(context.Background())
	if err != nil {
		t.Fatalf("ResetNode: %v", err)
	}
	if logoutCalls != 1 {
		t.Fatalf("esperava 1 chamada ao logout do nó antigo, obteve %d", logoutCalls)
	}
	if loggedOutDir != dir || loggedOutHost != oldHost {
		t.Fatalf("logout chamado com (%q, %q), esperava (%q, %q)", loggedOutDir, loggedOutHost, dir, oldHost)
	}
	if !res.LoggedOut || res.LogoutError != "" {
		t.Fatalf("resultado de logout inesperado: %+v", res)
	}
	if res.OldHostname != oldHost {
		t.Fatalf("OldHostname=%q, esperava %q", res.OldHostname, oldHost)
	}
	if res.NewHostname == "" || res.NewHostname == oldHost {
		t.Fatalf("esperava novo hostname distinto de %q, obteve %q", oldHost, res.NewHostname)
	}
	if ing.Hostname() != res.NewHostname {
		t.Fatalf("ing.Hostname()=%q, esperava %q", ing.Hostname(), res.NewHostname)
	}
	if ing.HasSavedState() {
		t.Fatal("após ResetNode, HasSavedState() deve ser false para autenticar novo nó")
	}
	if _, err := os.Stat(filepath.Join(dir, "tailscaled.state")); !os.IsNotExist(err) {
		t.Fatalf("tailscaled.state antigo deveria ter sido removido, err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "tailscaled.log1.txt")); !os.IsNotExist(err) {
		t.Fatalf("arquivo auxiliar antigo deveria ter sido removido, err=%v", err)
	}

	// Reabrir mantém o novo hostname limpo aguardando autenticação.
	ing2, err := NewTsnetIngress(TsnetConfig{StateDir: dir})
	if err != nil {
		t.Fatalf("NewTsnetIngress após reset: %v", err)
	}
	if ing2.Hostname() != res.NewHostname {
		t.Fatalf("reabertura após reset mudou hostname: %q != %q", ing2.Hostname(), res.NewHostname)
	}
	if ing2.HasSavedState() {
		t.Fatal("reabertura antes de autenticar novo nó deve continuar HasSavedState()==false")
	}
}

func TestResetNodeOfflineLogoutStillClearsLocalNode(t *testing.T) {
	dir := t.TempDir()
	ing, err := NewTsnetIngress(TsnetConfig{
		StateDir: dir,
		LogoutHook: func(ctx context.Context, stateDir, hostname string) error {
			return errors.New("sem conexão com control server")
		},
	})
	if err != nil {
		t.Fatalf("NewTsnetIngress: %v", err)
	}
	oldHost := ing.Hostname()
	writeFakeTailscaledState(t, dir, oldHost, "nOFFLINE", false)

	res, err := ing.ResetNode(context.Background())
	if err != nil {
		t.Fatalf("ResetNode offline não deveria falhar localmente: %v", err)
	}
	if res.LoggedOut {
		t.Fatal("LoggedOut deve ser false quando logout remoto falha")
	}
	if res.LogoutError == "" {
		t.Fatal("LogoutError deve registrar o motivo da falha de logout remoto")
	}
	if res.NewHostname == "" || res.NewHostname == oldHost {
		t.Fatalf("esperava novo hostname distinto mesmo offline: %+v", res)
	}
	if ing.HasSavedState() {
		t.Fatal("estado antigo deve ser limpo localmente mesmo se logout remoto falhar")
	}
}

func TestResetNodeSucceedsEvenIfTsnetLogFileIsLocked(t *testing.T) {
	dir := t.TempDir()
	ing, err := NewTsnetIngress(TsnetConfig{
		StateDir: dir,
		LogoutHook: func(ctx context.Context, stateDir, hostname string) error {
			return nil
		},
	})
	if err != nil {
		t.Fatalf("NewTsnetIngress: %v", err)
	}
	oldHost := ing.Hostname()
	writeFakeTailscaledState(t, dir, oldHost, "nLOCKLOG", false)

	// Mantém um handle aberto em tailscaled.log1.txt (como o filch no Windows).
	logPath := filepath.Join(dir, "tailscaled.log1.txt")
	f, err := os.OpenFile(logPath, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		t.Fatalf("open log file: %v", err)
	}
	defer f.Close()
	_, _ = f.WriteString("log ativo")

	res, err := ing.ResetNode(context.Background())
	if err != nil {
		t.Fatalf("ResetNode falhou com log travado: %v", err)
	}
	if res.NewHostname == "" || res.NewHostname == oldHost {
		t.Fatalf("esperava novo hostname distinto de %q, obteve %+v", oldHost, res)
	}
	if ing.HasSavedState() {
		t.Fatal("tailscaled.state deve ter sido removido mesmo com log travado")
	}
	if _, err := os.Stat(filepath.Join(dir, "tailscaled.state")); !os.IsNotExist(err) {
		t.Fatalf("tailscaled.state ainda existe: %v", err)
	}
}

func TestWaitForNodeReadyDetectsStaleDeletedNode(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	ch := make(chan ipn.Notify, 3)
	stStarting := ipn.Starting
	stNeedsLogin := ipn.NeedsLogin
	url := "https://login.tailscale.com/a/stale123"
	ch <- ipn.Notify{State: &stStarting}
	ch <- ipn.Notify{State: &stNeedsLogin, BrowseToURL: &url}

	next := func() (ipn.Notify, error) {
		select {
		case n := <-ch:
			return n, nil
		case <-ctx.Done():
			return ipn.Notify{}, ctx.Err()
		}
	}

	_, err := waitForNodeReady(ctx, next, nil, true, 120*time.Millisecond, 40*time.Millisecond)
	if err == nil {
		t.Fatal("esperava erro NODE_STATE_STALE quando nó salvo cai em NeedsLogin")
	}
	code, msg := classifyFunnelErr(err)
	if code != "NODE_STATE_STALE" {
		t.Fatalf("code=%q, esperava NODE_STATE_STALE (msg=%q)", code, msg)
	}
	if !strings.Contains(msg, "Criar novo nó") {
		t.Fatalf("mensagem deve guiar para Criar novo nó, obteve: %q", msg)
	}
}

func TestWaitForNodeReadyIgnoresTransientNeedsLogin(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	ch := make(chan ipn.Notify, 3)
	stNeedsLogin := ipn.NeedsLogin
	stRunning := ipn.Running
	ch <- ipn.Notify{State: &stNeedsLogin}
	go func() {
		time.Sleep(25 * time.Millisecond)
		ch <- ipn.Notify{State: &stRunning}
	}()

	next := func() (ipn.Notify, error) {
		select {
		case n := <-ch:
			return n, nil
		case <-ctx.Done():
			return ipn.Notify{}, ctx.Err()
		}
	}
	statusFn := func(context.Context) (*ipnstate.Status, error) {
		return &ipnstate.Status{
			TailscaleIPs: []netip.Addr{netip.MustParseAddr("100.64.0.10")},
		}, nil
	}

	st, err := waitForNodeReady(ctx, next, statusFn, true, 150*time.Millisecond, 100*time.Millisecond)
	if err != nil {
		t.Fatalf("NeedsLogin transitório não deveria falhar: %v", err)
	}
	if st == nil || len(st.TailscaleIPs) != 1 {
		t.Fatalf("status inesperado: %+v", st)
	}
}

func TestWaitForNodeReadyDetectsMachineAuthPending(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	ch := make(chan ipn.Notify, 1)
	stAuth := ipn.NeedsMachineAuth
	ch <- ipn.Notify{State: &stAuth}

	next := func() (ipn.Notify, error) {
		select {
		case n := <-ch:
			return n, nil
		case <-ctx.Done():
			return ipn.Notify{}, ctx.Err()
		}
	}

	_, err := waitForNodeReady(ctx, next, nil, true, 40*time.Millisecond, 30*time.Millisecond)
	if err == nil {
		t.Fatal("esperava NODE_NEEDS_MACHINE_AUTH")
	}
	code, msg := classifyFunnelErr(err)
	if code != "NODE_NEEDS_MACHINE_AUTH" {
		t.Fatalf("code=%q, esperava NODE_NEEDS_MACHINE_AUTH (msg=%q)", code, msg)
	}
	if !strings.Contains(msg, "Próximo passo:") {
		t.Fatalf("esperava próximo passo na mensagem: %q", msg)
	}
}

func TestEnsureTLSCertWithRetryRecoversAndReportsError(t *testing.T) {
	calls := 0
	err := ensureTLSCertWithRetry(context.Background(), "deskdoor-x.tail.ts.net", 3, time.Second, 5*time.Millisecond, func(ctx context.Context, d string) error {
		calls++
		if calls < 3 {
			return errors.New("temporary acme challenge propagation")
		}
		return nil
	})
	if err != nil {
		t.Fatalf("esperava sucesso na 3a tentativa, obteve: %v", err)
	}
	if calls != 3 {
		t.Fatalf("esperava 3 tentativas, obteve %d", calls)
	}

	// Timeout persistente deve devolver TLS_CERT_TIMEOUT com causa + próximo passo.
	timeoutCalls := 0
	err = ensureTLSCertWithRetry(context.Background(), "deskdoor-x.tail.ts.net", 2, time.Second, 5*time.Millisecond, func(ctx context.Context, d string) error {
		timeoutCalls++
		return context.DeadlineExceeded
	})
	code, msg := classifyFunnelErr(err)
	if code != "TLS_CERT_TIMEOUT" || timeoutCalls != 2 {
		t.Fatalf("esperava TLS_CERT_TIMEOUT após 2 tentativas, obteve code=%q calls=%d msg=%q", code, timeoutCalls, msg)
	}
	if !strings.Contains(msg, "Próximo passo:") {
		t.Fatalf("esperava próximo passo na mensagem: %q", msg)
	}
}

func TestListenFunnelWithRetryAndClassifyFunnelErr(t *testing.T) {
	// Erro determinístico de ACL não deve fazer retry inútil.
	aclCalls := 0
	_, err := listenFunnelWithRetry(context.Background(), 3, 5*time.Millisecond, func() (net.Listener, error) {
		aclCalls++
		return nil, errors.New("Funnel not allowed by ACL nodeAttrs")
	})
	if err == nil || aclCalls != 1 {
		t.Fatalf("ACL negada deve falhar em 1 tentativa, obteve calls=%d err=%v", aclCalls, err)
	}
	code, msg := classifyFunnelErr(err)
	if code != "FUNNEL_ACL_DENIED" || !strings.Contains(msg, "Próximo passo:") {
		t.Fatalf("classificação ACL inesperada: code=%q msg=%q", code, msg)
	}

	// Erro transitório recupera na 2a tentativa.
	transientCalls := 0
	ln, err := listenFunnelWithRetry(context.Background(), 3, 5*time.Millisecond, func() (net.Listener, error) {
		transientCalls++
		if transientCalls == 1 {
			return nil, errors.New("temporary control glitch")
		}
		return net.Listen("tcp", "127.0.0.1:0")
	})
	if err != nil || ln == nil || transientCalls != 2 {
		t.Fatalf("esperava recuperação na 2a tentativa, calls=%d err=%v", transientCalls, err)
	}
	_ = ln.Close()
}

// DD-16: authURL só https de host Tailscale.
func TestValidTailscaleAuthURL(t *testing.T) {
	valid := []string{
		"https://login.tailscale.com/a/abc123",
		"https://tailscale.com/login",
		"https://controlplane.tailscale.com/a/x?y=1",
	}
	for _, u := range valid {
		if !validTailscaleAuthURL(u) {
			t.Errorf("válida rejeitada: %s", u)
		}
	}
	invalid := []string{
		"http://login.tailscale.com/a/abc",
		"https://login.tailscale.com.evil.com/a/abc",
		"https://evil.com/a/abc",
		"https://user:pass@login.tailscale.com/a/abc",
		"https://login.tailscale.com:8443/a/abc",
		"javascript:alert(1)",
		"https://login.tailscale.com/a/abc def",
		"",
	}
	for _, u := range invalid {
		if validTailscaleAuthURL(u) {
			t.Errorf("inválida aceita: %s", u)
		}
	}
}
