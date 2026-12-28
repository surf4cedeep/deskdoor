package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"deskdoor/core/internal/dlp"
	"deskdoor/core/internal/executor"
	"deskdoor/core/internal/ipc"
	"deskdoor/core/internal/policy"
	"deskdoor/core/internal/session"
)

func (s *Server) skipProtected(sess *session.Session) func(string) bool {
	_, _, locked := sess.PolicySnapshot()
	return func(p string) bool {
		if policy.IsDeskDoorConfigPath(p, s.configDir, s.tsnetDir) {
			return true
		}
		return locked && policy.IsProtectedWithConfig(p, s.configDir, s.tsnetDir)
	}
}

func (s *Server) handleFSGlob(ctx context.Context, sess *session.Session, entryID string, rawArgs json.RawMessage) ToolCallResult {
	var args struct {
		Pattern       string `json:"pattern"`
		Path          string `json:"path"`
		MaxResults    int    `json:"max_results"`
		IncludeHidden bool   `json:"include_hidden"`
	}
	if err := json.Unmarshal(rawArgs, &args); err != nil || strings.TrimSpace(args.Pattern) == "" {
		return toolErr("pattern é obrigatório em fs_glob: esperado " + actionSignatures["fs_glob"])
	}
	target, err := policy.ResolvePath(sess.WorkspaceRoot, args.Path)
	if err != nil {
		return toolErr(err.Error())
	}
	tool := ipc.ToolFSGlob
	summary := fmt.Sprintf("fs_glob %s em %s", args.Pattern, target)
	if !s.authorize(ctx, sess, entryID, tool, target, "", "", summary, "") {
		return toolErr("operação negada pela política ou pelo dono")
	}
	res, err := executor.FSGlob(target, args.Pattern, args.MaxResults, args.IncludeHidden, s.skipProtected(sess))
	if err != nil {
		return toolErr(err.Error())
	}
	s.emitEntry(ipc.StreamEntryPayload{ID: entryID, SessionID: sess.ID, Kind: "tool", Status: "ok", Tool: &tool, Summary: fmt.Sprintf("%s (%d)", summary, len(res.Matches)), Path: target, Truncated: res.Truncated})
	return toolJSON(res)
}

func (s *Server) handleFSPatch(ctx context.Context, sess *session.Session, entryID string, rawArgs json.RawMessage) ToolCallResult {
	var args struct {
		Files []struct {
			Path  string               `json:"path"`
			Edits []executor.PatchEdit `json:"edits"`
		} `json:"files"`
	}
	if err := json.Unmarshal(rawArgs, &args); err != nil || len(args.Files) == 0 {
		return toolErr("files é obrigatório em fs_patch: esperado " + actionSignatures["fs_patch"])
	}
	files := make([]executor.PatchFile, 0, len(args.Files))
	for _, f := range args.Files {
		target, err := policy.ResolvePath(sess.WorkspaceRoot, f.Path)
		if err != nil {
			return toolErr(err.Error())
		}
		if eval := policy.Evaluate(policy.EvalRequest{Session: sess, Tool: ipc.ToolFSPatch, Path: target, ConfigDir: s.configDir, TsnetDir: s.tsnetDir}); eval.Action == policy.ActionDeny {
			sess.IncRejected()
			s.notifySession(sess)
			return toolErr("patch negado pela política: " + eval.Reason)
		}
		files = append(files, executor.PatchFile{Path: target, Edits: f.Edits})
	}
	plan, err := executor.PreparePatch(files)
	if err != nil {
		return toolErr(err.Error())
	}
	tool := ipc.ToolFSPatch
	summary := fmt.Sprintf("fs_patch %d arquivo(s)", len(files))
	// 1 aprovação p/ o lote inteiro (diff concatenado), sobre o 1º arquivo:
	// demais arquivos já passaram no Evaluate deny acima; nível é da sessão.
	if !s.authorize(ctx, sess, entryID, tool, files[0].Path, "", "", summary, plan.Diff) {
		return toolErr("patch negado pela política ou pelo dono")
	}
	// Arquivos fora do workspace em L1/L2: authorize acima só viu o 1º; checa os demais sem nova aprovação se já aprovou?
	// Segurança: se qualquer outro exige aprovação, pede também (fail-closed).
	for _, f := range files[1:] {
		if eval := policy.Evaluate(policy.EvalRequest{Session: sess, Tool: ipc.ToolFSPatch, Path: f.Path, ConfigDir: s.configDir, TsnetDir: s.tsnetDir}); eval.Action == policy.ActionApprove {
			if !s.authorize(ctx, sess, entryID, tool, f.Path, "", "", summary, plan.Diff) {
				return toolErr("patch negado pela política ou pelo dono")
			}
		}
	}
	reversible, err := executor.ApplyPatch(sess, entryID, plan)
	diffRed, _ := dlp.Redact(plan.Diff)
	if err != nil {
		s.emitEntry(ipc.StreamEntryPayload{ID: entryID, SessionID: sess.ID, Kind: "tool", Status: "error", Tool: &tool, Summary: summary, Diff: diffRed, Stderr: err.Error()})
		return toolErr(err.Error())
	}
	s.emitEntry(ipc.StreamEntryPayload{ID: entryID, SessionID: sess.ID, Kind: "tool", Status: "ok", Tool: &tool, Summary: summary, Diff: diffRed, Reversible: reversible})
	paths := make([]string, len(files))
	for i, f := range files {
		paths[i] = f.Path
	}
	return toolJSON(map[string]any{"ok": true, "files": paths, "reversible": reversible})
}

