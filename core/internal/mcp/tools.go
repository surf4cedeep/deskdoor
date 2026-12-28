package mcp

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"runtime"
	"strings"
	"time"

	"deskdoor/core/internal/blackboard"
	"deskdoor/core/internal/dlp"
	"deskdoor/core/internal/executor"
	"deskdoor/core/internal/ipc"
	"deskdoor/core/internal/policy"
	"deskdoor/core/internal/session"
	"deskdoor/core/internal/upstream"
)

type ToolDef struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
	Annotations map[string]any `json:"annotations,omitempty"`
}

type ToolCallResult struct {
	Content []ToolContent `json:"content"`
	IsError bool          `json:"isError,omitempty"`
}

type ToolContent struct {
	Type     string `json:"type"`
	Text     string `json:"text,omitempty"`
	MimeType string `json:"mimeType,omitempty"`
	Data     string `json:"data,omitempty"`
}

func toolDefinitions(defaultShell string) []ToolDef {
	return []ToolDef{
		{
			Name:        string(ipc.ToolFSList),
			Description: "Lista arquivos e diretórios. Caminhos relativos usam o workspace_root da sessão.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"path":           map[string]any{"type": "string", "description": "Diretório alvo (padrão: workspace_root)"},
					"depth":          map[string]any{"type": "integer", "description": "Profundidade 1..3 (padrão: 1)"},
					"include_hidden": map[string]any{"type": "boolean", "description": "Incluir arquivos ocultos (padrão: false)"},
				},
			},
		},
		{
			Name:        string(ipc.ToolFSRead),
			Description: "Lê arquivo de texto por faixa de linhas (128 KB/chamada) ou lote: files=[{path,start_line?,max_lines?}] até 10 arquivos.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"path":       map[string]any{"type": "string"},
					"start_line": map[string]any{"type": "integer", "description": "Linha inicial 1-based (padrão: 1)"},
					"max_lines":  map[string]any{"type": "integer", "description": "Máximo de linhas (padrão: 300)"},
					"files":      map[string]any{"type": "array", "description": "Lote de até 10 leituras", "items": map[string]any{"type": "object", "required": []string{"path"}, "properties": map[string]any{"path": map[string]any{"type": "string"}, "start_line": map[string]any{"type": "integer"}, "max_lines": map[string]any{"type": "integer"}}}},
				},
			},
		},
		{
			Name:        string(ipc.ToolFSSearch),
			Description: "Busca texto ou regex em arquivos dentro do workspace sem invocar shell (pula caminhos protegidos e aplica DLP na saída).",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"query"},
				"properties": map[string]any{
					"query":          map[string]any{"type": "string", "description": "Texto ou padrão regex a buscar"},
					"path":           map[string]any{"type": "string", "description": "Subdiretório alvo (padrão: workspace_root)"},
					"regex":          map[string]any{"type": "boolean", "description": "Interpretar query como regex (padrão: false)"},
					"case_sensitive": map[string]any{"type": "boolean", "description": "Diferenciar maiúsculas/minúsculas (padrão: false)"},
					"max_results":    map[string]any{"type": "integer", "description": "Máximo de resultados (padrão: 50, teto: 200)"},
					"file_glob":      map[string]any{"type": "string", "description": "Filtro de arquivo ex.: **/*.go"},
					"context_lines":  map[string]any{"type": "integer", "description": "Linhas de contexto 0..5"},
					"files_only":     map[string]any{"type": "boolean", "description": "Só lista arquivos com match"},
				},
			},
		},
		{
			Name:        string(ipc.ToolFSGlob),
			Description: "Lista arquivos por padrão glob (** atravessa diretórios), respeita .gitignore e caminhos protegidos.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"pattern"},
				"properties": map[string]any{
					"pattern":        map[string]any{"type": "string", "description": "Ex.: **/*.go, desktop/src/**/*.tsx"},
					"path":           map[string]any{"type": "string", "description": "Subdiretório alvo (padrão: workspace_root)"},
					"max_results":    map[string]any{"type": "integer", "description": "Padrão: 200, teto: 1000"},
					"include_hidden": map[string]any{"type": "boolean"},
				},
			},
		},
		{
			Name:        string(ipc.ToolFSReadImage),
			Description: "Lê imagem local (PNG/JPEG/GIF/WebP) como bloco image MCP, redimensionada p/ máx 1280px e 512 KB.",
			InputSchema: map[string]any{
				"type":       "object",
				"required":   []string{"path"},
				"properties": map[string]any{"path": map[string]any{"type": "string"}},
			},
		},
		{
			Name:        string(ipc.ToolGitRead),
			Description: "Executa leitura Git tipada sem shell (status, diff, log, branch) dentro do workspace.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"op"},
				"properties": map[string]any{
					"op":     map[string]any{"type": "string", "enum": []string{"status", "diff", "log", "branch"}},
					"path":   map[string]any{"type": "string", "description": "Subcaminho relativo opcional para diff"},
					"staged": map[string]any{"type": "boolean", "description": "Usar --cached no diff (padrão: false)"},
					"limit":  map[string]any{"type": "integer", "description": "Número de commits no log (1..50, padrão: 10)"},
				},
			},
		},
		{
			Name:        string(ipc.ToolTestRun),
			Description: "Executa suíte de testes tipada sem shell (runners: go, cargo, npm, pytest) com saída limitada a 64 KB e DLP.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"runner"},
				"properties": map[string]any{
					"runner":      map[string]any{"type": "string", "enum": []string{"go", "cargo", "npm", "pytest"}},
					"cwd":         map[string]any{"type": "string", "description": "Subdiretório de trabalho (padrão: workspace_root)"},
					"target":      map[string]any{"type": "string", "description": "Alvo relativo opcional (ex.: ./..., tests/unit.py)"},
					"filter":      map[string]any{"type": "string", "description": "Filtro opcional de teste (sem metacaracteres)"},
					"verbose":     map[string]any{"type": "boolean"},
					"timeout_sec": map[string]any{"type": "integer", "description": "Timeout em segundos (padrão: 60, teto: 300)"},
				},
			},
		},
		{
			Name:        string(ipc.ToolBlackboardRead),
			Description: "Lê notas efêmeras em RAM no blackboard compartilhado do workspace (zera ao fechar/STOP ALL).",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"key":    map[string]any{"type": "string", "description": "Chave exata opcional"},
					"prefix": map[string]any{"type": "string", "description": "Prefixo opcional para listar entradas"},
				},
			},
		},
		{
			Name:        string(ipc.ToolBlackboardWrite),
			Description: "Grava ou remove uma nota efêmera em RAM no blackboard compartilhado do workspace (DLP aplicado).",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"op", "key"},
				"properties": map[string]any{
					"op":     map[string]any{"type": "string", "enum": []string{"set", "delete"}},
					"key":    map[string]any{"type": "string", "description": "Chave [a-zA-Z0-9_./-]{1,64}"},
					"value":  map[string]any{"type": "string", "description": "Conteúdo da nota (até 16 KB, obrigatório em set)"},
					"author": map[string]any{"type": "string", "description": "Identificador opcional do agente/cliente"},
					"tags":   map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
				},
			},
		},
		{
			Name:        string(ipc.ToolSessionHandoff),
			Description: "Exporta ou lê o pacote de handoff estruturado em RAM (resumo, próximos passos, blackboard e atividade recente) para transferir contexto entre IAs.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"op"},
				"properties": map[string]any{
					"op":         map[string]any{"type": "string", "enum": []string{"export", "read"}},
					"summary":    map[string]any{"type": "string", "description": "Resumo do estado atual (obrigatório em export)"},
					"next_steps": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
					"author":     map[string]any{"type": "string", "description": "Agente/cliente de origem"},
				},
			},
		},
		{
			Name:        string(ipc.ToolFSWrite),
			Description: "Cria ou edita arquivo de texto (gera diff e snapshot de reversão). Use mode='replace' para edições pontuais.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"path", "content"},
				"properties": map[string]any{
					"path":     map[string]any{"type": "string"},
					"content":  map[string]any{"type": "string", "description": "Conteúdo completo (overwrite) ou texto substituto (replace)"},
					"mode":     map[string]any{"type": "string", "enum": []string{"overwrite", "replace"}},
					"old_text": map[string]any{"type": "string", "description": "Trecho exato e único a substituir quando mode='replace'"},
				},
			},
		},
		{
			Name: string(ipc.ToolShellExec),
			Description: fmt.Sprintf(
				"Executa comando no shell local (OS: %s/%s, shell: %s). Saída limitada a 64 KB. "+
					"Com modo admin ativo na sessão: no Linux use as_admin=true ou prefixo 'sudo ...'; no Windows já roda elevado.",
				runtime.GOOS, runtime.GOARCH, defaultShell,
			),
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"command"},
				"properties": map[string]any{
					"command":     map[string]any{"type": "string"},
					"cwd":         map[string]any{"type": "string", "description": "Diretório de trabalho (padrão: workspace_root)"},
					"timeout_sec": map[string]any{"type": "integer", "description": "Timeout em segundos (padrão: 60)"},
					"as_admin":    map[string]any{"type": "boolean", "description": "Executa elevado (requer admin_mode ativo na sessão)"},
				},
			},
		},
		{
			Name:        string(ipc.ToolFSPatch),
			Description: "Edição multi-hunk/multi-arquivo atômica: valida tudo antes, 1 aprovação, diff único, snapshot por arquivo.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"files"},
				"properties": map[string]any{
					"files": map[string]any{"type": "array", "description": "Até 20 arquivos", "items": map[string]any{"type": "object", "required": []string{"path", "edits"}, "properties": map[string]any{
						"path":  map[string]any{"type": "string"},
						"edits": map[string]any{"type": "array", "items": map[string]any{"type": "object", "required": []string{"old_text", "new_text"}, "properties": map[string]any{"old_text": map[string]any{"type": "string"}, "new_text": map[string]any{"type": "string"}, "replace_all": map[string]any{"type": "boolean"}}}},
					}}},
				},
			},
		},
		{
			Name:        string(ipc.ToolFSManage),
			Description: "Apaga arquivo/diretório vazio ou move/renomeia, pela mesma política/aprovação/snapshot do fs_write.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"op", "path"},
				"properties": map[string]any{
					"op":        map[string]any{"type": "string", "enum": []string{"delete", "move"}},
					"path":      map[string]any{"type": "string"},
					"dest":      map[string]any{"type": "string", "description": "Destino (move)"},
					"overwrite": map[string]any{"type": "boolean"},
				},
			},
		},
		{
			Name:        string(ipc.ToolProcStart),
			Description: "Sobe processo em background (dev server/watcher/build longo), máx 5/sessão, morre no proc_stop/kill/STOP ALL/fechar.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"command"},
				"properties": map[string]any{
					"command":  map[string]any{"type": "string"},
					"cwd":      map[string]any{"type": "string"},
					"as_admin": map[string]any{"type": "boolean"},
				},
			},
		},
		{
			Name:        string(ipc.ToolProcRead),
			Description: "Lê stdout/stderr (ring 64 KB, DLP) e estado de processo em background.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"proc_id"},
				"properties": map[string]any{
					"proc_id":       map[string]any{"type": "string"},
					"stdout_offset": map[string]any{"type": "integer"},
					"stderr_offset": map[string]any{"type": "integer"},
				},
			},
		},
		{
			Name:        string(ipc.ToolProcStop),
			Description: "Mata processo em background e sua árvore inteira.",
			InputSchema: map[string]any{
				"type":       "object",
				"required":   []string{"proc_id"},
				"properties": map[string]any{"proc_id": map[string]any{"type": "string"}},
			},
		},
		{
			Name:        string(ipc.ToolCheckRun),
			Description: "Verificação tipada sem shell: preset build/typecheck/lint/test (runner auto/go/cargo/npm/pnpm/bun/pytest/dotnet/make; args extras sem flags) ou bin+args livres (execução arbitrária: exige aprovação abaixo de L3, comando completo no card).",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"preset":      map[string]any{"type": "string", "enum": []string{"build", "typecheck", "lint", "test"}},
					"runner":      map[string]any{"type": "string", "enum": []string{"auto", "go", "cargo", "npm", "pnpm", "bun", "pytest", "dotnet", "make"}},
					"bin":         map[string]any{"type": "string", "description": "Binário simples no PATH (alternativa ao preset)"},
					"args":        map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
					"cwd":         map[string]any{"type": "string"},
					"timeout_sec": map[string]any{"type": "integer", "description": "Padrão: 120, teto: 300"},
				},
			},
		},
	}
}

