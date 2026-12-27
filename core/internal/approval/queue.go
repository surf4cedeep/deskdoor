package approval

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

const DefaultApprovalTimeout = 120 * time.Second

type Outcome struct {
	Resolution ipc.ApprovalResolution
	Pattern    string
}

type pendingItem struct {
	id        string
	sessionID string
	ch        chan Outcome
}

type Queue struct {
	mu      sync.Mutex
	pending map[string]*pendingItem
	emitter *ipc.Emitter
	timeout time.Duration
}

func NewQueue(emitter *ipc.Emitter, timeout time.Duration) *Queue {
	if timeout <= 0 {
		timeout = DefaultApprovalTimeout
	}
	return &Queue{
		pending: make(map[string]*pendingItem),
		emitter: emitter,
		timeout: timeout,
	}
}

// Request bloqueia a chamada MCP até o dono decidir na UI, estourar timeout ou a sessão morrer.
func (q *Queue) Request(ctx context.Context, req ipc.ApprovalRequestPayload) Outcome {
	now := time.Now().UTC()
	id := "apr_" + randHex(6)
	req.ID = id
	req.CreatedAt = now.Format(time.RFC3339)
	req.ExpiresAt = now.Add(q.timeout).Format(time.RFC3339)

	item := &pendingItem{
		id:        id,
		sessionID: req.SessionID,
		ch:        make(chan Outcome, 1),
	}

	q.mu.Lock()
	q.pending[id] = item
	q.mu.Unlock()

	_ = q.emitter.Emit("approval.requested", req)

	timer := time.NewTimer(q.timeout)
	defer timer.Stop()

	var out Outcome
	select {
	case out = <-item.ch:
	case <-ctx.Done():
		q.remove(id)
		out = Outcome{Resolution: ipc.ResolutionCancelled}
	case <-timer.C:
		q.remove(id)
		out = Outcome{Resolution: ipc.ResolutionTimeout}
	}

	_ = q.emitter.Emit("approval.resolved", ipc.ApprovalResolvedPayload{
		ID:         id,
		SessionID:  req.SessionID,
		Resolution: out.Resolution,
	})
	return out
}

// Decide é chamado pelo comando IPC approval.decide vindo da UI.
func (q *Queue) Decide(approvalID string, decision ipc.ApprovalDecision, pattern string) error {
	q.mu.Lock()
	item, ok := q.pending[approvalID]
	if ok {
		delete(q.pending, approvalID)
	}
	q.mu.Unlock()

	if !ok {
		return fmt.Errorf("aprovação %s não encontrada ou já expirada", approvalID)
	}

	var res ipc.ApprovalResolution
	switch decision {
	case ipc.DecisionAllowOnce:
		res = ipc.ResolutionAllowOnce
	case ipc.DecisionAllowPattern:
		res = ipc.ResolutionAllowPattern
	case ipc.DecisionDeny:
		res = ipc.ResolutionDeny
	default:
		return errors.New("decisão inválida")
	}

	select {
	case item.ch <- Outcome{Resolution: res, Pattern: pattern}:
	default:
	}
	return nil
}

// CancelSession destrava imediatamente todas as aprovações de uma sessão encerrada.
func (q *Queue) CancelSession(sessionID string) {
	q.mu.Lock()
	var items []*pendingItem
	for id, it := range q.pending {
		if it.sessionID == sessionID {
			items = append(items, it)
			delete(q.pending, id)
		}
	}
	q.mu.Unlock()

	for _, it := range items {
		select {
		case it.ch <- Outcome{Resolution: ipc.ResolutionCancelled}:
		default:
		}
	}
}

func (q *Queue) CancelAll() {
	q.mu.Lock()
	items := make([]*pendingItem, 0, len(q.pending))
	for id, it := range q.pending {
		items = append(items, it)
		delete(q.pending, id)
	}
	q.mu.Unlock()

	for _, it := range items {
		select {
		case it.ch <- Outcome{Resolution: ipc.ResolutionCancelled}:
		default:
		}
	}
}

func (q *Queue) remove(id string) {
	q.mu.Lock()
	delete(q.pending, id)
	q.mu.Unlock()
}

func randHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
