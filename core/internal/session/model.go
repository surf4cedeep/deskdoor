package session

import (
	"context"
	"strings"
	"sync"
	"time"

	"deskdoor/core/internal/ipc"
)

const MaxSessionUndoBytes = 20 * 1024 * 1024 // 20 MB por sessão

type FileSnapshot struct {
	EntryID   string
	Path      string
	Existed   bool
	Mode      uint32
	PrevBytes []byte
	Reverted  bool
	SizeBytes int
}

type Session struct {
	mu sync.Mutex

	ID                     string
	Token                  string
	Label                  string
	WorkspaceRoot          string // sempre canonicalizado e imutável após criação
	FreedomLevel           ipc.FreedomLevel
	ProtectedPathsLocked   bool
	AdminMode              bool
	UpstreamIDs            []string // imutável após criação ("MCPs travados na criação da sessão")
	HasRemoteMCP           bool     // true se qualquer MCP anexado na criação for remoto (HTTP)
	AllowAutoWithRemoteMCP bool     // checkbox explícito para liberar auto em shell_exec/fs_write com MCP remoto
	GitStaging             bool
	CompactTools           bool
	MultiAI                bool
	OriginalWorkspaceRoot  string
	StagingBranch          string
	CreatedAt              time.Time
	ExpiresAt              time.Time // zero = sem limite (∞)

	ConnState        ipc.SessionConnState
	Client           *ipc.ClientInfo
	RejectedRequests int
	Allowlist        []string

	upstreamStatus []ipc.SessionUpstreamStatus
	pinDrifts      []ipc.PinDriftPayload
	upstreamClose  func()
	stagingClose   func()

	activeCancels map[string]context.CancelFunc
	dead          bool // sessão encerrada: TrackExec tardio cancela na hora

	undoOrder []string
	undoMap   map[string]*FileSnapshot
	undoBytes int
}

func (s *Session) PolicySnapshot() (workspaceRoot string, level ipc.FreedomLevel, locked bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.WorkspaceRoot, s.FreedomLevel, s.ProtectedPathsLocked
}

func (s *Session) RemoteMCPPolicy() (hasRemote bool, allowAuto bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.HasRemoteMCP, s.AllowAutoWithRemoteMCP
}

func (s *Session) SetRemoteMCPFlag(hasRemote bool) {
	s.mu.Lock()
	s.HasRemoteMCP = hasRemote
	s.mu.Unlock()
}

func (s *Session) SetUpstreamRuntime(closeFn func(), statuses []ipc.SessionUpstreamStatus, drifts []ipc.PinDriftPayload) {
	s.mu.Lock()
	s.upstreamClose = closeFn
	s.upstreamStatus = append([]ipc.SessionUpstreamStatus(nil), statuses...)
	s.pinDrifts = append([]ipc.PinDriftPayload(nil), drifts...)
	s.mu.Unlock()
}

func (s *Session) UpdateUpstreamState(statuses []ipc.SessionUpstreamStatus, drifts []ipc.PinDriftPayload) {
	s.mu.Lock()
	s.upstreamStatus = append([]ipc.SessionUpstreamStatus(nil), statuses...)
	s.pinDrifts = append([]ipc.PinDriftPayload(nil), drifts...)
	s.mu.Unlock()
}

func (s *Session) CloseUpstreams() {
	s.mu.Lock()
	fn := s.upstreamClose
	s.upstreamClose = nil
	s.mu.Unlock()
	if fn != nil {
		fn()
	}
}

func (s *Session) SetStagingInfo(origRoot, branch string, closer func()) {
	s.mu.Lock()
	s.GitStaging = true
	s.OriginalWorkspaceRoot = origRoot
	s.StagingBranch = branch
	s.stagingClose = closer
	s.mu.Unlock()
}

func (s *Session) CloseStaging() {
	s.mu.Lock()
	fn := s.stagingClose
	s.stagingClose = nil
	s.mu.Unlock()
	if fn != nil {
		fn()
	}
}

func (s *Session) ToolMode() (compact, multiAI bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.CompactTools, s.MultiAI
}

func (s *Session) IsAdminMode() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.AdminMode
}

func (s *Session) IsExpired(now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ExpiresAt.IsZero() {
		return false
	}
	return now.After(s.ExpiresAt)
}