// readActions / actActions: projeção compacta (deskdoor_read / deskdoor_act).
var readActions = []string{"fs_list", "fs_read", "fs_search", "fs_glob", "fs_read_image", "git_read", "proc_read", "blackboard_read"}
var actActions = []string{"fs_write", "fs_patch", "fs_manage", "shell_exec", "test_run", "check_run", "proc_start", "proc_stop", "blackboard_write", "session_handoff"}

var actionSignatures = map[string]string{
	"fs_list": "{path?, depth?, include_hidden?}", "fs_read": "{path, start_line?, max_lines?} ou {files:[{path,start_line?,max_lines?}]}",
	"fs_search": "{query, path?, regex?, case_sensitive?, max_results?, file_glob?, context_lines?, files_only?}",
	"fs_glob":   "{pattern, path?, max_results?, include_hidden?}", "fs_read_image": "{path}",
	"git_read": "{op:status|diff|log|branch, path?, staged?, limit?}", "proc_read": "{proc_id, stdout_offset?, stderr_offset?}",
	"blackboard_read": "{key?, prefix?}", "fs_write": "{path, content, mode?, old_text?}",
	"fs_patch": "{files:[{path, edits:[{old_text,new_text,replace_all?}]}]}", "fs_manage": "{op:delete|move, path, dest?, overwrite?}",
	"shell_exec": "{command, cwd?, timeout_sec?, as_admin?}", "test_run": "{runner, cwd?, target?, filter?, verbose?, timeout_sec?}",
	"check_run":  "{preset:build|typecheck|lint|test, runner?, cwd?, args?, timeout_sec?} ou {bin, args, cwd?}",
	"proc_start": "{command, cwd?, as_admin?}", "proc_stop": "{proc_id}",
	"blackboard_write": "{op:set|delete, key, value?, author?, tags?}", "session_handoff": "{op:export|read, summary?, next_steps?, author?}",
}

