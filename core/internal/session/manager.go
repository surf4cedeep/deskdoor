package session

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"sync"
	"time"

	"deskdoor/core/internal/ipc"
)

type Hooks struct {
	OnUpsert  func(s *Session)
	OnRemoved func(sessionID, reason string, remaining int)
}

type Manager struct {
	mu           sync.RWMutex
	byID         map[string]*Session
	byToken      map[string]*Session
	hooks        Hooks
	reapInterval time.Duration
	nowFn        func() time.Time
	stopTick     chan struct{}
	closeOne     sync.Once
}

const DefaultTTLMinutes = 30

var ErrInvalidTTL = errors.New("tempo limite inválido: informe um número inteiro de minutos maior que zero, omita para o padrão de 30 minutos, ou use ttl_unlimited para sem limite")

func NewManager(hooks Hooks) *Manager {
	return NewManagerWithOptions(hooks, 1*time.Second, time.Now)
}

func NewManagerWithOptions(hooks Hooks, reapInterval time.Duration, nowFn func() time.Time) *Manager {
	if reapInterval <= 0 {
		reapInterval = 1 * time.Second
	}
	if nowFn == nil {
		nowFn = time.Now
	}
	m := &Manager{
		byID:         make(map[string]*Session),
		byToken:      make(map[string]*Session),
		hooks:        hooks,
		reapInterval: reapInterval,
		nowFn:        nowFn,
		stopTick:     make(chan struct{}),
	}
	go m.reapLoop()
	return m
}

func (m *Manager) now() time.Time {
	return m.nowFn()
}

func (m *Manager) Create(req ipc.SessionCreatePayload, canonicalWorkspace string) (*Session, error) {
	if req.TTLMinutes < 0 || (req.TTLUnlimited && req.TTLMinutes > 0) {
		return nil, ErrInvalidTTL
	}
	now := m.now()
	var expiresAt time.Time
	if !req.TTLUnlimited {
		ttl := req.TTLMinutes
		if ttl == 0 {
			ttl = DefaultTTLMinutes
		}
		expiresAt = now.Add(time.Duration(ttl) * time.Minute)
	}

	s := &Session{
		ID:                     "sess_" + randHex(4),
		Token:                  "dd_" + randHex(24),
		Label:                  req.Label,
		WorkspaceRoot:          canonicalWorkspace,
		FreedomLevel:           req.FreedomLevel,
		ProtectedPathsLocked:   req.ProtectedPathsLocked,
		AdminMode:              req.AdminMode,
		UpstreamIDs:            append([]string(nil), req.UpstreamIDs...),
		AllowAutoWithRemoteMCP: req.AllowAutoWithRemoteMCP,
		CompactTools:           req.CompactTools,
		MultiAI:                req.MultiAI,
		CreatedAt:              now,
		ExpiresAt:              expiresAt,
		ConnState:              ipc.ConnWaiting,
		activeCancels:          make(map[string]context.CancelFunc),
		undoMap:                make(map[string]*FileSnapshot),
	}

	m.mu.Lock()
	m.byID[s.ID] = s
	m.byToken[s.Token] = s
	m.mu.Unlock()

	if m.hooks.OnUpsert != nil {
		m.hooks.OnUpsert(s)
	}
	return s, nil
}

func (m *Manager) GetByID(id string) (*Session, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	s, ok := m.byID[id]
	return s, ok
}

func (m *Manager) GetByToken(token string) (*Session, bool) {
	m.mu.RLock()
	s, ok := m.byToken[token]
	m.mu.RUnlock()
	if !ok || s.IsExpired(m.now()) {
		return nil, false
	}
	return s, true
}

func (m *Manager) Update(req ipc.SessionUpdatePayload) (*Session, error) {
	s, ok := m.GetByID(req.SessionID)
	if !ok {
		return nil, errors.New("sessão não encontrada")
	}

	s.mu.Lock()
	if req.FreedomLevel != nil {
		if *req.FreedomLevel == ipc.FreedomUnchained && !req.ConfirmUnchained {
			s.mu.Unlock()
			return nil, errors.New("confirmação explícita obrigatória para L3_UNCHAINED")
		}
		s.FreedomLevel = *req.FreedomLevel
	}
	if req.ProtectedPathsLocked != nil {
		s.ProtectedPathsLocked = *req.ProtectedPathsLocked
	}
	if req.AdminMode != nil {
		s.AdminMode = *req.AdminMode
	}
	if req.ExtendTTLMinutes != nil || req.ExtendTTLUnlimited {
		extend := 0
		if req.ExtendTTLMinutes != nil {
			extend = *req.ExtendTTLMinutes
		}
		if extend < 0 || (req.ExtendTTLUnlimited && extend > 0) {
			s.mu.Unlock()
			return nil, ErrInvalidTTL
		}
		if req.ExtendTTLUnlimited {
			s.ExpiresAt = time.Time{} // sem limite, só com flag explícita
		} else {
			if extend == 0 {
				extend = DefaultTTLMinutes
			}
			s.ExpiresAt = m.now().Add(time.Duration(extend) * time.Minute)
		}
	}
	s.mu.Unlock()

	if m.hooks.OnUpsert != nil {
		m.hooks.OnUpsert(s)
	}
	return s, nil
}

func (m *Manager) Kill(sessionID, reason string) error {
	m.mu.Lock()
	s, ok := m.byID[sessionID]
	if !ok {
		m.mu.Unlock()
		return fmt.Errorf("sessão %s não encontrada", sessionID)
	}
	delete(m.byID, s.ID)
	delete(m.byToken, s.Token)
	remaining := len(m.byID)
	m.mu.Unlock()

	s.CancelAllExecs()
	s.CloseUpstreams()
	s.CloseStaging()

	if m.hooks.OnRemoved != nil {
		m.hooks.OnRemoved(s.ID, reason, remaining)
	}
	return nil
}

func (m *Manager) KillAll(reason string) {
	m.mu.Lock()
	all := make([]*Session, 0, len(m.byID))
	for _, s := range m.byID {
		all = append(all, s)
	}
	m.byID = make(map[string]*Session)
	m.byToken = make(map[string]*Session)
	m.mu.Unlock()

	for _, s := range all {
		s.CancelAllExecs()
		s.CloseUpstreams()
		s.CloseStaging()
		if m.hooks.OnRemoved != nil {
			m.hooks.OnRemoved(s.ID, reason, 0)
		}
	}
}

func (m *Manager) Count() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return len(m.byID)
}

func (m *Manager) List() []*Session {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]*Session, 0, len(m.byID))
	for _, s := range m.byID {
		out = append(out, s)
	}
	return out
}

func (m *Manager) Close() {
	m.closeOne.Do(func() {
		close(m.stopTick)
		m.KillAll("panic")
	})
}

func (m *Manager) reapLoop() {
	t := time.NewTicker(m.reapInterval)
	defer t.Stop()

	for {
		select {
		case <-m.stopTick:
			return
		case <-t.C:
			now := m.now()
			m.mu.RLock()
			var expired []string
			for id, s := range m.byID {
				if s.IsExpired(now) {
					expired = append(expired, id)
				}
			}
			m.mu.RUnlock()

			for _, id := range expired {
				_ = m.Kill(id, "expired")
			}
		}
	}
}

func randHex(nBytes int) string {
	b := make([]byte, nBytes)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}