func (s *Server) handleFSManage(ctx context.Context, sess *session.Session, entryID string, rawArgs json.RawMessage) ToolCallResult {
	var args struct {
		Op        string `json:"op"`
		Path      string `json:"path"`
		Dest      string `json:"dest"`
		Overwrite bool   `json:"overwrite"`
	}
	if err := json.Unmarshal(rawArgs, &args); err != nil || args.Op == "" || strings.TrimSpace(args.Path) == "" {
		return toolErr("op e path são obrigatórios em fs_manage: esperado " + actionSignatures["fs_manage"])
	}
	target, err := policy.ResolvePath(sess.WorkspaceRoot, args.Path)
	if err != nil {
		return toolErr(err.Error())
	}
	dest := ""
	if strings.TrimSpace(args.Dest) != "" {
		dest, err = policy.ResolvePath(sess.WorkspaceRoot, args.Dest)
		if err != nil {
			return toolErr(err.Error())
		}
	}
	for _, p := range []string{target, dest} {
		if p == "" {
			continue
		}
		if eval := policy.Evaluate(policy.EvalRequest{Session: sess, Tool: ipc.ToolFSManage, Path: p, ConfigDir: s.configDir, TsnetDir: s.tsnetDir}); eval.Action == policy.ActionDeny {
			sess.IncRejected()
			s.notifySession(sess)
			return toolErr("fs_manage negado pela política: " + eval.Reason)
		}
	}
	plan, err := executor.PrepareManage(args.Op, target, dest, args.Overwrite)
	if err != nil {
		return toolErr(err.Error())
	}
	tool := ipc.ToolFSManage
	if !s.authorize(ctx, sess, entryID, tool, target, "", "", "fs_manage "+plan.Summary, plan.Summary) {
		return toolErr("fs_manage negado pela política ou pelo dono")
	}
	if dest != "" {
		if eval := policy.Evaluate(policy.EvalRequest{Session: sess, Tool: ipc.ToolFSManage, Path: dest, ConfigDir: s.configDir, TsnetDir: s.tsnetDir}); eval.Action == policy.ActionApprove {
			if !s.authorize(ctx, sess, entryID, tool, dest, "", "", "fs_manage "+plan.Summary, plan.Summary) {
				return toolErr("fs_manage negado pela política ou pelo dono")
			}
		}
	}
	reversible, err := executor.ApplyManage(sess, entryID, plan)
	if err != nil {
		return toolErr(err.Error())
	}
	s.emitEntry(ipc.StreamEntryPayload{ID: entryID, SessionID: sess.ID, Kind: "tool", Status: "ok", Tool: &tool, Summary: "fs_manage " + plan.Summary, Path: target, Reversible: reversible})
	return toolJSON(map[string]any{"ok": true, "op": args.Op, "path": target, "dest": dest, "reversible": reversible})
}