func compactToolDefinitions(sess *session.Session) []ToolDef {
	_, multi := sess.ToolMode()
	_, level, _ := sess.PolicySnapshot()
	filter := func(in []string) []string {
		out := []string{}
		for _, a := range in {
			if !multi && (a == "blackboard_read" || a == "blackboard_write" || a == "session_handoff") {
				continue
			}
			out = append(out, a)
		}
		return out
	}
	schema := func(actions []string, batch bool) map[string]any {
		props := map[string]any{
			"action": map[string]any{"type": "string", "enum": actions},
			"params": map[string]any{"type": "object", "description": "Parâmetros da ação (mesmos da tool individual)"},
		}
		if batch {
			props["batch"] = map[string]any{"type": "array", "description": "Até 10 leituras numa chamada: [{action, params}]", "items": map[string]any{"type": "object", "required": []string{"action"}, "properties": map[string]any{"action": map[string]any{"type": "string", "enum": actions}, "params": map[string]any{"type": "object"}}}}
		}
		return map[string]any{"type": "object", "properties": props}
	}
	defs := []ToolDef{{
		Name: string(ipc.ToolDeskdoorRead), Description: "Leitura compacta DeskDoor: action+params (ou batch de leituras). Política/DLP internos enxergam a ação real.",
		InputSchema: schema(filter(readActions), true), Annotations: map[string]any{"readOnlyHint": true},
	}}
	if level != ipc.FreedomRead {
		defs = append(defs, ToolDef{
			Name: string(ipc.ToolDeskdoorAct), Description: "Ação compacta DeskDoor: action+params. Política/aprovação/DLP/staging internos enxergam a ação real.",
			InputSchema: schema(filter(actActions), false), Annotations: map[string]any{"destructiveHint": true},
		})
	}
	return defs
}

// visibleToolDefinitions aplica compacto e sessão solo (sem blackboard/handoff).
func visibleToolDefinitions(sess *session.Session, defaultShell string) []ToolDef {
	compact, multi := sess.ToolMode()
	if compact {
		return compactToolDefinitions(sess)
	}
	defs := toolDefinitions(defaultShell)
	if multi {
		return defs
	}
	out := defs[:0]
	for _, d := range defs {
		if d.Name == "blackboard_read" || d.Name == "blackboard_write" || d.Name == "session_handoff" {
			continue
		}
		out = append(out, d)
	}
	return out
}

func (s *Server) dispatchTool(ctx context.Context, sess *session.Session, name string, rawArgs json.RawMessage) ToolCallResult {
	entryID := "evt_" + newRandHex(6)
	tool := ipc.ToolName(name)
	if _, multi := sess.ToolMode(); !multi && (tool == ipc.ToolBlackboardRead || tool == ipc.ToolBlackboardWrite || tool == ipc.ToolSessionHandoff) {
		return toolErr("blackboard/handoff ocultos em sessão solo; crie a sessão com multi-IA ligado")
	}

	switch tool {
	case ipc.ToolFSList:
		return s.handleFSList(ctx, sess, entryID, rawArgs)
	case ipc.ToolFSRead:
		return s.handleFSRead(ctx, sess, entryID, rawArgs)
	case ipc.ToolFSSearch:
		return s.handleFSSearch(ctx, sess, entryID, rawArgs)
	case ipc.ToolFSWrite:
		return s.handleFSWrite(ctx, sess, entryID, rawArgs)
	case ipc.ToolGitRead:
		return s.handleGitRead(ctx, sess, entryID, rawArgs)
	case ipc.ToolTestRun:
		return s.handleTestRun(ctx, sess, entryID, rawArgs)
	case ipc.ToolBlackboardRead:
		return s.handleBlackboardRead(ctx, sess, entryID, rawArgs)
	case ipc.ToolBlackboardWrite:
		return s.handleBlackboardWrite(ctx, sess, entryID, rawArgs)
	case ipc.ToolSessionHandoff:
		return s.handleSessionHandoff(ctx, sess, entryID, rawArgs)
	case ipc.ToolShellExec:
		return s.handleShellExec(ctx, sess, entryID, rawArgs)
	case ipc.ToolFSGlob:
		return s.handleFSGlob(ctx, sess, entryID, rawArgs)
	case ipc.ToolFSPatch:
		return s.handleFSPatch(ctx, sess, entryID, rawArgs)
	case ipc.ToolFSManage:
		return s.handleFSManage(ctx, sess, entryID, rawArgs)
	case ipc.ToolProcStart:
		return s.handleProcStart(ctx, sess, entryID, rawArgs)
	case ipc.ToolProcRead:
		return s.handleProcRead(ctx, sess, entryID, rawArgs)
	case ipc.ToolProcStop:
		return s.handleProcStop(ctx, sess, entryID, rawArgs)
	case ipc.ToolFSReadImage:
		return s.handleFSReadImage(ctx, sess, entryID, rawArgs)
	case ipc.ToolCheckRun:
		return s.handleCheckRun(ctx, sess, entryID, rawArgs)
	case ipc.ToolDeskdoorRead:
		return s.handleCompact(ctx, sess, rawArgs, true)
	case ipc.ToolDeskdoorAct:
		return s.handleCompact(ctx, sess, rawArgs, false)
	default:
		return s.handleUpstreamTool(ctx, sess, entryID, name, rawArgs)
	}
}

