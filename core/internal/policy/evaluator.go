package policy

import (
	"fmt"
	"strings"

	"deskdoor/core/internal/ipc"
	"deskdoor/core/internal/session"
)

type Action int

const (
	ActionAllow Action = iota
	ActionApprove
	ActionDeny
)

type EvalRequest struct {
	Session   *session.Session
	Tool      ipc.ToolName
	Path      string // já canonicalizado (ou cwd para shell_exec)
	Command   string // apenas para shell_exec
	CustomBin bool   // check_run com bin+args livres (execução arbitrária, régua do shell)
	ConfigDir string // diretório inteiro de config do DeskDoor (sempre protegido)
	TsnetDir  string
}

type EvalResult struct {
	Action           Action
	Reason           string
	OutsideWorkspace bool
	SuggestedPattern string
}

func Evaluate(req EvalRequest) EvalResult {
	s := req.Session
	workspaceRoot, freedomLevel, protectedLocked := s.PolicySnapshot()
	hasRemoteMCP, allowAutoRemote := s.RemoteMCPPolicy()
	forceApprovalRemote := hasRemoteMCP && !allowAutoRemote
	outside := !IsWithin(workspaceRoot, req.Path)

	// Diretório inteiro de configuração do DeskDoor é sempre blindado (jamais destravável por sessão).
	if IsDeskDoorConfigPath(req.Path, req.ConfigDir, req.TsnetDir) {
		return EvalResult{
			Action:           ActionDeny,
			Reason:           "diretório de configuração do DeskDoor é sempre protegido no policy",
			OutsideWorkspace: outside,
		}
	}

	// Trava rígida de protected_paths: bloqueia até em L3 enquanto estiver travada.
	if protectedLocked && IsProtectedWithConfig(req.Path, req.ConfigDir, req.TsnetDir) {
		return EvalResult{
			Action:           ActionDeny,
			Reason:           "caminho protegido bloqueado pela sessão (protected_paths_locked)",
			OutsideWorkspace: outside,
		}
	}

	switch req.Tool {
	case ipc.ToolBlackboardRead:
		return EvalResult{Action: ActionAllow}

	case ipc.ToolBlackboardWrite, ipc.ToolSessionHandoff:
		if freedomLevel == ipc.FreedomRead {
			return EvalResult{Action: ActionDeny, Reason: "L0_READ bloqueia escrita no blackboard/handoff"}
		}
		return EvalResult{Action: ActionAllow}

	case ipc.ToolFSList, ipc.ToolFSRead, ipc.ToolFSSearch, ipc.ToolGitRead, ipc.ToolFSGlob, ipc.ToolFSReadImage, ipc.ToolProcRead:
		if !outside {
			return EvalResult{Action: ActionAllow}
		}
		switch freedomLevel {
		case ipc.FreedomRead:
			return EvalResult{Action: ActionDeny, Reason: "L0_READ não permite leitura fora do workspace", OutsideWorkspace: true}
		case ipc.FreedomGuarded, ipc.FreedomScoped:
			return EvalResult{Action: ActionApprove, Reason: "leitura fora do workspace", OutsideWorkspace: true}
		case ipc.FreedomUnchained:
			return EvalResult{Action: ActionAllow, OutsideWorkspace: true}
		}

	case ipc.ToolFSWrite, ipc.ToolFSPatch, ipc.ToolFSManage:
		if freedomLevel == ipc.FreedomRead {
			return EvalResult{Action: ActionDeny, Reason: "L0_READ bloqueia qualquer escrita", OutsideWorkspace: outside}
		}
		// Escrever em .git (config/hooks/ponteiro de worktree) planta
		// execução que um git_read automático dispararia depois (DD-02).
		// Só L3 com protected_paths destravado pode.
		if HasGitPathComponent(req.Path) &&
			!(freedomLevel == ipc.FreedomUnchained && !protectedLocked) {
			return EvalResult{
				Action:           ActionDeny,
				Reason:           "escrita dentro de .git é bloqueada abaixo de L3 destravado",
				OutsideWorkspace: outside,
			}
		}
		if forceApprovalRemote {
			return EvalResult{
				Action:           ActionApprove,
				Reason:           "sessão com MCP remoto força aprovação em fs_write",
				OutsideWorkspace: outside,
			}
		}
		switch freedomLevel {
		case ipc.FreedomGuarded:
			return EvalResult{Action: ActionApprove, Reason: "escrita requer aprovação em L1_GUARDED", OutsideWorkspace: outside}
		case ipc.FreedomScoped:
			if !outside {
				return EvalResult{Action: ActionAllow}
			}
			return EvalResult{Action: ActionApprove, Reason: "escrita fora do workspace em L2_SCOPED", OutsideWorkspace: true}
		case ipc.FreedomUnchained:
			return EvalResult{Action: ActionAllow, OutsideWorkspace: outside}
		}

	case ipc.ToolTestRun, ipc.ToolCheckRun:
		if freedomLevel == ipc.FreedomRead {
			return EvalResult{Action: ActionDeny, Reason: "test_run é bloqueado em L0_READ", OutsideWorkspace: outside}
		}
		// check_run com bin+args livres é execução arbitrária same-user,
		// igual a shell_exec: cwd dentro do workspace não contém os
		// efeitos. Abaixo de L3 exige aprovação sempre (DD-01); preset
		// tipado segue a matriz normal abaixo.
		if req.CustomBin && freedomLevel != ipc.FreedomUnchained {
			return EvalResult{
				Action:           ActionApprove,
				Reason:           "check_run com bin+args livres requer aprovação abaixo de L3 (execução arbitrária)",
				OutsideWorkspace: outside,
			}
		}
		if forceApprovalRemote {
			return EvalResult{
				Action:           ActionApprove,
				Reason:           "sessão com MCP remoto força aprovação em test_run",
				OutsideWorkspace: outside,
			}
		}
		switch freedomLevel {
		case ipc.FreedomGuarded:
			return EvalResult{
				Action:           ActionApprove,
				Reason:           "execução de testes requer aprovação em L1_GUARDED",
				OutsideWorkspace: outside,
			}
		case ipc.FreedomScoped:
			if !outside {
				return EvalResult{Action: ActionAllow}
			}
			return EvalResult{
				Action:           ActionApprove,
				Reason:           "cwd fora do workspace em L2_SCOPED",
				OutsideWorkspace: true,
			}
		case ipc.FreedomUnchained:
			return EvalResult{Action: ActionAllow, OutsideWorkspace: outside}
		}

	case ipc.ToolProcStart:
		if freedomLevel == ipc.FreedomRead {
			return EvalResult{Action: ActionDeny, Reason: "proc_start é bloqueado em L0_READ", OutsideWorkspace: outside}
		}
		if forceApprovalRemote {
			return EvalResult{Action: ActionApprove, Reason: "sessão com MCP remoto força aprovação em proc_start", OutsideWorkspace: outside, SuggestedPattern: suggestCommandPattern(req.Command)}
		}
		switch freedomLevel {
		case ipc.FreedomGuarded:
			if !outside && s.MatchAllowPattern(req.Command) {
				return EvalResult{Action: ActionAllow}
			}
			return EvalResult{Action: ActionApprove, Reason: "proc_start requer aprovação em L1_GUARDED", OutsideWorkspace: outside, SuggestedPattern: suggestCommandPattern(req.Command)}
		case ipc.FreedomScoped:
			// Shell em background é shell completo: cwd dentro não contém efeitos.
			// Só allowlist segura aprovada pelo dono roda sem clique em L2.
			if !outside && s.MatchAllowPattern(req.Command) {
				return EvalResult{Action: ActionAllow}
			}
			return EvalResult{Action: ActionApprove, Reason: "proc_start requer aprovação em L2_SCOPED (shell completo)", OutsideWorkspace: outside, SuggestedPattern: suggestCommandPattern(req.Command)}
		case ipc.FreedomUnchained:
			return EvalResult{Action: ActionAllow, OutsideWorkspace: outside}
		}

	case ipc.ToolProcStop:
		return EvalResult{Action: ActionAllow}

	case ipc.ToolShellExec:
		suggested := suggestCommandPattern(req.Command)
		if freedomLevel == ipc.FreedomRead {
			return EvalResult{Action: ActionDeny, Reason: "shell_exec é bloqueado em L0_READ", OutsideWorkspace: outside}
		}
		if forceApprovalRemote {
			return EvalResult{
				Action:           ActionApprove,
				Reason:           "sessão com MCP remoto força aprovação em shell_exec",
				OutsideWorkspace: outside,
			}
		}
		switch freedomLevel {
		case ipc.FreedomGuarded:
			if !outside && s.MatchAllowPattern(req.Command) {
				return EvalResult{Action: ActionAllow}
			}
			return EvalResult{
				Action:           ActionApprove,
				Reason:           "execução de shell requer aprovação em L1_GUARDED",
				OutsideWorkspace: outside,
				SuggestedPattern: suggested,
			}
		case ipc.FreedomScoped:
			// Shell é completo: cwd dentro do workspace não contém os efeitos do comando.
			// Só allowlist segura aprovada pelo dono roda sem clique em L2.
			if !outside && s.MatchAllowPattern(req.Command) {
				return EvalResult{Action: ActionAllow}
			}
			return EvalResult{
				Action:           ActionApprove,
				Reason:           "shell_exec requer aprovação em L2_SCOPED (shell completo)",
				OutsideWorkspace: outside,
				SuggestedPattern: suggested,
			}
		case ipc.FreedomUnchained:
			return EvalResult{Action: ActionAllow, OutsideWorkspace: outside}
		}
	}

	return EvalResult{Action: ActionDeny, Reason: fmt.Sprintf("tool desconhecida: %s", req.Tool)}
}