func (s *Server) handleFSReadImage(ctx context.Context, sess *session.Session, entryID string, rawArgs json.RawMessage) ToolCallResult {
	var args struct {
		Path string `json:"path"`
	}
	if err := json.Unmarshal(rawArgs, &args); err != nil || strings.TrimSpace(args.Path) == "" {
		return toolErr("path é obrigatório em fs_read_image: esperado " + actionSignatures["fs_read_image"])
	}
	target, err := policy.ResolvePath(sess.WorkspaceRoot, args.Path)
	if err != nil {
		return toolErr(err.Error())
	}
	tool := ipc.ToolFSReadImage
	summary := "fs_read_image " + target
	if !s.authorize(ctx, sess, entryID, tool, target, "", "", summary, "") {
		return toolErr("operação negada pela política ou pelo dono")
	}
	res, err := executor.FSReadImage(target)
	if err != nil {
		return toolErr(err.Error())
	}
	s.emitEntry(ipc.StreamEntryPayload{ID: entryID, SessionID: sess.ID, Kind: "tool", Status: "ok", Tool: &tool, Summary: fmt.Sprintf("%s (%dx%d, %d B)", summary, res.Width, res.Height, res.Bytes), Path: target})
	meta, _ := json.Marshal(map[string]any{"path": target, "mime_type": res.MimeType, "width": res.Width, "height": res.Height, "bytes": res.Bytes, "resized": res.Resized})
	return ToolCallResult{Content: []ToolContent{
		{Type: "image", MimeType: res.MimeType, Data: res.DataB64},
		{Type: "text", Text: string(meta)},
	}}
}

func (s *Server) handleProcStart(ctx context.Context, sess *session.Session, entryID string, rawArgs json.RawMessage) ToolCallResult {
	var args struct {
		Command string `json:"command"`
		CWD     string `json:"cwd"`
		AsAdmin bool   `json:"as_admin"`
	}
	if err := json.Unmarshal(rawArgs, &args); err != nil || strings.TrimSpace(args.Command) == "" {
		return toolErr("command é obrigatório em proc_start: esperado " + actionSignatures["proc_start"])
	}
	cwd, err := policy.ResolvePath(sess.WorkspaceRoot, args.CWD)
	if err != nil {
		return toolErr(err.Error())
	}
	if args.AsAdmin && !sess.IsAdminMode() {
		return toolErr("as_admin=true bloqueado: ative o Modo Admin nesta sessão no painel")
	}
	tool := ipc.ToolProcStart
	summary := "proc_start " + args.Command
	// política de execução: mesma régua do shell (allowlist L1 etc.) via authorize com ToolShellExec? Não: proc_start tem case próprio = test_run.
	// P/ L1 não virar bypass de allowlist, exige aprovação sempre em L1 (case proc_start cai em test_run: L1 approve, L2 dentro allow, L3 allow).
	if !s.authorize(ctx, sess, entryID, tool, cwd, cwd, args.Command, summary, "") {
		return toolErr("proc_start negado pela política ou pelo dono")
	}
	info, err := s.procs.Start(sess.ID, args.Command, cwd, args.AsAdmin, s.admin, func() {
		sess.UntrackExec(entryID)
		s.notifySession(sess)
	})
	if err != nil {
		return toolErr(err.Error())
	}
	if _, alive := s.sessions.GetByID(sess.ID); !alive {
		// Sessão encerrou durante a autorização/Start (DD-12).
		_, _ = s.procs.Stop(sess.ID, info.ID)
		return toolErr("sessão encerrada durante o proc_start; processo morto")
	}
	// morte garantida: kill/TTL/STOP ALL/fechar chamam CancelAllExecs
	// e o OnRemoved chama KillSessionProcs.
	sess.TrackExec(entryID, func() { _, _ = s.procs.Stop(sess.ID, info.ID) })
	s.notifySession(sess)
	s.emitEntry(ipc.StreamEntryPayload{ID: entryID, SessionID: sess.ID, Kind: "tool", Status: "ok", Tool: &tool, Summary: fmt.Sprintf("%s (%s)", summary, info.ID), CWD: cwd, Command: args.Command})
	return toolJSON(info)
}