func (s *Server) handleUpstreamTool(
	ctx context.Context,
	sess *session.Session,
	entryID string,
	exposedName string,
	rawArgs json.RawMessage,
) ToolCallResult {
	if s.getSessionMux == nil {
		return toolErr(fmt.Sprintf("tool desconhecida: %s", exposedName))
	}
	mux := s.getSessionMux(sess.ID)
	if mux == nil {
		return toolErr(fmt.Sprintf("tool desconhecida: %s", exposedName))
	}

	resolved, drift, err := mux.LookupTool(exposedName)
	tool := ipc.ToolName(exposedName)
	if err != nil {
		sess.IncRejected()
		s.notifySession(sess)
		entry := ipc.StreamEntryPayload{
			ID:        entryID,
			SessionID: sess.ID,
			Kind:      "tool",
			Status:    "denied",
			Tool:      &tool,
			Summary:   fmt.Sprintf("chamada bloqueada em %s", exposedName),
			Stderr:    err.Error(),
		}
		if drift != nil {
			entry.Kind = "security_alert"
			entry.UpstreamAlias = drift.UpstreamAlias
			entry.UpstreamTool = drift.ToolName
			entry.Diff = drift.Diff
		}
		s.emitEntry(entry)
		return toolErr(err.Error())
	}

	if err := upstream.ValidateCallArgsSize(rawArgs, upstream.MaxCallPayloadBytes); err != nil {
		sess.IncRejected()
		s.notifySession(sess)
		s.emitEntry(ipc.StreamEntryPayload{
			ID:                entryID,
			SessionID:         sess.ID,
			Kind:              "tool",
			Status:            "denied",
			Tool:              &tool,
			Summary:           fmt.Sprintf("%s (%s)", resolved.ExposedName, resolved.UpstreamAlias),
			Stderr:            err.Error(),
			UpstreamAlias:     resolved.UpstreamAlias,
			UpstreamTransport: string(resolved.Transport),
			UpstreamTool:      resolved.OriginalName,
		})
		return toolErr(err.Error())
	}

	argsPreview := formatArgsPreview(rawArgs, 8192)
	summary := fmt.Sprintf("%s (%s)", resolved.ExposedName, resolved.UpstreamAlias)

	if resolved.RequireApproval {
		outcome := s.approvals.Request(ctx, ipc.ApprovalRequestPayload{
			SessionID:         sess.ID,
			Tool:              tool,
			Summary:           summary,
			UpstreamAlias:     resolved.UpstreamAlias,
			UpstreamTransport: string(resolved.Transport),
			UpstreamTool:      resolved.OriginalName,
			Arguments:         argsPreview,
			Irreversible:      true,
		})
		if ctx.Err() != nil {
			// DD-15: aprovação após o deadline não executa.
			sess.IncRejected()
			s.notifySession(sess)
			return toolErr("aprovação após o deadline da chamada; nada foi executado")
		}
		if outcome.Resolution != ipc.ResolutionAllowOnce {
			sess.IncRejected()
			s.notifySession(sess)
			s.emitEntry(ipc.StreamEntryPayload{
				ID:                entryID,
				SessionID:         sess.ID,
				Kind:              "tool",
				Status:            "denied",
				Tool:              &tool,
				Summary:           summary,
				Stderr:            fmt.Sprintf("aprovação: %s", outcome.Resolution),
				UpstreamAlias:     resolved.UpstreamAlias,
				UpstreamTransport: string(resolved.Transport),
				UpstreamTool:      resolved.OriginalName,
			})
			return toolErr("chamada MCP negada pelo dono ou expirada")
		}
	}

	s.emitEntry(ipc.StreamEntryPayload{
		ID:                entryID,
		SessionID:         sess.ID,
		Kind:              "tool",
		Status:            "running",
		Tool:              &tool,
		Summary:           summary,
		Stdout:            argsPreview,
		UpstreamAlias:     resolved.UpstreamAlias,
		UpstreamTransport: string(resolved.Transport),
		UpstreamTool:      resolved.OriginalName,
		Reversible:        false,
	})

	execCtx, cancel := context.WithCancel(ctx)
	sess.TrackExec(entryID, cancel)
	s.notifySession(sess)
	defer func() {
		cancel()
		sess.UntrackExec(entryID)
		s.notifySession(sess)
	}()

	start := time.Now()
	res, _, callErr := mux.CallTool(execCtx, resolved.ExposedName, rawArgs)
	dur := time.Since(start).Milliseconds()

	if callErr != nil {
		errText, _ := dlp.Redact(callErr.Error())
		s.emitEntry(ipc.StreamEntryPayload{
			ID:                entryID,
			SessionID:         sess.ID,
			Kind:              "tool",
			Status:            "error",
			Tool:              &tool,
			Summary:           summary,
			Stderr:            errText,
			DurationMS:        &dur,
			UpstreamAlias:     resolved.UpstreamAlias,
			UpstreamTransport: string(resolved.Transport),
			UpstreamTool:      resolved.OriginalName,
			Reversible:        false,
		})
		return toolErr(errText)
	}

	status := "ok"
	if res.IsError {
		status = "error"
	}
	content := make([]ToolContent, 0, len(res.Content))
	var reports []dlp.Report
	for _, c := range res.Content {
		txt, rep := dlp.Redact(c.Text)
		if rep.Total > 0 {
			reports = append(reports, rep)
		}
		content = append(content, ToolContent{
			Type:     c.Type,
			Text:     txt,
			MimeType: c.MimeType,
			Data:     c.Data,
		})
	}
	previewRaw := upstream.ResultPreviewText(res, 8192)
	preview, repPrev := dlp.Redact(previewRaw)
	mergedRep := dlp.Merge(append(reports, repPrev)...)
	entrySummary := summary
	if dlpNote := mergedRep.Summary(); dlpNote != "" {
		entrySummary = fmt.Sprintf("%s · [%s]", summary, dlpNote)
	}
	s.emitEntry(ipc.StreamEntryPayload{
		ID:                entryID,
		SessionID:         sess.ID,
		Kind:              "tool",
		Status:            status,
		Tool:              &tool,
		Summary:           entrySummary,
		Stdout:            preview,
		DurationMS:        &dur,
		Truncated:         res.Truncated,
		UpstreamAlias:     resolved.UpstreamAlias,
		UpstreamTransport: string(resolved.Transport),
		UpstreamTool:      resolved.OriginalName,
		Reversible:        false,
	})

	return ToolCallResult{
		Content: content,
		IsError: res.IsError,
	}
}

func formatArgsPreview(raw json.RawMessage, maxBytes int) string {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return "{}"
	}
	var parsed any
	if err := json.Unmarshal([]byte(trimmed), &parsed); err == nil {
		if pretty, err := json.MarshalIndent(parsed, "", "  "); err == nil {
			trimmed = string(pretty)
		}
	}
	if len(trimmed) > maxBytes {
		return trimmed[:maxBytes] + "\n…"
	}
	return trimmed
}

func (s *Server) handleFSList(ctx context.Context, sess *session.Session, entryID string, rawArgs json.RawMessage) ToolCallResult {
	var args struct {
		Path          string `json:"path"`
		Depth         int    `json:"depth"`
		IncludeHidden bool   `json:"include_hidden"`
	}
	if len(rawArgs) > 0 && json.Unmarshal(rawArgs, &args) != nil {
		return toolErr("argumentos inválidos para fs_list")
	}

	target, err := policy.ResolvePath(sess.WorkspaceRoot, args.Path)
	if err != nil {
		return toolErr(err.Error())
	}

	tool := ipc.ToolFSList
	summary := fmt.Sprintf("fs_list %s", target)
	if !s.authorize(ctx, sess, entryID, tool, target, "", "", summary, "") {
		return toolErr("operação negada pela política ou pelo dono")
	}

	start := time.Now()
	res, err := executor.FSList(target, args.Depth, args.IncludeHidden)
	dur := time.Since(start).Milliseconds()
	if err != nil {
		s.emitEntry(ipc.StreamEntryPayload{
			ID: entryID, SessionID: sess.ID, Kind: "tool", Status: "error",
			Tool: &tool, Summary: summary, Path: target, Stderr: err.Error(), DurationMS: &dur,
		})
		return toolErr(err.Error())
	}

	s.emitEntry(ipc.StreamEntryPayload{
		ID: entryID, SessionID: sess.ID, Kind: "tool", Status: "ok",
		Tool: &tool, Summary: fmt.Sprintf("%s (%d itens)", summary, len(res.Entries)),
		Path: target, DurationMS: &dur, Truncated: res.Truncated,
	})
	return toolJSON(res)
}