// subcommandTools são executáveis em que "exe *" libera demais num
// clique (git push/config, docker run, npm run...). Para eles a
// sugestão só existe com subcomando conhecido e de baixo risco, e
// sempre presa a ele: "git status *", nunca "git *" (DD-13).
var subcommandTools = map[string]map[string]bool{
	// git branch fora: "git branch *" auto-aprovava -D/-m/-f.
	"git": {"status": true, "diff": true, "log": true, "show": true},
	// docker inspect fora: expõe Env/config de container (segredos).
	"docker": {"ps": true, "images": true, "logs": true},
	// kubectl get/describe só com recurso seguro preso no padrão
	// ("kubectl get pods *"); get secret nunca vira sugestão.
	"kubectl": {"get": true, "describe": true, "logs": true},
	"npm":     {"test": true},
	"pnpm":    {"test": true},
	"yarn":    {"test": true},
	// go build fora: -o escreve binário onde quiser. go test/vet/list
	// ficam, mas flags de execução (-exec/-toolexec/...) nunca
	// auto-aprovam (session.hasDangerousToolArgs).
	"go": {"test": true, "vet": true, "list": true},
	// cargo: build/check/clippy/test executam build.rs e scripts do
	// workspace; sem sugestão, igual make.
	"cargo": {},
	// make: qualquer alvo é código arbitrário; sem sugestão.
	"make": {},
}