func (s *Server) handleProcRead(ctx context.Context, sess *session.Session, entryID string, rawArgs json.RawMessage) ToolCallResult {
	var args struct {
		ProcID string `json:"proc_id"`
		OutOff int    `json:"stdout_offset"`
		ErrOff int    `json:"stderr_offset"`
	}
	if err := json.Unmarshal(rawArgs, &args); err != nil || args.ProcID == "" {
		return toolErr("proc_id é obrigatório em proc_read: esperado " + actionSignatures["proc_read"])
	}
	tool := ipc.ToolProcRead
	if !s.authorize(ctx, sess, entryID, tool, sess.WorkspaceRoot, "", "", "proc_read "+args.ProcID, "") {
		return toolErr("proc_read negado pela política")
	}
	res, err := s.procs.Read(sess.ID, args.ProcID, args.OutOff, args.ErrOff)
	if err != nil {
		return toolErr(err.Error())
	}
	out, rep1 := dlp.Redact(res.Stdout)
	errS, rep2 := dlp.Redact(res.Stderr)
	res.Stdout, res.Stderr = out, errS
	payload := map[string]any{"proc": res}
	if n := dlp.Merge(rep1, rep2).Total; n > 0 {
		payload["dlp_redacted"] = n
	}
	return toolJSON(payload)
}

func (s *Server) handleProcStop(ctx context.Context, sess *session.Session, entryID string, rawArgs json.RawMessage) ToolCallResult {
	var args struct {
		ProcID string `json:"proc_id"`
	}
	if err := json.Unmarshal(rawArgs, &args); err != nil || args.ProcID == "" {
		return toolErr("proc_id é obrigatório em proc_stop: esperado " + actionSignatures["proc_stop"])
	}
	tool := ipc.ToolProcStop
	if !s.authorize(ctx, sess, entryID, tool, sess.WorkspaceRoot, "", "", "proc_stop "+args.ProcID, "") {
		return toolErr("proc_stop negado pela política")
	}
	info, err := s.procs.Stop(sess.ID, args.ProcID)
	if err != nil {
		return toolErr(err.Error())
	}
	s.emitEntry(ipc.StreamEntryPayload{ID: entryID, SessionID: sess.ID, Kind: "tool", Status: "ok", Tool: &tool, Summary: "proc_stop " + args.ProcID})
	return toolJSON(info)
}

// checkRunCommandLine renders the full command for the approval card and
// stream summary, quoting args that contain whitespace so the owner sees
// exactly what will run (DD-01).
func checkRunCommandLine(preset, runner, bin string, args []string) string {
	parts := []string{}
	if strings.TrimSpace(bin) != "" {
		parts = append(parts, strings.TrimSpace(bin))
	} else {
		parts = append(parts, preset)
		if strings.TrimSpace(runner) != "" {
			parts = append(parts, "("+strings.TrimSpace(runner)+")")
		}
	}
	for _, a := range args {
		if a == "" || strings.ContainsAny(a, " \t\"'") {
			parts = append(parts, fmt.Sprintf("%q", a))
		} else {
			parts = append(parts, a)
		}
	}
	return strings.Join(parts, " ")
}

