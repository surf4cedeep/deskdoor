package session

import (
	"context"
	"path/filepath"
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

	ID                   string
	Token                string
	Label                string
	WorkspaceRoot        string // sempre canonicalizado e imutável após criação
	FreedomLevel         ipc.FreedomLevel
	ProtectedPathsLocked bool
	AdminMode            bool
	CreatedAt            time.Time
	ExpiresAt            time.Time // zero = sem limite (∞)

	ConnState        ipc.SessionConnState
	Client           *ipc.ClientInfo
	RejectedRequests int
	Allowlist        []string

	activeCancels map[string]context.CancelFunc

	undoOrder []string
	undoMap   map[string]*FileSnapshot
	undoBytes int
}

func (s *Session) PolicySnapshot() (workspaceRoot string, level ipc.FreedomLevel, locked bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.WorkspaceRoot, s.FreedomLevel, s.ProtectedPathsLocked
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

	return ipc.SessionView{
		ID:                   s.ID,
		Label:                s.Label,
		MCPURL:               mcpURL,
		WorkspaceRoot:        s.WorkspaceRoot,
		FreedomLevel:         s.FreedomLevel,
		ProtectedPathsLocked: s.ProtectedPathsLocked,
		AdminMode:            s.AdminMode,
		CreatedAt:            s.CreatedAt.UTC().Format(time.RFC3339),
		ExpiresAt:            expiresStr,
		ConnectionState:      s.ConnState,
		Client:               clientCopy,
		RejectedRequests:     s.RejectedRequests,
		ActiveProcs:          len(s.activeCancels),
		SessionAllowlist:     allow,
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
	defer s.mu.Unlock()
	s.activeCancels[execID] = cancel
}

func (s *Session) UntrackExec(execID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.activeCancels, execID)
}

func (s *Session) CancelAllExecs() {
	s.mu.Lock()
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
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, pattern := range s.Allowlist {
		if ok, _ := filepath.Match(pattern, command); ok {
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

