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
	"deskdoor/core/internal/executor"
	"deskdoor/core/internal/ingress"
	"deskdoor/core/internal/ipc"
	"deskdoor/core/internal/mcp"
	"deskdoor/core/internal/policy"
	"deskdoor/core/internal/session"
)

func main() {
	log.SetOutput(os.Stderr)
	log.SetFlags(log.LstdFlags | log.Lmicroseconds)

	devAddr := flag.String("dev-addr", "", "endereço local opcional para teste MCP (ex: 127.0.0.1:8787)")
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
	)

	getBaseURL := func() string {
		urlMu.RLock()
		defer urlMu.RUnlock()
		return publicBaseURL
	}

	if *devAddr == "" {
		var err error
		tsIngress, err = ingress.NewTsnetIngress(ingress.TsnetConfig{
			OnStatus: func(st ipc.IngressStatusPayload) {
				urlMu.Lock()
				lastIngStat = st
				publicBaseURL = st.PublicURL
				urlMu.Unlock()
				_ = emitter.Emit("ingress.status", st)
			},
		})
		if err != nil {
			log.Fatalf("[tsnet] falha inicializando diretório de estado: %v", err)
		}
	}

	tsnetDir := ""
	if tsIngress != nil {
		tsnetDir = tsIngress.StateDir()
	}

	approvals := approval.NewQueue(emitter, approval.DefaultApprovalTimeout)

	var sessions *session.Manager
	var mcpServer *mcp.Server

	emitSession := func(s *session.Session) {
		_ = emitter.Emit("session.upsert", s.View(getBaseURL()))
	}

	cutIngress := func() {
		if tsIngress == nil {
			return
		}
		ingressMu.Lock()
		defer ingressMu.Unlock()
		_ = tsIngress.Close()
	}

	ensureIngressOnline := func() error {
		if tsIngress == nil {
			return nil
		}
		ingressMu.Lock()
		defer ingressMu.Unlock()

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
			approvals.CancelSession(sessionID)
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
		TsnetDir:      tsnetDir,
		NotifySession: emitSession,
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
		if tsIngress != nil {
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

		case "core.sync":
			emitStateSync()
			_ = emitter.ReplyOK(cmd.ID, nil)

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

			s, err := sessions.Create(req, canonRoot)
			if err != nil {
				_ = emitter.ReplyErr(cmd.ID, err)
				return
			}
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

		case "panic.stop_all":
			log.Println("[core] STOP ALL acionado")
			cutIngress()
			approvals.CancelAll()
			sessions.KillAll("panic")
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