func (s *Server) handleCheckRun(ctx context.Context, sess *session.Session, entryID string, rawArgs json.RawMessage) ToolCallResult {
	var args struct {
		Preset     string   `json:"preset"`
		Runner     string   `json:"runner"`
		Bin        string   `json:"bin"`
		Args       []string `json:"args"`
		CWD        string   `json:"cwd"`
		TimeoutSec int      `json:"timeout_sec"`
	}
	if err := json.Unmarshal(rawArgs, &args); err != nil || (args.Preset == "" && args.Bin == "") {
		return toolErr("preset ou bin é obrigatório em check_run: esperado " + actionSignatures["check_run"])
	}
	cwd, err := policy.ResolvePath(sess.WorkspaceRoot, args.CWD)
	if err != nil {
		return toolErr(err.Error())
	}
	tool := ipc.ToolCheckRun
	// O card de aprovação e o stream mostram o comando completo, com
	// todos os args — aprovar bin+args sem vê-los era o furo do DD-01.
	command := checkRunCommandLine(args.Preset, args.Runner, args.Bin, args.Args)
	summary := "check_run " + command
	customBin := strings.TrimSpace(args.Bin) != ""
	if !s.authorizeCustomBin(ctx, sess, entryID, tool, cwd, cwd, command, summary, "", customBin) {
		return toolErr("check_run negado pela política ou pelo dono")
	}
	s.emitEntry(ipc.StreamEntryPayload{ID: entryID, SessionID: sess.ID, Kind: "tool", Status: "running", Tool: &tool, Summary: summary, CWD: cwd})
	execCtx, cancel := context.WithCancel(ctx)
	sess.TrackExec(entryID, cancel)
	s.notifySession(sess)
	defer func() { cancel(); sess.UntrackExec(entryID); s.notifySession(sess) }()
	start := time.Now()
	res, err := executor.CheckRun(execCtx, executor.CheckRunOptions{Dir: cwd, Preset: args.Preset, Runner: args.Runner, Bin: args.Bin, Args: args.Args, TimeoutSec: args.TimeoutSec})
	_ = start
	if err != nil {
		s.emitEntry(ipc.StreamEntryPayload{ID: entryID, SessionID: sess.ID, Kind: "tool", Status: "error", Tool: &tool, Summary: summary, CWD: cwd, Stderr: err.Error()})
		return toolErr(err.Error())
	}
	stdoutRed, rep1 := dlp.Redact(res.Stdout)
	stderrRed, rep2 := dlp.Redact(res.Stderr)
	status := "ok"
	if res.ExitCode != 0 || res.TimedOut {
		status = "error"
	}
	ec, dur := res.ExitCode, res.DurationMS
	s.emitEntry(ipc.StreamEntryPayload{ID: entryID, SessionID: sess.ID, Kind: "tool", Status: status, Tool: &tool, Summary: summary, CWD: cwd, Stdout: stdoutRed, Stderr: stderrRed, ExitCode: &ec, DurationMS: &dur, Truncated: res.Truncated})
	payload := map[string]any{"preset": args.Preset, "runner": args.Runner, "command": res.Command, "stdout": stdoutRed, "stderr": stderrRed, "exit_code": res.ExitCode, "duration_ms": res.DurationMS, "truncated": res.Truncated, "timed_out": res.TimedOut}
	if n := dlp.Merge(rep1, rep2).Total; n > 0 {
		payload["dlp_redacted"] = n
	}
	return toolJSON(payload)
}

// handleCompact desempacota {action, params} (ou batch de leitura) p/ o dispatch real.
func (s *Server) handleCompact(ctx context.Context, sess *session.Session, rawArgs json.RawMessage, readOnly bool) ToolCallResult {
	var args struct {
		Action string          `json:"action"`
		Params json.RawMessage `json:"params"`
		Batch  []struct {
			Action string          `json:"action"`
			Params json.RawMessage `json:"params"`
		} `json:"batch"`
	}
	if err := json.Unmarshal(rawArgs, &args); err != nil {
		return toolErr("argumentos inválidos: esperado {action, params} ou {batch:[{action,params}]}")
	}
	allowed := actActions
	toolName := "deskdoor_act"
	if readOnly {
		allowed = readActions
		toolName = "deskdoor_read"
	}
	isAllowed := func(a string) bool {
		for _, x := range allowed {
			if x == a {
				return true
			}
		}
		return false
	}
	if len(args.Batch) > 0 {
		if !readOnly {
			return toolErr("batch só em deskdoor_read (leituras)")
		}
		if len(args.Batch) > 10 {
			return toolErr("batch aceita no máximo 10 leituras")
		}
		results := make([]any, 0, len(args.Batch))
		for _, item := range args.Batch {
			if !isAllowed(item.Action) {
				results = append(results, map[string]any{"action": item.Action, "error": fmt.Sprintf("ação %q não é de leitura; use deskdoor_act. Esperado: %s", item.Action, actionSignatures[item.Action])})
				continue
			}
			r := s.dispatchTool(ctx, sess, item.Action, item.Params)
			results = append(results, map[string]any{"action": item.Action, "is_error": r.IsError, "content": r.Content})
		}
		return toolJSON(map[string]any{"batch": results})
	}
	if args.Action == "" || !isAllowed(args.Action) {
		return toolErr(fmt.Sprintf("action inválida em %s: use uma de %s", toolName, strings.Join(allowed, ", ")))
	}
	params := args.Params
	if len(params) == 0 {
		params = json.RawMessage("{}")
	}
	r := s.dispatchTool(ctx, sess, args.Action, params)
	if r.IsError {
		// erro auto-corretivo: assinatura exata da ação
		if sig := actionSignatures[args.Action]; sig != "" && len(r.Content) > 0 && !strings.Contains(r.Content[0].Text, "esperado") {
			r.Content[0].Text += " | esperado " + args.Action + " " + sig
		}
	}
	return r
}
