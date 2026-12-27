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
	Session  *session.Session
	Tool     ipc.ToolName
	Path     string // já canonicalizado (ou cwd para shell_exec)
	Command  string // apenas para shell_exec
	TsnetDir string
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
	outside := !IsWithin(workspaceRoot, req.Path)

	// Trava rígida de protected_paths: bloqueia até em L3 enquanto estiver travada.
	if protectedLocked && IsProtected(req.Path, req.TsnetDir) {
		return EvalResult{
			Action:           ActionDeny,
			Reason:           "caminho protegido bloqueado pela sessão (protected_paths_locked)",
			OutsideWorkspace: outside,
		}
	}

	switch req.Tool {
	case ipc.ToolFSList, ipc.ToolFSRead:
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

	case ipc.ToolFSWrite:
		switch freedomLevel {
		case ipc.FreedomRead:
			return EvalResult{Action: ActionDeny, Reason: "L0_READ bloqueia qualquer escrita", OutsideWorkspace: outside}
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

	case ipc.ToolShellExec:
		suggested := suggestCommandPattern(req.Command)
		switch freedomLevel {
		case ipc.FreedomRead:
			return EvalResult{Action: ActionDeny, Reason: "shell_exec é bloqueado em L0_READ", OutsideWorkspace: outside}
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
			if !outside {
				return EvalResult{Action: ActionAllow}
			}
			return EvalResult{
				Action:           ActionApprove,
				Reason:           "cwd fora do workspace em L2_SCOPED",
				OutsideWorkspace: true,
				SuggestedPattern: suggested,
			}
		case ipc.FreedomUnchained:
			return EvalResult{Action: ActionAllow, OutsideWorkspace: outside}
		}
	}

	return EvalResult{Action: ActionDeny, Reason: fmt.Sprintf("tool desconhecida: %s", req.Tool)}
}

func suggestCommandPattern(cmd string) string {
	fields := strings.Fields(cmd)
	if len(fields) == 0 {
		return ""
	}
	if len(fields) == 1 {
		return fields[0]
	}
	return fields[0] + " *"
}