func (s *Server) handleFSRead(ctx context.Context, sess *session.Session, entryID string, rawArgs json.RawMessage) ToolCallResult {
	var args struct {
		Path      string `json:"path"`
		StartLine int    `json:"start_line"`
		MaxLines  int    `json:"max_lines"`
		Files     []struct {
			Path      string `json:"path"`
			StartLine int    `json:"start_line"`
			MaxLines  int    `json:"max_lines"`
		} `json:"files"`
	}
	if err := json.Unmarshal(rawArgs, &args); err != nil {
		return toolErr("argumentos inválidos em fs_read: esperado " + actionSignatures["fs_read"])
	}
	if len(args.Files) > 0 {
		if len(args.Files) > 10 {
			return toolErr("fs_read em lote aceita no máximo 10 arquivos")
		}
		results := make([]any, 0, len(args.Files))
		for i, f := range args.Files {
			sub, _ := json.Marshal(map[string]any{"path": f.Path, "start_line": f.StartLine, "max_lines": f.MaxLines})
			r := s.handleFSRead(ctx, sess, fmt.Sprintf("%s#%d", entryID, i), sub)
			text := ""
			if len(r.Content) > 0 {
				text = r.Content[0].Text
			}
			var parsed any
			if json.Unmarshal([]byte(text), &parsed) != nil {
				parsed = map[string]any{"error": text}
			}
			results = append(results, parsed)
		}
		return toolJSON(map[string]any{"files": results})
	}
	if strings.TrimSpace(args.Path) == "" {
		return toolErr("path é obrigatório em fs_read: esperado " + actionSignatures["fs_read"])
	}

	target, err := policy.ResolvePath(sess.WorkspaceRoot, args.Path)
	if err != nil {
		return toolErr(err.Error())
	}

	tool := ipc.ToolFSRead
	summary := fmt.Sprintf("fs_read %s", target)
	if !s.authorize(ctx, sess, entryID, tool, target, "", "", summary, "") {
		return toolErr("operação negada pela política ou pelo dono")
	}

	start := time.Now()
	res, err := executor.FSRead(target, args.StartLine, args.MaxLines)
	dur := time.Since(start).Milliseconds()
	if err != nil {
		s.emitEntry(ipc.StreamEntryPayload{
			ID: entryID, SessionID: sess.ID, Kind: "tool", Status: "error",
			Tool: &tool, Summary: summary, Path: target, Stderr: err.Error(), DurationMS: &dur,
		})
		return toolErr(err.Error())
	}

	contentRedacted, dlpRep := dlp.Redact(res.Content)
	entrySummary := fmt.Sprintf("%s (L%d-%d/%d)", summary, res.StartLine, res.EndLine, res.TotalLines)
	if dlpNote := dlpRep.Summary(); dlpNote != "" {
		entrySummary = fmt.Sprintf("%s · [%s]", entrySummary, dlpNote)
	}
	s.emitEntry(ipc.StreamEntryPayload{
		ID: entryID, SessionID: sess.ID, Kind: "tool", Status: "ok",
		Tool: &tool, Summary: entrySummary,
		Path: target, DurationMS: &dur, Truncated: res.Truncated,
	})
	payload := map[string]any{
		"path":        target,
		"start_line":  res.StartLine,
		"end_line":    res.EndLine,
		"total_lines": res.TotalLines,
		"truncated":   res.Truncated,
		"content":     contentRedacted,
	}
	if dlpRep.Total > 0 {
		payload["dlp_redacted"] = dlpRep.Total
	}
	return toolJSON(payload)
}

func (s *Server) handleFSSearch(ctx context.Context, sess *session.Session, entryID string, rawArgs json.RawMessage) ToolCallResult {
	var args struct {
		Query         string `json:"query"`
		Path          string `json:"path"`
		Regex         bool   `json:"regex"`
		CaseSensitive bool   `json:"case_sensitive"`
		MaxResults    int    `json:"max_results"`
		FileGlob      string `json:"file_glob"`
		ContextLines  int    `json:"context_lines"`
		FilesOnly     bool   `json:"files_only"`
	}
	if err := json.Unmarshal(rawArgs, &args); err != nil || strings.TrimSpace(args.Query) == "" {
		return toolErr("query é obrigatório em fs_search")
	}

	target, err := policy.ResolvePath(sess.WorkspaceRoot, args.Path)
	if err != nil {
		return toolErr(err.Error())
	}

	tool := ipc.ToolFSSearch
	summary := fmt.Sprintf("fs_search %q em %s", args.Query, target)
	if !s.authorize(ctx, sess, entryID, tool, target, "", "", summary, "") {
		return toolErr("operação negada pela política ou pelo dono")
	}

	_, _, protectedLocked := sess.PolicySnapshot()
	start := time.Now()
	res, err := executor.FSSearch(executor.SearchOptions{
		Root:          target,
		Query:         args.Query,
		Regex:         args.Regex,
		CaseSensitive: args.CaseSensitive,
		MaxResults:    args.MaxResults,
		FileGlob:      args.FileGlob,
		ContextLines:  args.ContextLines,
		FilesOnly:     args.FilesOnly,
		SkipPath: func(p string) bool {
			if policy.IsDeskDoorConfigPath(p, s.configDir, s.tsnetDir) {
				return true
			}
			if protectedLocked && policy.IsProtectedWithConfig(p, s.configDir, s.tsnetDir) {
				return true
			}
			return false
		},
	})
	dur := time.Since(start).Milliseconds()
	if err != nil {
		s.emitEntry(ipc.StreamEntryPayload{
			ID: entryID, SessionID: sess.ID, Kind: "tool", Status: "error",
			Tool: &tool, Summary: summary, Path: target, Stderr: err.Error(), DurationMS: &dur,
		})
		return toolErr(err.Error())
	}

	var reports []dlp.Report
	for i := range res.Matches {
		red, rep := dlp.Redact(res.Matches[i].Text)
		res.Matches[i].Text = red
		for j := range res.Matches[i].Context {
			res.Matches[i].Context[j], _ = dlp.Redact(res.Matches[i].Context[j])
		}
		if rep.Total > 0 {
			reports = append(reports, rep)
		}
	}
	dlpRep := dlp.Merge(reports...)
	entrySummary := fmt.Sprintf("%s (%d resultado(s))", summary, len(res.Matches))
	if dlpNote := dlpRep.Summary(); dlpNote != "" {
		entrySummary = fmt.Sprintf("%s · [%s]", entrySummary, dlpNote)
	}
	s.emitEntry(ipc.StreamEntryPayload{
		ID: entryID, SessionID: sess.ID, Kind: "tool", Status: "ok",
		Tool: &tool, Summary: entrySummary, Path: target, DurationMS: &dur, Truncated: res.Truncated,
	})
	payload := map[string]any{
		"matches":       res.Matches,
		"files":         res.Files,
		"files_scanned": res.FilesScanned,
		"truncated":     res.Truncated,
	}
	if dlpRep.Total > 0 {
		payload["dlp_redacted"] = dlpRep.Total
	}
	return toolJSON(payload)
}

func (s *Server) handleGitRead(ctx context.Context, sess *session.Session, entryID string, rawArgs json.RawMessage) ToolCallResult {
	var args struct {
		Op     string `json:"op"`
		Path   string `json:"path"`
		Staged bool   `json:"staged"`
		Limit  int    `json:"limit"`
	}
	if err := json.Unmarshal(rawArgs, &args); err != nil || strings.TrimSpace(args.Op) == "" {
		return toolErr("op é obrigatório em git_read (status, diff, log, branch)")
	}

	target := sess.WorkspaceRoot
	tool := ipc.ToolGitRead
	summary := fmt.Sprintf("git_read %s", args.Op)
	if !s.authorize(ctx, sess, entryID, tool, target, target, "", summary, "") {
		return toolErr("operação negada pela política ou pelo dono")
	}

	res, err := executor.GitRead(ctx, executor.GitReadOptions{
		Dir:    target,
		Op:     args.Op,
		Path:   args.Path,
		Staged: args.Staged,
		Limit:  args.Limit,
	})
	if err != nil {
		s.emitEntry(ipc.StreamEntryPayload{
			ID: entryID, SessionID: sess.ID, Kind: "tool", Status: "error",
			Tool: &tool, Summary: summary, Path: target, Stderr: err.Error(),
		})
		return toolErr(err.Error())
	}

	stdoutRed, repOut := dlp.Redact(res.Stdout)
	stderrRed, repErr := dlp.Redact(res.Stderr)
	dlpRep := dlp.Merge(repOut, repErr)
	status := "ok"
	if res.ExitCode != 0 {
		status = "error"
	}
	exitCode := res.ExitCode
	dur := res.DurationMS
	entrySummary := summary
	if dlpNote := dlpRep.Summary(); dlpNote != "" {
		entrySummary = fmt.Sprintf("%s · [%s]", summary, dlpNote)
	}
	s.emitEntry(ipc.StreamEntryPayload{
		ID: entryID, SessionID: sess.ID, Kind: "tool", Status: status,
		Tool: &tool, Summary: entrySummary, Path: target,
		Stdout: stdoutRed, Stderr: stderrRed, ExitCode: &exitCode, DurationMS: &dur, Truncated: res.Truncated,
	})
	payload := map[string]any{
		"op":          args.Op,
		"stdout":      stdoutRed,
		"stderr":      stderrRed,
		"exit_code":   res.ExitCode,
		"duration_ms": res.DurationMS,
		"truncated":   res.Truncated,
	}
	if dlpRep.Total > 0 {
		payload["dlp_redacted"] = dlpRep.Total
	}
	return toolJSON(payload)
}

