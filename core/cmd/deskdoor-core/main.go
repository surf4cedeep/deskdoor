package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"

	"deskdoor/core/internal/approval"
	"deskdoor/core/internal/blackboard"
	"deskdoor/core/internal/dlp"
	"deskdoor/core/internal/executor"
	"deskdoor/core/internal/ingress"
	"deskdoor/core/internal/ipc"
	"deskdoor/core/internal/mcp"
	"deskdoor/core/internal/policy"
	"deskdoor/core/internal/relay"
	"deskdoor/core/internal/session"
	"deskdoor/core/internal/staging"
	"deskdoor/core/internal/updater"
	"deskdoor/core/internal/upstream"
	"deskdoor/core/internal/vault"
)

func main() {
	log.SetOutput(os.Stderr)
	log.SetFlags(log.LstdFlags | log.Lmicroseconds)

	devAddr := flag.String("dev-addr", "", "endereço local opcional para teste MCP (ex: 127.0.0.1:8787)")
	relayURLFlag := flag.String("relay-url", strings.TrimSpace(os.Getenv("DESKDOOR_RELAY_URL")), "URL opcional de servidor Relay zero-config (ex: https://relay.seudominio.com)")
	flag.Parse()

	ctx, stopSignals := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stopSignals()

	emitter := ipc.NewEmitter(os.Stdout)
	defaultShell := detectDefaultShell()
	adminVault := executor.NewAdminVault()

	var (
		urlMu         sync.RWMutex
		publicBaseURL string
		lastIngStat   = ipc.IngressStatusPayload{Status: ipc.IngressOffline}
		ingressMu     sync.Mutex
		tsIngress     *ingress.TsnetIngress
		relayClient   *relay.Client
	)

	onIngressStatus := func(st ipc.IngressStatusPayload) {
		urlMu.Lock()
		lastIngStat = st
		publicBaseURL = st.PublicURL
		urlMu.Unlock()
		_ = emitter.Emit("ingress.status", st)
	}

	getBaseURL := func() string {
		urlMu.RLock()
		defer urlMu.RUnlock()
		return publicBaseURL
	}

	if *devAddr == "" {
		if strings.TrimSpace(*relayURLFlag) != "" {
			rc, err := relay.NewClient(*relayURLFlag, onIngressStatus)
			if err != nil {
				log.Fatalf("[relay] URL inválida em --relay-url: %v", err)
			}
			relayClient = rc
		}
		var err error
		tsIngress, err = ingress.NewTsnetIngress(ingress.TsnetConfig{
			OnStatus: onIngressStatus,
		})
		if err != nil {
			log.Fatalf("[tsnet] falha inicializando diretório de estado: %v", err)
		}
	}

	tsnetDir := ""
	if tsIngress != nil {
		tsnetDir = tsIngress.StateDir()
	}

	configDir, err := vault.DefaultConfigDir()
	if err != nil {
		log.Fatalf("[config] falha resolvendo diretório de configuração: %v", err)
	}
	sysVault, vaultErr := vault.NewSystemVault(configDir)
	if vaultErr != nil {
		log.Printf("[vault] cofre do sistema indisponível (fail-closed): %v", vaultErr)
		sysVault = &vault.UnavailableVault{Reason: vaultErr.Error()}
	}
	upCatalog, err := upstream.NewCatalog(configDir, sysVault)
	if err != nil {
		log.Fatalf("[upstream] falha inicializando catálogo upstreams.json: %v", err)
	}

	var (
		muxMu           sync.RWMutex
		sessionMuxes    = make(map[string]*upstream.SessionMux)
		stagingMu       sync.RWMutex
		sessionStagings = make(map[string]*staging.Workspace)
	)
	getSessionStaging := func(sessionID string) *staging.Workspace {
		stagingMu.RLock()
		defer stagingMu.RUnlock()
		return sessionStagings[sessionID]
	}
	removeSessionStaging := func(sessionID string) {
		stagingMu.Lock()
		ws := sessionStagings[sessionID]
		delete(sessionStagings, sessionID)
		stagingMu.Unlock()
		if ws != nil {
			ws.Cleanup()
		}
	}
	getSessionMux := func(sessionID string) *upstream.SessionMux {
		muxMu.RLock()
		defer muxMu.RUnlock()
		return sessionMuxes[sessionID]
	}
	removeSessionMux := func(sessionID string) {
		muxMu.Lock()
		mux := sessionMuxes[sessionID]
		delete(sessionMuxes, sessionID)
		muxMu.Unlock()
		if mux != nil {
			mux.Close()
		}
	}
	closeAllMuxes := func() {
		muxMu.Lock()
		all := make([]*upstream.SessionMux, 0, len(sessionMuxes))
		for id, m := range sessionMuxes {
			all = append(all, m)
			delete(sessionMuxes, id)
		}
		muxMu.Unlock()
		for _, m := range all {
			m.Close()
		}
	}

	emitUpstreamsUpdated := func() {
		backend, avail, vErr := upCatalog.VaultStatus()
		_ = emitter.Emit("upstreams.updated", map[string]any{
			"upstreams":       upCatalog.Views(),
			"vault_backend":   backend,
			"vault_available": avail,
			"vault_error":     vErr,
		})
	}

	approvals := approval.NewQueue(emitter, approval.DefaultApprovalTimeout)
	board := blackboard.NewStore()

	var sessions *session.Manager
	var mcpServer *mcp.Server

	emitSession := func(s *session.Session) {
		_ = emitter.Emit("session.upsert", s.View(getBaseURL()))
	}

	cutIngress := func() {
		ingressMu.Lock()
		rc := relayClient
		ts := tsIngress
		ingressMu.Unlock()

		if rc != nil {
			_ = rc.Close()
		}
		if ts != nil {
			_ = ts.Close()
		}
	}

	ensureIngressOnline := func() error {
		ingressMu.Lock()
		defer ingressMu.Unlock()

		if relayClient != nil {
			if relayClient.Status() == ipc.IngressOnline {
				return nil
			}
			_, err := relayClient.Start(ctx, mcpServer)
			return err
		}
		if tsIngress == nil {
			return nil
		}
		if tsIngress.Status() == ipc.IngressOnline {
			return nil
		}
		ln, _, err := tsIngress.Start(ctx)
		if err != nil {
			return err
		}
		go func() {
			if err := mcpServer.Serve(ln); err != nil && !errors.Is(err, net.ErrClosed) {
				log.Printf("[mcp] listener encerrado: %v", err)
			}
		}()
		return nil
	}

	sessions = session.NewManager(session.Hooks{
		OnUpsert: emitSession,
		OnRemoved: func(sessionID, reason string, remaining int) {
			removeSessionMux(sessionID)
			approvals.CancelSession(sessionID)
			if mcpServer != nil {
				mcpServer.KillSessionProcs(sessionID)
			}
			_ = emitter.Emit("session.removed", ipc.SessionRemovedPayload{
				SessionID: sessionID,
				Reason:    reason,
			})
			if remaining == 0 {
				go cutIngress()
			}
		},
	})

	mcpServer = mcp.NewServer(mcp.Config{
		Sessions:      sessions,
		Approvals:     approvals,
		Emitter:       emitter,
		Admin:         adminVault,
		DefaultShell:  defaultShell,
		ConfigDir:     configDir,
		TsnetDir:      tsnetDir,
		NotifySession: emitSession,
		GetSessionMux: getSessionMux,
		Blackboard:    board,
	})

	var devListener net.Listener
	if *devAddr != "" {
		ln, err := net.Listen("tcp", *devAddr)
		if err != nil {
			log.Fatalf("[dev] falha ouvindo %s: %v", *devAddr, err)
		}
		devListener = ln
		devURL := "http://" + ln.Addr().String()
		urlMu.Lock()
		publicBaseURL = devURL
		lastIngStat = ipc.IngressStatusPayload{
			Status:    ipc.IngressOnline,
			PublicURL: devURL,
		}
		urlMu.Unlock()

		go func() {
			if err := mcpServer.Serve(ln); err != nil && !errors.Is(err, net.ErrClosed) {
				log.Printf("[mcp] servidor parado: %v", err)
			}
		}()
	}

	emitStateSync := func() {
		urlMu.RLock()
		ingStat := lastIngStat
		urlMu.RUnlock()

		tsAuth := false
		tsHost := ""
		ingressMu.Lock()
		rc := relayClient
		ingressMu.Unlock()
		if rc != nil {
			tsAuth = true
			tsHost = "relay · " + strings.TrimPrefix(strings.TrimPrefix(rc.RelayURL(), "https://"), "http://")
		} else if tsIngress != nil {
			tsAuth = tsIngress.HasSavedState()
			tsHost = tsIngress.Hostname()
		}
		adm := adminVault.Status()

		_ = emitter.Emit("core.ready", ipc.CoreReadyPayload{
			ProtocolVersion:    ipc.ProtocolVersion,
			OS:                 runtime.GOOS,
			Arch:               runtime.GOARCH,
			DefaultShell:       defaultShell,
			TsnetAuthenticated: tsAuth,
			TsnetHostname:      tsHost,
			IsElevated:         adm.IsElevated,
			AdminReady:         adm.AdminReady,
			AdminMethod:        adm.Method,
		})
		_ = emitter.Emit("admin.status", adm)
		_ = emitter.Emit("ingress.status", ingStat)
		emitUpstreamsUpdated()
		for _, s := range sessions.List() {
			emitSession(s)
		}
	}

	emitStateSync()

	shutdownReq := make(chan string, 1)
	requestShutdown := func(reason string) {
		select {
		case shutdownReq <- reason:
		default:
		}
	}

	handleCommand := func(cmd ipc.Command) {
		switch cmd.Type {
		case "core.ping":
			_ = emitter.ReplyOK(cmd.ID, map[string]string{"pong": "ok"})

		case "update.check":
			res, err := updater.Check(ctx, updater.Config{})
			if err != nil {
				_ = emitter.ReplyErr(cmd.ID, err)
				return
			}
			_ = emitter.ReplyOK(cmd.ID, res)

		case "update.download":
			var req struct {
				Approved bool `json:"approved"`
			}
			if err := json.Unmarshal(cmd.Payload, &req); err != nil {
				_ = emitter.ReplyErr(cmd.ID, err)
				return
			}
			res, err := updater.DownloadAndVerify(ctx, updater.Config{}, req.Approved)
			if err != nil {
				_ = emitter.ReplyErr(cmd.ID, err)
				return
			}
			_ = emitter.Emit("stream.entry", ipc.StreamEntryPayload{
				ID:      fmt.Sprintf("upd_%d", time.Now().UnixNano()),
				Kind:    "system",
				Status:  "ok",
				Summary: fmt.Sprintf("Atualização v%s baixada e verificada (Ed25519 + SHA-256)", res.Version),
				Path:    res.Path,
			})
			_ = emitter.ReplyOK(cmd.ID, res)

		case "core.sync":
			emitStateSync()
			_ = emitter.ReplyOK(cmd.ID, nil)

		case "ingress.set_relay":
			var req struct {
				URL string `json:"url"`
			}
			if err := json.Unmarshal(cmd.Payload, &req); err != nil {
				_ = emitter.ReplyErr(cmd.ID, err)
				return
			}
			rc, err := relay.NewClient(req.URL, onIngressStatus)
			if err != nil {
				_ = emitter.ReplyErr(cmd.ID, err)
				return
			}
			cutIngress()
			ingressMu.Lock()
			relayClient = rc
			ingressMu.Unlock()
			emitStateSync()
			_ = emitter.ReplyOK(cmd.ID, map[string]string{"mode": "relay", "relay_url": rc.RelayURL()})

		case "ingress.set_tsnet":
			cutIngress()
			ingressMu.Lock()
			relayClient = nil
			ingressMu.Unlock()
			emitStateSync()
			_ = emitter.ReplyOK(cmd.ID, map[string]string{"mode": "tsnet"})

		case "admin.unlock":
			var req ipc.AdminUnlockPayload
			if len(cmd.Payload) > 0 {
				if err := json.Unmarshal(cmd.Payload, &req); err != nil {
					_ = emitter.ReplyErr(cmd.ID, err)
					return
				}
			}
			st, err := adminVault.Unlock(ctx, req.Password)
			_ = emitter.Emit("admin.status", st)
			if err != nil {
				_ = emitter.ReplyErr(cmd.ID, err)
				return
			}
			_ = emitter.ReplyOK(cmd.ID, st)

		case "admin.lock":
			st := adminVault.Lock()
			_ = emitter.Emit("admin.status", st)
			_ = emitter.ReplyOK(cmd.ID, st)

		case "ingress.auth_start":
			if tsIngress == nil {
				_ = emitter.ReplyErr(cmd.ID, errors.New("modo dev ativo"))
				return
			}
			_ = emitter.ReplyOK(cmd.ID, nil)
			go func() {
				if err := tsIngress.Authenticate(ctx, ""); err == nil {
					emitStateSync()
				}
			}()

		case "ingress.auth_key":
			if tsIngress == nil {
				_ = emitter.ReplyErr(cmd.ID, errors.New("modo dev ativo"))
				return
			}
			var req ipc.IngressAuthKeyPayload
			if err := json.Unmarshal(cmd.Payload, &req); err != nil || strings.TrimSpace(req.AuthKey) == "" {
				_ = emitter.ReplyErr(cmd.ID, errors.New("auth_key obrigatória"))
				return
			}
			_ = emitter.ReplyOK(cmd.ID, nil)
			go func() {
				if err := tsIngress.Authenticate(ctx, strings.TrimSpace(req.AuthKey)); err == nil {
					emitStateSync()
				}
			}()

		case "ingress.cut":
			cutIngress()
			_ = emitter.ReplyOK(cmd.ID, nil)

		case "ingress.reset_node":
			if tsIngress == nil {
				_ = emitter.ReplyErr(cmd.ID, errors.New("modo dev ativo"))
				return
			}
			var req ipc.IngressResetNodePayload
			if len(cmd.Payload) > 0 {
				if err := json.Unmarshal(cmd.Payload, &req); err != nil {
					_ = emitter.ReplyErr(cmd.ID, err)
					return
				}
			}
			if !req.Confirm {
				_ = emitter.ReplyErr(cmd.ID, errors.New("confirmação explícita obrigatória para criar novo nó"))
				return
			}
			approvals.CancelAll()
			sessions.KillAll("node_reset")
			ingressMu.Lock()
			res, err := tsIngress.ResetNode(ctx)
			ingressMu.Unlock()
			if err != nil {
				_ = emitter.ReplyErr(cmd.ID, err)
				return
			}
			emitStateSync()
			_ = emitter.ReplyOK(cmd.ID, res)

		case "session.create":
			var req ipc.SessionCreatePayload
			if err := json.Unmarshal(cmd.Payload, &req); err != nil {
				_ = emitter.ReplyErr(cmd.ID, err)
				return
			}
			if strings.TrimSpace(req.WorkspaceRoot) == "" {
				_ = emitter.ReplyErr(cmd.ID, errors.New("workspace_root é obrigatório"))
				return
			}
			if req.TTLMinutes < 0 {
				_ = emitter.ReplyErr(cmd.ID, session.ErrInvalidTTL)
				return
			}
			canonRoot, err := policy.ResolvePath(req.WorkspaceRoot, req.WorkspaceRoot)
			if err != nil {
				_ = emitter.ReplyErr(cmd.ID, err)
				return
			}
			info, err := os.Stat(canonRoot)
			if err != nil || !info.IsDir() {
				_ = emitter.ReplyErr(cmd.ID, errors.New("workspace_root precisa ser um diretório existente"))
				return
			}
			if req.Label == "" {
				req.Label = "Sessão MCP"
			}
			if req.FreedomLevel == "" {
				req.FreedomLevel = ipc.FreedomGuarded
			}
			if req.AdminMode && !adminVault.Ready() {
				_ = emitter.ReplyErr(cmd.ID, errors.New("ative o Modo Admin no topo antes de criar sessão admin"))
				return
			}
			// No Windows já elevado via UAC, toda sessão herda privilégio admin automaticamente.
			if runtime.GOOS == "windows" && adminVault.Ready() {
				req.AdminMode = true
			}

			if err := ensureIngressOnline(); err != nil {
				_ = emitter.ReplyErr(cmd.ID, err)
				return
			}

			// Valida MCPs marcados na criação (ficam travados nesta sessão até ela encerrar).
			hasRemoteMCP := false
			for _, uid := range req.UpstreamIDs {
				u, ok := upCatalog.Get(uid)
				if !ok {
					_ = emitter.ReplyErr(cmd.ID, fmt.Errorf("MCP selecionado %q não existe no catálogo", uid))
					return
				}
				if u.Transport == upstream.TransportHTTP {
					hasRemoteMCP = true
				}
			}

			var stg *staging.Workspace
			effectiveRoot := canonRoot
			if req.GitStaging {
				var stgErr error
				stg, stgErr = staging.Create(ctx, canonRoot, "")
				if stgErr != nil {
					_ = emitter.ReplyErr(cmd.ID, stgErr)
					return
				}
				effectiveRoot = stg.EffectiveWorkspace
			}

			s, err := sessions.Create(req, effectiveRoot)
			if err != nil {
				if stg != nil {
					stg.Cleanup()
				}
				_ = emitter.ReplyErr(cmd.ID, err)
				return
			}
			s.SetRemoteMCPFlag(hasRemoteMCP)
			if stg != nil {
				stagingMu.Lock()
				sessionStagings[s.ID] = stg
				stagingMu.Unlock()
				s.SetStagingInfo(canonRoot, stg.Branch, func() { removeSessionStaging(s.ID) })
			}

			if len(req.UpstreamIDs) > 0 {
				mux, muxErr := upstream.NewSessionMux(ctx, upCatalog, req.UpstreamIDs, upstream.MuxOptions{
					SessionID: s.ID,
					OnSecurityAlert: func(alias, transport, summary, detail string) {
						_ = emitter.Emit("stream.entry", ipc.StreamEntryPayload{
							ID:                "sec_mcp_" + fmt.Sprintf("%d", time.Now().UnixNano()),
							SessionID:         s.ID,
							Kind:              "security_alert",
							Status:            "denied",
							Summary:           summary,
							Stderr:            detail,
							UpstreamAlias:     alias,
							UpstreamTransport: transport,
						})
					},
					OnPinDrift: func(drift upstream.PinDrift) {
						_ = emitter.Emit("upstream.pin_drift", ipc.PinDriftPayload{
							SessionID:       s.ID,
							UpstreamID:      drift.UpstreamID,
							UpstreamAlias:   drift.UpstreamAlias,
							ToolName:        drift.ToolName,
							ExposedName:     drift.ExposedName,
							PinnedSHA256:    drift.PinnedSHA256,
							LiveSHA256:      drift.LiveSHA256,
							Diff:            drift.Diff,
							LiveDescription: drift.LiveDescription,
							LiveInputSchema: drift.LiveInputSchema,
						})
						_ = emitter.Emit("stream.entry", ipc.StreamEntryPayload{
							ID:            "drift_" + drift.UpstreamID + "_" + drift.ToolName,
							SessionID:     s.ID,
							Kind:          "security_alert",
							Status:        "denied",
							Summary:       fmt.Sprintf("pin SHA-256 alterado em %s — bloqueada até reaprovação", drift.ExposedName),
							Diff:          drift.Diff,
							UpstreamAlias: drift.UpstreamAlias,
							UpstreamTool:  drift.ToolName,
						})
					},
					OnStatusChange: func(statuses []ipc.SessionUpstreamStatus, drifts []ipc.PinDriftPayload) {
						s.UpdateUpstreamState(statuses, drifts)
						emitSession(s)
					},
				})
				if muxErr != nil {
					_ = sessions.Kill(s.ID, "killed")
					_ = emitter.ReplyErr(cmd.ID, muxErr)
					return
				}
				st, dr := mux.SnapshotStatus()
				if _, stillAlive := sessions.GetByID(s.ID); !stillAlive {
					mux.Close()
					_ = emitter.ReplyErr(cmd.ID, errors.New("sessão encerrada durante conexão dos MCPs"))
					return
				}
				muxMu.Lock()
				sessionMuxes[s.ID] = mux
				muxMu.Unlock()
				s.SetUpstreamRuntime(func() { removeSessionMux(s.ID) }, st, dr)
			}

			emitSession(s)
			_ = emitter.ReplyOK(cmd.ID, s.View(getBaseURL()))

		case "session.update":
			var req ipc.SessionUpdatePayload
			if err := json.Unmarshal(cmd.Payload, &req); err != nil {
				_ = emitter.ReplyErr(cmd.ID, err)
				return
			}
			if req.AdminMode != nil && *req.AdminMode && !adminVault.Ready() {
				_ = emitter.ReplyErr(cmd.ID, errors.New("ative o Modo Admin no topo primeiro"))
				return
			}
			s, err := sessions.Update(req)
			if err != nil {
				_ = emitter.ReplyErr(cmd.ID, err)
				return
			}
			_ = emitter.ReplyOK(cmd.ID, s.View(getBaseURL()))

		case "session.kill":
			var req ipc.SessionKillPayload
			if err := json.Unmarshal(cmd.Payload, &req); err != nil {
				_ = emitter.ReplyErr(cmd.ID, err)
				return
			}
			if err := sessions.Kill(req.SessionID, "killed"); err != nil {
				_ = emitter.ReplyErr(cmd.ID, err)
				return
			}
			_ = emitter.ReplyOK(cmd.ID, nil)

		case "session.staging_diff":
			var req ipc.SessionStagingPayload
			if err := json.Unmarshal(cmd.Payload, &req); err != nil {
				_ = emitter.ReplyErr(cmd.ID, err)
				return
			}
			stg := getSessionStaging(req.SessionID)
			if stg == nil {
				_ = emitter.ReplyErr(cmd.ID, errors.New("sessão não está em modo Staging Git"))
				return
			}
			diffRes, err := stg.Diff(ctx)
			if err != nil {
				_ = emitter.ReplyErr(cmd.ID, err)
				return
			}
			diffRes.Patch, _ = dlp.Redact(diffRes.Patch)
			_ = emitter.ReplyOK(cmd.ID, diffRes)

		case "session.staging_apply":
			var req ipc.SessionStagingPayload
			if err := json.Unmarshal(cmd.Payload, &req); err != nil {
				_ = emitter.ReplyErr(cmd.ID, err)
				return
			}
			stg := getSessionStaging(req.SessionID)
			if stg == nil {
				_ = emitter.ReplyErr(cmd.ID, errors.New("sessão não está em modo Staging Git"))
				return
			}
			applied, err := stg.ApplyToOrigin(ctx)
			if err != nil {
				_ = emitter.ReplyErr(cmd.ID, err)
				return
			}
			summary := fmt.Sprintf("Staging Git (%s): nenhuma alteração pendente para aplicar", applied.Branch)
			if applied.Applied {
				summary = fmt.Sprintf("Staging Git (%s) aplicado no repositório real (%d arquivo(s), +%d/-%d)", applied.Branch, applied.FilesChanged, applied.Insertions, applied.Deletions)
			}
			_ = emitter.Emit("stream.entry", ipc.StreamEntryPayload{
				ID:        fmt.Sprintf("stg_apply_%d", time.Now().UnixNano()),
				SessionID: req.SessionID,
				Kind:      "system",
				Status:    "ok",
				Summary:   summary,
				Path:      stg.RepoRoot,
			})
			_ = emitter.ReplyOK(cmd.ID, applied)

		case "session.staging_discard":
			var req ipc.SessionStagingPayload
			if err := json.Unmarshal(cmd.Payload, &req); err != nil {
				_ = emitter.ReplyErr(cmd.ID, err)
				return
			}
			stg := getSessionStaging(req.SessionID)
			if stg == nil {
				_ = emitter.ReplyErr(cmd.ID, errors.New("sessão não está em modo Staging Git"))
				return
			}
			if err := stg.Discard(ctx); err != nil {
				_ = emitter.ReplyErr(cmd.ID, err)
				return
			}
			_ = emitter.Emit("stream.entry", ipc.StreamEntryPayload{
				ID:        fmt.Sprintf("stg_discard_%d", time.Now().UnixNano()),
				SessionID: req.SessionID,
				Kind:      "system",
				Status:    "ok",
				Summary:   fmt.Sprintf("Staging Git (%s) descartado — worktree resetado para HEAD", stg.Branch),
				Path:      stg.StageRepoDir,
			})
			_ = emitter.ReplyOK(cmd.ID, map[string]any{"discarded": true, "branch": stg.Branch})

		case "approval.decide":
			var req ipc.ApprovalDecidePayload
			if err := json.Unmarshal(cmd.Payload, &req); err != nil {
				_ = emitter.ReplyErr(cmd.ID, err)
				return
			}
			if err := approvals.Decide(req.ApprovalID, req.Decision, req.Pattern); err != nil {
				_ = emitter.ReplyErr(cmd.ID, err)
				return
			}
			_ = emitter.ReplyOK(cmd.ID, nil)

		case "undo.revert":
			var req ipc.UndoRevertPayload
			if err := json.Unmarshal(cmd.Payload, &req); err != nil {
				_ = emitter.ReplyErr(cmd.ID, err)
				return
			}
			s, ok := sessions.GetByID(req.SessionID)
			if !ok {
				_ = emitter.ReplyErr(cmd.ID, errors.New("sessão não encontrada"))
				return
			}
			revertedPath, err := executor.RevertWrite(s, req.EntryID)
			if err != nil {
				_ = emitter.ReplyErr(cmd.ID, err)
				return
			}
			_ = emitter.Emit("stream.entry", ipc.StreamEntryPayload{
				ID:        "undo_" + req.EntryID,
				SessionID: s.ID,
				Kind:      "undo",
				Status:    "ok",
				Summary:   fmt.Sprintf("revertido %s", revertedPath),
				Path:      revertedPath,
				Reverted:  true,
			})
			_ = emitter.ReplyOK(cmd.ID, map[string]any{
				"entry_id": req.EntryID,
				"path":     revertedPath,
				"reverted": true,
			})

		case "upstream.list":
			backend, avail, vErr := upCatalog.VaultStatus()
			_ = emitter.ReplyOK(cmd.ID, map[string]any{
				"upstreams":       upCatalog.Views(),
				"vault_backend":   backend,
				"vault_available": avail,
				"vault_error":     vErr,
				"is_elevated":     executor.IsProcessElevated(),
			})

		case "upstream.inspect":
			var req upstream.InspectUpstreamRequest
			if err := json.Unmarshal(cmd.Payload, &req); err != nil {
				_ = emitter.ReplyErr(cmd.ID, err)
				return
			}
			go func(cmdID string, r upstream.InspectUpstreamRequest) {
				res, err := upstream.InspectUpstream(ctx, upCatalog, r, nil)
				if err != nil {
					_ = emitter.ReplyErr(cmdID, err)
					return
				}
				_ = emitter.ReplyOK(cmdID, res)
			}(cmd.ID, req)

		case "upstream.save":
			var req upstream.SaveUpstreamRequest
			if err := json.Unmarshal(cmd.Payload, &req); err != nil {
				_ = emitter.ReplyErr(cmd.ID, err)
				return
			}
			saved, err := upCatalog.Save(req)
			if err != nil {
				_ = emitter.ReplyErr(cmd.ID, err)
				return
			}
			emitUpstreamsUpdated()
			_ = emitter.ReplyOK(cmd.ID, upCatalog.ViewOf(saved))

		case "upstream.delete":
			var req struct {
				ID string `json:"id"`
			}
			if err := json.Unmarshal(cmd.Payload, &req); err != nil || strings.TrimSpace(req.ID) == "" {
				_ = emitter.ReplyErr(cmd.ID, errors.New("id do MCP é obrigatório"))
				return
			}
			if err := upCatalog.Delete(req.ID); err != nil {
				_ = emitter.ReplyErr(cmd.ID, err)
				return
			}
			emitUpstreamsUpdated()
			_ = emitter.ReplyOK(cmd.ID, map[string]any{"id": req.ID, "deleted": true})

		case "upstream.reapprove_pin":
			var req struct {
				SessionID      string `json:"session_id"`
				UpstreamID     string `json:"upstream_id"`
				ToolName       string `json:"tool_name"`
				ExpectedSHA256 string `json:"expected_sha256"`
			}
			if err := json.Unmarshal(cmd.Payload, &req); err != nil {
				_ = emitter.ReplyErr(cmd.ID, err)
				return
			}
			mux := getSessionMux(req.SessionID)
			if mux == nil {
				_ = emitter.ReplyErr(cmd.ID, errors.New("sessão ou runtime MCP não encontrado"))
				return
			}
			live, err := mux.ReapproveToolPin(req.UpstreamID, req.ToolName, req.ExpectedSHA256)
			if err != nil {
				_ = emitter.ReplyErr(cmd.ID, err)
				return
			}
			updated, err := upCatalog.ReapprovePin(req.UpstreamID, req.ToolName, req.ExpectedSHA256, live)
			if err != nil {
				_ = emitter.ReplyErr(cmd.ID, err)
				return
			}
			emitUpstreamsUpdated()
			if s, ok := sessions.GetByID(req.SessionID); ok {
				emitSession(s)
			}
			_ = emitter.ReplyOK(cmd.ID, upCatalog.ViewOf(updated))

		case "panic.stop_all":
			log.Println("[core] STOP ALL acionado")
			cutIngress()
			approvals.CancelAll()
			sessions.KillAll("panic")
			if mcpServer != nil {
				mcpServer.KillAllProcs()
			}
			closeAllMuxes()
			board.ClearAll()
			st := adminVault.Lock()
			_ = emitter.Emit("admin.status", st)
			_ = emitter.ReplyOK(cmd.ID, nil)

		case "core.shutdown":
			_ = emitter.ReplyOK(cmd.ID, nil)
			requestShutdown("ipc_shutdown")

		default:
			_ = emitter.ReplyErr(cmd.ID, fmt.Errorf("comando não suportado: %s", cmd.Type))
		}
	}

	go func() {
		if err := ipc.ReadLoop(os.Stdin, handleCommand, func(merr error) {
			log.Printf("[ipc] frame ignorado: %v", merr)
		}); err != nil {
			log.Printf("[ipc] erro lendo stdin: %v", err)
		}
		requestShutdown("stdin_eof")
	}()

	select {
	case <-ctx.Done():
		log.Println("[core] encerrando por sinal do SO")
	case reason := <-shutdownReq:
		log.Printf("[core] encerrando por: %s", reason)
	}

	cutIngress()
	shutCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = mcpServer.Shutdown(shutCtx)
	if devListener != nil {
		_ = devListener.Close()
	}
	approvals.CancelAll()
	sessions.Close()
	closeAllMuxes()
	adminVault.Lock()
	log.Println("[core] cleanup concluído")
}

func detectDefaultShell() string {
	if runtime.GOOS == "windows" {
		if _, err := exec.LookPath("pwsh.exe"); err == nil {
			return "pwsh.exe"
		}
		return "powershell.exe"
	}
	if _, err := exec.LookPath("/bin/bash"); err == nil {
		return "/bin/bash"
	}
	return "/bin/sh"
}
