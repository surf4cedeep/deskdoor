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

	"deskdoor/core/internal/executor"
	"deskdoor/core/internal/ipc"
	"deskdoor/core/internal/policy"
	"deskdoor/core/internal/session"
)

type ToolDef struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
}

type ToolCallResult struct {
	Content []ToolContent `json:"content"`
	IsError bool          `json:"isError,omitempty"`
}

type ToolContent struct {
	Type string `json:"type"`
	Text string `json:"text"`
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
			Description: "Lê arquivo de texto por faixa de linhas (limite 128 KB por chamada).",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"path"},
				"properties": map[string]any{
					"path":       map[string]any{"type": "string"},
					"start_line": map[string]any{"type": "integer", "description": "Linha inicial 1-based (padrão: 1)"},
					"max_lines":  map[string]any{"type": "integer", "description": "Máximo de linhas (padrão: 300)"},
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
	}
}

func (s *Server) dispatchTool(ctx context.Context, sess *session.Session, name string, rawArgs json.RawMessage) ToolCallResult {
	entryID := "evt_" + newRandHex(6)
	tool := ipc.ToolName(name)

	switch tool {
	case ipc.ToolFSList:
		return s.handleFSList(ctx, sess, entryID, rawArgs)
	case ipc.ToolFSRead:
		return s.handleFSRead(ctx, sess, entryID, rawArgs)
	case ipc.ToolFSWrite:
		return s.handleFSWrite(ctx, sess, entryID, rawArgs)
	case ipc.ToolShellExec:
		return s.handleShellExec(ctx, sess, entryID, rawArgs)
	default:
		return toolErr(fmt.Sprintf("tool desconhecida: %s", name))
	}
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
	}
	if err := json.Unmarshal(rawArgs, &args); err != nil || strings.TrimSpace(args.Path) == "" {
		return toolErr("path é obrigatório em fs_read")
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

	s.emitEntry(ipc.StreamEntryPayload{
		ID: entryID, SessionID: sess.ID, Kind: "tool", Status: "ok",
		Tool: &tool, Summary: fmt.Sprintf("%s (L%d-%d/%d)", summary, res.StartLine, res.EndLine, res.TotalLines),
		Path: target, DurationMS: &dur, Truncated: res.Truncated,
	})
	return toolJSON(res)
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

	if eval := policy.Evaluate(policy.EvalRequest{Session: sess, Tool: ipc.ToolFSWrite, Path: target, TsnetDir: s.tsnetDir}); eval.Action == policy.ActionDeny {
		sess.IncRejected(); s.notifySession(sess)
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
	if err != nil {
		s.emitEntry(ipc.StreamEntryPayload{
			ID: entryID, SessionID: sess.ID, Kind: "tool", Status: "error",
			Tool: &tool, Summary: summary, Path: target, Diff: plan.Diff, Stderr: err.Error(), DurationMS: &dur,
		})
		return toolErr(err.Error())
	}

	s.emitEntry(ipc.StreamEntryPayload{
		ID: entryID, SessionID: sess.ID, Kind: "tool", Status: "ok",
		Tool: &tool, Summary: summary, Path: target, Diff: plan.Diff,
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
		s.emitEntry(ipc.StreamEntryPayload{
			ID: entryID, SessionID: sess.ID, Kind: "tool", Status: "error",
			Tool: &tool, Summary: summary, CWD: cwd, Command: args.Command,
			Stderr: err.Error(), DurationMS: &res.DurationMS,
		})
		return toolErr(err.Error())
	}

	status := "ok"
	if res.ExitCode != 0 || res.TimedOut || res.Cancelled {
		status = "error"
	}
	exitCode := res.ExitCode
	dur := res.DurationMS

	s.emitEntry(ipc.StreamEntryPayload{
		ID: entryID, SessionID: sess.ID, Kind: "tool", Status: status,
		Tool: &tool, Summary: summary, CWD: cwd, Command: args.Command,
		Stdout: res.Stdout, Stderr: res.Stderr, ExitCode: &exitCode,
		DurationMS: &dur, Truncated: res.Truncated, Reversible: false,
	})

	return toolJSON(map[string]any{
		"stdout":      res.Stdout,
		"stderr":      res.Stderr,
		"exit_code":   res.ExitCode,
		"duration_ms": res.DurationMS,
		"truncated":   res.Truncated,
		"timed_out":   res.TimedOut,
		"cancelled":   res.Cancelled,
	})
}

func (s *Server) authorize(
	ctx context.Context,
	sess *session.Session,
	entryID string,
	tool ipc.ToolName,
	targetPath, cwd, command, summary, diff string,
) bool {
	eval := policy.Evaluate(policy.EvalRequest{
		Session:  sess,
		Tool:     tool,
		Path:     targetPath,
		Command:  command,
		TsnetDir: s.tsnetDir,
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
	return ToolCallResult{
		Content: []ToolContent{{Type: "text", Text: msg}},
		IsError: true,
	}
}

func newRandHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