func (s *Server) handleTestRun(ctx context.Context, sess *session.Session, entryID string, rawArgs json.RawMessage) ToolCallResult {
	var args struct {
		Runner     string `json:"runner"`
		CWD        string `json:"cwd"`
		Target     string `json:"target"`
		Filter     string `json:"filter"`
		Verbose    bool   `json:"verbose"`
		TimeoutSec int    `json:"timeout_sec"`
	}
	if err := json.Unmarshal(rawArgs, &args); err != nil || strings.TrimSpace(args.Runner) == "" {
		return toolErr("runner é obrigatório em test_run (go, cargo, npm, pytest)")
	}

	cwd, err := policy.ResolvePath(sess.WorkspaceRoot, args.CWD)
	if err != nil {
		return toolErr(err.Error())
	}

	tool := ipc.ToolTestRun
	summary := fmt.Sprintf("test_run %s %s", args.Runner, strings.TrimSpace(args.Target))
	if !s.authorize(ctx, sess, entryID, tool, cwd, cwd, "", summary, "") {
		return toolErr("execução de testes negada pela política ou pelo dono")
	}

	s.emitEntry(ipc.StreamEntryPayload{
		ID: entryID, SessionID: sess.ID, Kind: "tool", Status: "running",
		Tool: &tool, Summary: summary, CWD: cwd,
	})

	execCtx, cancel := context.WithCancel(ctx)
	sess.TrackExec(entryID, cancel)
	s.notifySession(sess)
	defer func() {
		cancel()
		sess.UntrackExec(entryID)
		s.notifySession(sess)
	}()

	res, err := executor.TestRun(execCtx, executor.TestRunOptions{
		Dir:        cwd,
		Runner:     args.Runner,
		Target:     args.Target,
		Filter:     args.Filter,
		Verbose:    args.Verbose,
		TimeoutSec: args.TimeoutSec,
	})
	if err != nil {
		s.emitEntry(ipc.StreamEntryPayload{
			ID: entryID, SessionID: sess.ID, Kind: "tool", Status: "error",
			Tool: &tool, Summary: summary, CWD: cwd, Stderr: err.Error(),
		})
		return toolErr(err.Error())
	}

	stdoutRed, repOut := dlp.Redact(res.Stdout)
	stderrRed, repErr := dlp.Redact(res.Stderr)
	dlpRep := dlp.Merge(repOut, repErr)
	status := "ok"
	if res.ExitCode != 0 || res.TimedOut {
		status = "error"
	}
	exitCode := res.ExitCode
	dur := res.DurationMS
	entrySummary := summary
	if dlpNote := dlpRep.Summary(); dlpNote != "" {
		entrySummary = fmt.Sprintf("%s · [%s]", summary, dlpNote)
	}
	s.emitEntry(ipc.StreamEntryPayload{
		ID: entryID, SessionID: sess.ID, Kind: "tool", Status: status,
		Tool: &tool, Summary: entrySummary, CWD: cwd,
		Stdout: stdoutRed, Stderr: stderrRed, ExitCode: &exitCode, DurationMS: &dur, Truncated: res.Truncated,
	})
	payload := map[string]any{
		"runner":      args.Runner,
		"command":     res.Command,
		"stdout":      stdoutRed,
		"stderr":      stderrRed,
		"exit_code":   res.ExitCode,
		"duration_ms": res.DurationMS,
		"truncated":   res.Truncated,
		"timed_out":   res.TimedOut,
	}
	if dlpRep.Total > 0 {
		payload["dlp_redacted"] = dlpRep.Total
	}
	return toolJSON(payload)
}

func boardScope(sess *session.Session) string {
	v := sess.View("")
	if v.OriginalWorkspaceRoot != "" {
		return v.OriginalWorkspaceRoot
	}
	return v.WorkspaceRoot
}

func (s *Server) handleBlackboardRead(ctx context.Context, sess *session.Session, entryID string, rawArgs json.RawMessage) ToolCallResult {
	var args struct {
		Key    string `json:"key"`
		Prefix string `json:"prefix"`
	}
	if len(rawArgs) > 0 && json.Unmarshal(rawArgs, &args) != nil {
		return toolErr("argumentos inválidos em blackboard_read")
	}

	scope := boardScope(sess)
	tool := ipc.ToolBlackboardRead
	summary := "blackboard_read"
	if !s.authorize(ctx, sess, entryID, tool, sess.WorkspaceRoot, "", "", summary, "") {
		return toolErr("leitura do blackboard negada pela política")
	}

	if k := strings.TrimSpace(args.Key); k != "" {
		entry, ok := s.board.Get(scope, k)
		if !ok {
			return toolJSON(map[string]any{"found": false, "key": k})
		}
		return toolJSON(map[string]any{"found": true, "entry": entry})
	}
	entries := s.board.List(scope, strings.TrimSpace(args.Prefix))
	return toolJSON(map[string]any{"count": len(entries), "entries": entries})
}

func (s *Server) handleBlackboardWrite(ctx context.Context, sess *session.Session, entryID string, rawArgs json.RawMessage) ToolCallResult {
	var args struct {
		Op     string   `json:"op"`
		Key    string   `json:"key"`
		Value  string   `json:"value"`
		Author string   `json:"author"`
		Tags   []string `json:"tags"`
	}
	if err := json.Unmarshal(rawArgs, &args); err != nil || strings.TrimSpace(args.Op) == "" || strings.TrimSpace(args.Key) == "" {
		return toolErr("op e key são obrigatórios em blackboard_write")
	}

	scope := boardScope(sess)
	tool := ipc.ToolBlackboardWrite
	summary := fmt.Sprintf("blackboard_write %s %s", args.Op, args.Key)
	if !s.authorize(ctx, sess, entryID, tool, sess.WorkspaceRoot, "", "", summary, "") {
		return toolErr("escrita no blackboard negada pela política")
	}

	switch args.Op {
	case "set":
		valRed, dlpRep := dlp.Redact(args.Value)
		entry, err := s.board.Set(scope, strings.TrimSpace(args.Key), valRed, args.Author, args.Tags)
		if err != nil {
			return toolErr(err.Error())
		}
		entrySummary := summary
		if dlpNote := dlpRep.Summary(); dlpNote != "" {
			entrySummary = fmt.Sprintf("%s · [%s]", summary, dlpNote)
		}
		s.emitEntry(ipc.StreamEntryPayload{
			ID: entryID, SessionID: sess.ID, Kind: "tool", Status: "ok",
			Tool: &tool, Summary: entrySummary, Path: scope,
		})
		out := map[string]any{"ok": true, "entry": entry}
		if dlpRep.Total > 0 {
			out["dlp_redacted"] = dlpRep.Total
		}
		return toolJSON(out)

	case "delete":
		deleted := s.board.Delete(scope, strings.TrimSpace(args.Key))
		s.emitEntry(ipc.StreamEntryPayload{
			ID: entryID, SessionID: sess.ID, Kind: "tool", Status: "ok",
			Tool: &tool, Summary: summary, Path: scope,
		})
		return toolJSON(map[string]any{"ok": true, "deleted": deleted, "key": args.Key})

	default:
		return toolErr("op inválido em blackboard_write (use: set, delete)")
	}
}