func suggestCommandPattern(cmd string) string {
	if !session.IsSafeSimpleCommandForAllowlist(cmd) {
		return ""
	}
	fields := strings.Fields(cmd)
	if len(fields) == 0 {
		return ""
	}
	exe := strings.ToLower(fields[0])
	exe = strings.TrimSuffix(strings.TrimSuffix(exe, ".exe"), ".cmd")
	if subs, isMulti := subcommandTools[exe]; isMulti {
		if len(fields) < 2 || !subs[strings.ToLower(fields[1])] {
			return ""
		}
		candidate := fields[0] + " " + fields[1]
		rest := 2
		if exe == "kubectl" && (fields[1] == "get" || fields[1] == "describe") && len(fields) > 2 {
			// Recurso preso no padrão: "kubectl get pods *", nunca
			// "kubectl get *" (que liberaria get secret depois).
			candidate += " " + fields[2]
			rest = 3
		}
		if len(fields) > rest {
			candidate += " *"
		}
		if !session.IsSafeAllowPattern(candidate) {
			return ""
		}
		return candidate
	}
	candidate := fields[0]
	if len(fields) > 1 {
		candidate = fields[0] + " *"
	}
	if !session.IsSafeAllowPattern(candidate) {
		return ""
	}
	return candidate
}