func (s *Session) View(publicBaseURL string) ipc.SessionView {
	s.mu.Lock()
	defer s.mu.Unlock()

	allow := make([]string, len(s.Allowlist))
	copy(allow, s.Allowlist)

	var clientCopy *ipc.ClientInfo
	if s.Client != nil {
		c := *s.Client
		clientCopy = &c
	}

	mcpURL := ""
	if publicBaseURL != "" {
		mcpURL = publicBaseURL + "/mcp/" + s.Token
	}

	expiresStr := ""
	if !s.ExpiresAt.IsZero() {
		expiresStr = s.ExpiresAt.UTC().Format(time.RFC3339)
	}

	upIDs := make([]string, len(s.UpstreamIDs))
	copy(upIDs, s.UpstreamIDs)
	upStats := make([]ipc.SessionUpstreamStatus, len(s.upstreamStatus))
	copy(upStats, s.upstreamStatus)
	drifts := make([]ipc.PinDriftPayload, len(s.pinDrifts))
	copy(drifts, s.pinDrifts)

	return ipc.SessionView{
		ID:                     s.ID,
		Label:                  s.Label,
		MCPURL:                 mcpURL,
		WorkspaceRoot:          s.WorkspaceRoot,
		FreedomLevel:           s.FreedomLevel,
		ProtectedPathsLocked:   s.ProtectedPathsLocked,
		AdminMode:              s.AdminMode,
		CreatedAt:              s.CreatedAt.UTC().Format(time.RFC3339),
		ExpiresAt:              expiresStr,
		ConnectionState:        s.ConnState,
		Client:                 clientCopy,
		RejectedRequests:       s.RejectedRequests,
		ActiveProcs:            len(s.activeCancels),
		SessionAllowlist:       allow,
		UpstreamIDs:            upIDs,
		HasRemoteMCP:           s.HasRemoteMCP,
		AllowAutoWithRemoteMCP: s.AllowAutoWithRemoteMCP,
		GitStaging:             s.GitStaging,
		CompactTools:           s.CompactTools,
		MultiAI:                s.MultiAI,
		OriginalWorkspaceRoot:  s.OriginalWorkspaceRoot,
		StagingBranch:          s.StagingBranch,
		Upstreams:              upStats,
		PinDrifts:              drifts,
	}
}

func (s *Session) MarkConnected(remoteAddr, userAgent string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()

	changed := s.ConnState != ipc.ConnConnected ||
		s.Client == nil ||
		s.Client.RemoteAddr != remoteAddr ||
		s.Client.UserAgent != userAgent

	s.ConnState = ipc.ConnConnected
	s.Client = &ipc.ClientInfo{
		RemoteAddr: remoteAddr,
		UserAgent:  userAgent,
	}
	return changed
}

func (s *Session) IncRejected() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.RejectedRequests++
}

func (s *Session) TrackExec(execID string, cancel context.CancelFunc) {
	s.mu.Lock()
	if s.dead {
		// A sessão morreu entre a autorização e o registro (DD-12):
		// sem isto o cancel nunca seria chamado e o processo
		// sobreviveria ao fim da sessão.
		s.mu.Unlock()
		cancel()
		return
	}
	s.activeCancels[execID] = cancel
	s.mu.Unlock()
}

func (s *Session) UntrackExec(execID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.activeCancels, execID)
}

func (s *Session) CancelAllExecs() {
	s.mu.Lock()
	s.dead = true
	cancels := make([]context.CancelFunc, 0, len(s.activeCancels))
	for id, fn := range s.activeCancels {
		cancels = append(cancels, fn)
		delete(s.activeCancels, id)
	}
	s.mu.Unlock()

	for _, fn := range cancels {
		fn()
	}
}

func (s *Session) AddAllowPattern(pattern string) {
	pattern = strings.TrimSpace(pattern)
	if !IsSafeAllowPattern(pattern) {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, existing := range s.Allowlist {
		if existing == pattern {
			return
		}
	}
	s.Allowlist = append(s.Allowlist, pattern)
}

func (s *Session) MatchAllowPattern(command string) bool {
	if !IsSafeSimpleCommandForAllowlist(command) {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, pattern := range s.Allowlist {
		if MatchSafeAllowPattern(pattern, command) {
			return true
		}
	}
	return false
}

func (s *Session) SaveSnapshot(snap *FileSnapshot) bool {
	if snap.SizeBytes > MaxSessionUndoBytes {
		return false
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	for s.undoBytes+snap.SizeBytes > MaxSessionUndoBytes && len(s.undoOrder) > 0 {
		oldestID := s.undoOrder[0]
		s.undoOrder = s.undoOrder[1:]
		if old, ok := s.undoMap[oldestID]; ok {
			s.undoBytes -= old.SizeBytes
			delete(s.undoMap, oldestID)
		}
	}

	s.undoMap[snap.EntryID] = snap
	s.undoOrder = append(s.undoOrder, snap.EntryID)
	s.undoBytes += snap.SizeBytes
	return true
}

func (s *Session) GetSnapshot(entryID string) (*FileSnapshot, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	snap, ok := s.undoMap[entryID]
	return snap, ok
}

func (s *Session) MarkReverted(entryID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if snap, ok := s.undoMap[entryID]; ok {
		snap.Reverted = true
		snap.PrevBytes = nil
		s.undoBytes -= snap.SizeBytes
		snap.SizeBytes = 0
	}
}