func (s *Server) handleSessionHandoff(ctx context.Context, sess *session.Session, entryID string, rawArgs json.RawMessage) ToolCallResult {
	var args struct {
		Op        string   `json:"op"`
		Summary   string   `json:"summary"`
		NextSteps []string `json:"next_steps"`
		Author    string   `json:"author"`
	}
	if err := json.Unmarshal(rawArgs, &args); err != nil || strings.TrimSpace(args.Op) == "" {
		return toolErr("op é obrigatório em session_handoff (export, read)")
	}

	scope := boardScope(sess)
	switch args.Op {
	case "read":
		if !s.authorize(ctx, sess, entryID, ipc.ToolBlackboardRead, sess.WorkspaceRoot, "", "", "session_handoff read", "") {
			return toolErr("leitura de handoff negada pela política")
		}
		note, ok := s.board.GetHandoff(scope)
		if !ok {
			return toolJSON(map[string]any{"found": false})
		}
		return toolJSON(map[string]any{"found": true, "handoff": note})

	case "export":
		tool := ipc.ToolSessionHandoff
		if !s.authorize(ctx, sess, entryID, tool, sess.WorkspaceRoot, "", "", "session_handoff export", "") {
			return toolErr("exportação de handoff negada pela política")
		}
		if strings.TrimSpace(args.Summary) == "" {
			return toolErr("summary é obrigatório em session_handoff op=export")
		}
		sumRed, repSum := dlp.Redact(args.Summary)
		stepsRed := make([]string, 0, len(args.NextSteps))
		var reports []dlp.Report
		if repSum.Total > 0 {
			reports = append(reports, repSum)
		}
		for _, st := range args.NextSteps {
			r, rep := dlp.Redact(st)
			if rep.Total > 0 {
				reports = append(reports, rep)
			}
			stepsRed = append(stepsRed, r)
		}
		dlpRep := dlp.Merge(reports...)
		v := sess.View("")
		saved := s.board.SaveHandoff(scope, blackboard.HandoffNote{
			SessionID:     v.ID,
			Label:         v.Label,
			Workspace:     scope,
			FreedomLevel:  string(v.FreedomLevel),
			GitStaging:    v.GitStaging,
			StagingBranch: v.StagingBranch,
			Summary:       sumRed,
			NextSteps:     stepsRed,
			Author:        strings.TrimSpace(args.Author),
		})
		entrySummary := fmt.Sprintf("session_handoff export (%d notas no blackboard)", len(saved.Blackboard))
		if dlpNote := dlpRep.Summary(); dlpNote != "" {
			entrySummary = fmt.Sprintf("%s · [%s]", entrySummary, dlpNote)
		}
		s.emitEntry(ipc.StreamEntryPayload{
			ID: entryID, SessionID: sess.ID, Kind: "tool", Status: "ok",
			Tool: &tool, Summary: entrySummary, Path: scope,
		})
		out := map[string]any{"ok": true, "handoff": saved}
		if dlpRep.Total > 0 {
			out["dlp_redacted"] = dlpRep.Total
		}
		return toolJSON(out)

	default:
		return toolErr("op inválido em session_handoff (use: export, read)")
	}
}

func (s *Server) handleFSWrite(ctx context.Context, sess *session.Session, entryID string, rawArgs json.RawMessage) ToolCallResult {
	var args struct {
		Path    string `json:"path"`
		Content string `json:"content"`
		Mode    string `json:"mode"`
		OldText string `json:"old_text"`
	}
	if err := json.Unmarshal(rawArgs, &args); err != nil || strings.TrimSpace(args.Path) == "" {
		return toolErr("path e content são obrigatórios em fs_write")
	}

	target, err := policy.ResolvePath(sess.WorkspaceRoot, args.Path)
	if err != nil {
		return toolErr(err.Error())
	}

	if eval := policy.Evaluate(policy.EvalRequest{Session: sess, Tool: ipc.ToolFSWrite, Path: target, ConfigDir: s.configDir, TsnetDir: s.tsnetDir}); eval.Action == policy.ActionDeny {
		sess.IncRejected()
		s.notifySession(sess)
		return toolErr("escrita negada pela política: " + eval.Reason)
	}
	plan, err := executor.PrepareWrite(target, args.Mode, args.Content, args.OldText)
	if err != nil {
		return toolErr(err.Error())
	}

	tool := ipc.ToolFSWrite
	summary := fmt.Sprintf("fs_write %s", target)
	if !s.authorize(ctx, sess, entryID, tool, target, "", "", summary, plan.Diff) {
		return toolErr("escrita negada pela política ou pelo dono")
	}

	start := time.Now()
	reversible, err := executor.ApplyWrite(sess, entryID, plan)
	dur := time.Since(start).Milliseconds()
	diffRedacted, _ := dlp.Redact(plan.Diff)
	if err != nil {
		errText, _ := dlp.Redact(err.Error())
		s.emitEntry(ipc.StreamEntryPayload{
			ID: entryID, SessionID: sess.ID, Kind: "tool", Status: "error",
			Tool: &tool, Summary: summary, Path: target, Diff: diffRedacted, Stderr: errText, DurationMS: &dur,
		})
		return toolErr(errText)
	}

	s.emitEntry(ipc.StreamEntryPayload{
		ID: entryID, SessionID: sess.ID, Kind: "tool", Status: "ok",
		Tool: &tool, Summary: summary, Path: target, Diff: diffRedacted,
		DurationMS: &dur, Reversible: reversible,
	})
	return toolJSON(map[string]any{
		"ok":         true,
		"path":       target,
		"bytes":      len(plan.NextBytes),
		"reversible": reversible,
	})
}

func (s *Server) handleShellExec(ctx context.Context, sess *session.Session, entryID string, rawArgs json.RawMessage) ToolCallResult {
	var args struct {
		Command    string `json:"command"`
		CWD        string `json:"cwd"`
		TimeoutSec int    `json:"timeout_sec"`
		AsAdmin    bool   `json:"as_admin"`
	}
	if err := json.Unmarshal(rawArgs, &args); err != nil || strings.TrimSpace(args.Command) == "" {
		return toolErr("command é obrigatório em shell_exec")
	}

	cwd, err := policy.ResolvePath(sess.WorkspaceRoot, args.CWD)
	if err != nil {
		return toolErr(err.Error())
	}

	trimmedCmd := strings.TrimSpace(args.Command)
	wantsSudo := runtime.GOOS == "linux" && strings.HasPrefix(trimmedCmd, "sudo ")
	runAsAdmin := args.AsAdmin || (wantsSudo && sess.IsAdminMode())

	if args.AsAdmin && !sess.IsAdminMode() {
		return toolErr("as_admin=true bloqueado: ative o Modo Admin nesta sessão no painel")
	}

	execCommand := args.Command
	if runAsAdmin && runtime.GOOS == "linux" && strings.HasPrefix(trimmedCmd, "sudo ") {
		// Remove o prefixo 'sudo ' para não duplicar o sudo gerenciado pelo DeskDoor.
		execCommand = strings.TrimSpace(strings.TrimPrefix(trimmedCmd, "sudo "))
	}

	tool := ipc.ToolShellExec
	summary := args.Command
	if runAsAdmin && !strings.HasPrefix(trimmedCmd, "sudo ") {
		summary = "[admin] " + args.Command
	}

	if !s.authorize(ctx, sess, entryID, tool, cwd, cwd, args.Command, summary, "") {
		return toolErr("execução negada pela política ou pelo dono")
	}

	s.emitEntry(ipc.StreamEntryPayload{
		ID: entryID, SessionID: sess.ID, Kind: "tool", Status: "running",
		Tool: &tool, Summary: summary, CWD: cwd, Command: args.Command,
	})

	execCtx, cancel := context.WithCancel(ctx)
	sess.TrackExec(entryID, cancel)
	s.notifySession(sess)
	defer func() {
		cancel()
		sess.UntrackExec(entryID)
		s.notifySession(sess)
	}()

	timeout := time.Duration(args.TimeoutSec) * time.Second
	res, err := executor.RunShellElevated(execCtx, execCommand, cwd, timeout, runAsAdmin, s.admin)
	if err != nil {
		errText, _ := dlp.Redact(err.Error())
		s.emitEntry(ipc.StreamEntryPayload{
			ID: entryID, SessionID: sess.ID, Kind: "tool", Status: "error",
			Tool: &tool, Summary: summary, CWD: cwd, Command: args.Command,
			Stderr: errText, DurationMS: &res.DurationMS,
		})
		return toolErr(errText)
	}

	stdoutRedacted, repOut := dlp.Redact(res.Stdout)
	stderrRedacted, repErr := dlp.Redact(res.Stderr)
	dlpRep := dlp.Merge(repOut, repErr)

	status := "ok"
	if res.ExitCode != 0 || res.TimedOut || res.Cancelled {
		status = "error"
	}
	exitCode := res.ExitCode
	dur := res.DurationMS
	entrySummary := summary
	if dlpNote := dlpRep.Summary(); dlpNote != "" {
		entrySummary = fmt.Sprintf("%s · [%s]", summary, dlpNote)
	}

	s.emitEntry(ipc.StreamEntryPayload{
		ID: entryID, SessionID: sess.ID, Kind: "tool", Status: status,
		Tool: &tool, Summary: entrySummary, CWD: cwd, Command: args.Command,
		Stdout: stdoutRedacted, Stderr: stderrRedacted, ExitCode: &exitCode,
		DurationMS: &dur, Truncated: res.Truncated, Reversible: false,
	})

	payload := map[string]any{
		"stdout":      stdoutRedacted,
		"stderr":      stderrRedacted,
		"exit_code":   res.ExitCode,
		"duration_ms": res.DurationMS,
		"truncated":   res.Truncated,
		"timed_out":   res.TimedOut,
		"cancelled":   res.Cancelled,
	}
	if dlpRep.Total > 0 {
		payload["dlp_redacted"] = dlpRep.Total
	}
	return toolJSON(payload)
}

func (s *Server) authorize(
	ctx context.Context,
	sess *session.Session,
	entryID string,
	tool ipc.ToolName,
	targetPath, cwd, command, summary, diff string,
) bool {
	return s.authorizeCustomBin(ctx, sess, entryID, tool, targetPath, cwd, command, summary, diff, false)
}

// authorizeCustomBin é authorize com o marcador de check_run bin+args
// livres, que a policy trata como execução arbitrária (DD-01).
func (s *Server) authorizeCustomBin(
	ctx context.Context,
	sess *session.Session,
	entryID string,
	tool ipc.ToolName,
	targetPath, cwd, command, summary, diff string,
	customBin bool,
) bool {
	if ctx.Err() != nil {
		// Chamada já venceu (ex.: deadline do relay, DD-15):
		// nada executa, nem pelo caminho automático.
		return false
	}
	eval := policy.Evaluate(policy.EvalRequest{
		Session:   sess,
		Tool:      tool,
		Path:      targetPath,
		Command:   command,
		CustomBin: customBin,
		ConfigDir: s.configDir,
		TsnetDir:  s.tsnetDir,
	})

	switch eval.Action {
	case policy.ActionAllow:
		return true

	case policy.ActionDeny:
		sess.IncRejected()
		s.notifySession(sess)
		s.emitEntry(ipc.StreamEntryPayload{
			ID: entryID, SessionID: sess.ID, Kind: "tool", Status: "denied",
			Tool: &tool, Summary: summary, CWD: cwd, Command: command, Path: targetPath,
			Stderr: eval.Reason,
		})
		return false

	case policy.ActionApprove:
		outcome := s.approvals.Request(ctx, ipc.ApprovalRequestPayload{
			SessionID:        sess.ID,
			Tool:             tool,
			Summary:          summary,
			CWD:              cwd,
			Command:          command,
			Path:             targetPath,
			Diff:             diff,
			OutsideWorkspace: eval.OutsideWorkspace,
			SuggestedPattern: eval.SuggestedPattern,
		})

		if ctx.Err() != nil {
			// Aprovação chegou depois do deadline da chamada
			// (DD-15): o cliente já viu timeout; executar agora
			// duplicaria o efeito. Sem efeito, nem pattern salvo.
			sess.IncRejected()
			s.notifySession(sess)
			s.emitEntry(ipc.StreamEntryPayload{
				ID: entryID, SessionID: sess.ID, Kind: "tool", Status: "denied",
				Tool: &tool, Summary: summary, CWD: cwd, Command: command, Path: targetPath,
				Stderr: "aprovação após o deadline da chamada; nada foi executado",
			})
			return false
		}
		switch outcome.Resolution {
		case ipc.ResolutionAllowOnce:
			return true
		case ipc.ResolutionAllowPattern:
			pat := strings.TrimSpace(outcome.Pattern)
			if pat == "" {
				pat = eval.SuggestedPattern
			}
			if pat != "" && tool == ipc.ToolShellExec {
				sess.AddAllowPattern(pat)
				s.notifySession(sess)
			}
			return true
		default:
			sess.IncRejected()
			s.notifySession(sess)
			s.emitEntry(ipc.StreamEntryPayload{
				ID: entryID, SessionID: sess.ID, Kind: "tool", Status: "denied",
				Tool: &tool, Summary: summary, CWD: cwd, Command: command, Path: targetPath,
				Stderr: fmt.Sprintf("aprovação: %s", outcome.Resolution),
			})
			return false
		}
	}
	return false
}

func toolJSON(v any) ToolCallResult {
	b, err := json.Marshal(v)
	if err != nil {
		return toolErr(err.Error())
	}
	return ToolCallResult{
		Content: []ToolContent{{Type: "text", Text: string(b)}},
	}
}

func toolErr(msg string) ToolCallResult {
	redacted, _ := dlp.Redact(msg)
	return ToolCallResult{
		Content: []ToolContent{{Type: "text", Text: redacted}},
		IsError: true,
	}
}

func newRandHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
