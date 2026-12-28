package session

import (
	"context"
	"sync"
	"testing"
	"time"

	"deskdoor/core/internal/ipc"
)

func TestTTLZeroNeverExpiresAcrossAllLevelsIncludingL3(t *testing.T) {
	var (
		clockMu sync.Mutex
		now     = time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC)
	)
	nowFn := func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return now
	}
	advance := func(d time.Duration) {
		clockMu.Lock()
		now = now.Add(d)
		clockMu.Unlock()
	}

	removedCh := make(chan string, 8)
	mgr := NewManagerWithOptions(Hooks{
		OnRemoved: func(sessionID, reason string, _ int) {
			removedCh <- sessionID + ":" + reason
		},
	}, 15*time.Millisecond, nowFn)
	t.Cleanup(mgr.Close)

	levels := []ipc.FreedomLevel{
		ipc.FreedomRead,
		ipc.FreedomGuarded,
		ipc.FreedomScoped,
		ipc.FreedomUnchained,
	}

	created := make([]*Session, 0, len(levels))
	for _, lv := range levels {
		s, err := mgr.Create(ipc.SessionCreatePayload{
			Label:                "sem-limite-" + string(lv),
			WorkspaceRoot:        t.TempDir(),
			FreedomLevel:         lv,
			TTLMinutes:           0,
			TTLUnlimited:         true,
			ProtectedPathsLocked: true,
		}, t.TempDir())
		if err != nil {
			t.Fatalf("Create(%s, TTL=0) falhou: %v", lv, err)
		}
		if !s.ExpiresAt.IsZero() {
			t.Fatalf("esperava ExpiresAt zero para %s com TTL=0, obteve %v", lv, s.ExpiresAt)
		}
		if view := s.View("https://node.ts.net"); view.ExpiresAt != "" {
			t.Fatalf("esperava View().ExpiresAt vazio para %s com TTL=0, obteve %q", lv, view.ExpiresAt)
		}
		created = append(created, s)
	}

	// Avança muito tempo (24h e depois 365 dias) e deixa vários ticks do reapLoop rodarem.
	advance(24 * time.Hour)
	time.Sleep(60 * time.Millisecond)
	advance(365 * 24 * time.Hour)
	time.Sleep(60 * time.Millisecond)

	for _, s := range created {
		if s.IsExpired(nowFn()) {
			t.Fatalf("sessão %s (%s) com TTL=0 nunca deveria expirar", s.ID, s.FreedomLevel)
		}
		if _, ok := mgr.GetByToken(s.Token); !ok {
			t.Fatalf("GetByToken falhou para sessão %s (%s) com TTL=0 após 1 ano", s.ID, s.FreedomLevel)
		}
	}
	if got := mgr.Count(); got != len(levels) {
		t.Fatalf("esperava %d sessões ativas, obteve %d", len(levels), got)
	}
	select {
	case ev := <-removedCh:
		t.Fatalf("sessão com TTL=0 foi removida indevidamente: %s", ev)
	default:
	}

	// Confirma também que L3_UNCHAINED não sofre teto forçado de 30 minutos.
	l3Long, err := mgr.Create(ipc.SessionCreatePayload{
		Label:                "l3-180m",
		WorkspaceRoot:        t.TempDir(),
		FreedomLevel:         ipc.FreedomUnchained,
		TTLMinutes:           180,
		ProtectedPathsLocked: true,
	}, t.TempDir())
	if err != nil {
		t.Fatalf("Create(L3, TTL=180) falhou: %v", err)
	}
	wantExp := nowFn().Add(180 * time.Minute)
	if !l3Long.ExpiresAt.Equal(wantExp) {
		t.Fatalf("L3 com TTL=180 sofreu clamp indevido: got=%v want=%v", l3Long.ExpiresAt, wantExp)
	}
}

func TestFiniteTTLExpiresForReal(t *testing.T) {
	t.Run("clock_avancado_com_reapLoop_e_cancelamento", func(t *testing.T) {
		var (
			clockMu sync.Mutex
			now     = time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC)
		)
		nowFn := func() time.Time {
			clockMu.Lock()
			defer clockMu.Unlock()
			return now
		}
		advance := func(d time.Duration) {
			clockMu.Lock()
			now = now.Add(d)
			clockMu.Unlock()
		}

		type removedEv struct {
			id        string
			reason    string
			remaining int
		}
		removedCh := make(chan removedEv, 4)

		mgr := NewManagerWithOptions(Hooks{
			OnRemoved: func(sessionID, reason string, remaining int) {
				removedCh <- removedEv{id: sessionID, reason: reason, remaining: remaining}
			},
		}, 15*time.Millisecond, nowFn)
		t.Cleanup(mgr.Close)

		s, err := mgr.Create(ipc.SessionCreatePayload{
			Label:                "ttl-finito",
			WorkspaceRoot:        t.TempDir(),
			FreedomLevel:         ipc.FreedomGuarded,
			TTLMinutes:           2,
			ProtectedPathsLocked: true,
		}, t.TempDir())
		if err != nil {
			t.Fatalf("Create(TTL=2) falhou: %v", err)
		}
		if s.View("").ExpiresAt == "" {
			t.Fatal("esperava ExpiresAt preenchido para TTL finito")
		}

		execCtx, cancel := context.WithCancel(context.Background())
		s.TrackExec("exec-1", cancel)

		// Antes do prazo (1m59s): continua ativa.
		advance(119 * time.Second)
		time.Sleep(50 * time.Millisecond)
		if s.IsExpired(nowFn()) {
			t.Fatal("sessão não deveria ter expirado antes de 2m")
		}
		if _, ok := mgr.GetByToken(s.Token); !ok {
			t.Fatal("GetByToken deveria aceitar sessão antes da expiração")
		}

		// Passou do prazo (+2s = 2m01s): rejeitada de imediato e colhida pelo reapLoop.
		advance(2 * time.Second)
		if _, ok := mgr.GetByToken(s.Token); ok {
			t.Fatal("GetByToken deveria rejeitar imediatamente após expiração")
		}

		select {
		case ev := <-removedCh:
			if ev.id != s.ID || ev.reason != "expired" || ev.remaining != 0 {
				t.Fatalf("evento de expiração inesperado: %+v", ev)
			}
		case <-time.After(1 * time.Second):
			t.Fatal("reapLoop não removeu a sessão expirada")
		}

		select {
		case <-execCtx.Done():
		case <-time.After(500 * time.Millisecond):
			t.Fatal("execução ativa não foi cancelada na expiração da sessão")
		}
		if mgr.Count() != 0 {
			t.Fatalf("esperava 0 sessões após expiração, obteve %d", mgr.Count())
		}
	})

	t.Run("relogio_real_parede_expira_no_reapLoop", func(t *testing.T) {
		removedCh := make(chan string, 2)
		mgr := NewManagerWithOptions(Hooks{
			OnRemoved: func(sessionID, reason string, _ int) {
				removedCh <- sessionID + ":" + reason
			},
		}, 25*time.Millisecond, time.Now)
		t.Cleanup(mgr.Close)

		s, err := mgr.Create(ipc.SessionCreatePayload{
			Label:                "wall-clock",
			WorkspaceRoot:        t.TempDir(),
			FreedomLevel:         ipc.FreedomUnchained,
			TTLMinutes:           1,
			ProtectedPathsLocked: true,
		}, t.TempDir())
		if err != nil {
			t.Fatalf("Create falhou: %v", err)
		}

		// Ajusta prazo finito curto (120ms reais) para provar expiração em tempo real.
		s.mu.Lock()
		s.ExpiresAt = time.Now().Add(120 * time.Millisecond)
		s.mu.Unlock()

		if _, ok := mgr.GetByToken(s.Token); !ok {
			t.Fatal("sessão deveria estar ativa antes dos 120ms")
		}

		select {
		case got := <-removedCh:
			if got != s.ID+":expired" {
				t.Fatalf("remoção inesperada: %s", got)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("sessão com TTL finito não expirou em tempo real")
		}
	})
}

func TestNegativeTTLRejectedOnCreateAndUpdate(t *testing.T) {
	mgr := NewManager(Hooks{})
	t.Cleanup(mgr.Close)

	for _, bad := range []int{-1, -5, -999} {
		if _, err := mgr.Create(ipc.SessionCreatePayload{
			Label:         "neg",
			WorkspaceRoot: t.TempDir(),
			FreedomLevel:  ipc.FreedomGuarded,
			TTLMinutes:    bad,
		}, t.TempDir()); err == nil {
			t.Fatalf("esperava erro ao criar sessão com TTL=%d", bad)
		}
	}
	if mgr.Count() != 0 {
		t.Fatalf("nenhuma sessão deveria ser criada com TTL negativo; count=%d", mgr.Count())
	}

	s, err := mgr.Create(ipc.SessionCreatePayload{
		Label:         "ok",
		WorkspaceRoot: t.TempDir(),
		FreedomLevel:  ipc.FreedomGuarded,
		TTLMinutes:    15,
	}, t.TempDir())
	if err != nil {
		t.Fatalf("Create válido falhou: %v", err)
	}
	origExp := s.ExpiresAt

	neg := -10
	if _, err := mgr.Update(ipc.SessionUpdatePayload{
		SessionID:        s.ID,
		ExtendTTLMinutes: &neg,
	}); err == nil {
		t.Fatal("esperava erro ao atualizar sessão com ExtendTTLMinutes negativo")
	}
	if !s.ExpiresAt.Equal(origExp) {
		t.Fatalf("ExpiresAt não deveria mudar após Update inválido: got=%v want=%v", s.ExpiresAt, origExp)
	}

	zero := 0
	if _, err := mgr.Update(ipc.SessionUpdatePayload{
		SessionID:          s.ID,
		ExtendTTLMinutes:   &zero,
		ExtendTTLUnlimited: true,
	}); err != nil {
		t.Fatalf("Update para ExtendTTLMinutes=0 falhou: %v", err)
	}
	if !s.ExpiresAt.IsZero() {
		t.Fatalf("esperava ExpiresAt zero após estender para 0, obteve %v", s.ExpiresAt)
	}
}

func TestTTLDefault30InCoreWhenOmittedOrZero(t *testing.T) {
	now := time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC)
	mgr := NewManagerWithOptions(Hooks{}, time.Hour, func() time.Time { return now })
	defer mgr.Close()
	for _, ttl := range []int{0} {
		s, err := mgr.Create(ipc.SessionCreatePayload{
			Label: "default", FreedomLevel: ipc.FreedomGuarded, TTLMinutes: ttl,
		}, t.TempDir())
		if err != nil {
			t.Fatalf("Create(TTL=%d sem flag) falhou: %v", ttl, err)
		}
		want := now.Add(DefaultTTLMinutes * time.Minute)
		if !s.ExpiresAt.Equal(want) {
			t.Fatalf("TTL=%d sem flag: got=%v want=%v (padrão 30 no core)", ttl, s.ExpiresAt, want)
		}
	}
	if _, err := mgr.Create(ipc.SessionCreatePayload{
		Label: "conflito", FreedomLevel: ipc.FreedomGuarded, TTLMinutes: 10, TTLUnlimited: true,
	}, t.TempDir()); err == nil {
		t.Fatal("TTL>0 com ttl_unlimited deveria ser rejeitado")
	}
}

func TestExtendTTLZeroWithoutFlagDefaults30(t *testing.T) {
	now := time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC)
	mgr := NewManagerWithOptions(Hooks{}, time.Hour, func() time.Time { return now })
	defer mgr.Close()
	s, err := mgr.Create(ipc.SessionCreatePayload{
		Label: "extend", FreedomLevel: ipc.FreedomGuarded, TTLUnlimited: true,
	}, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	zero := 0
	if _, err := mgr.Update(ipc.SessionUpdatePayload{SessionID: s.ID, ExtendTTLMinutes: &zero}); err != nil {
		t.Fatal(err)
	}
	want := now.Add(DefaultTTLMinutes * time.Minute)
	if !s.ExpiresAt.Equal(want) {
		t.Fatalf("extend 0 sem flag: got=%v want=%v", s.ExpiresAt, want)
	}
}

// DD-12: exec registrado depois do fim da sessão cancela na hora —
// a corrida autorização→TrackExec não deixa processo órfão.
func TestTrackExecAfterKillCancelsImmediately(t *testing.T) {
	m := NewManager(Hooks{})
	defer m.Close()
	sess, err := m.Create(ipc.SessionCreatePayload{
		Label: "dd12", WorkspaceRoot: t.TempDir(), FreedomLevel: ipc.FreedomGuarded, TTLMinutes: 5,
	}, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Kill(sess.ID, "test"); err != nil {
		t.Fatal(err)
	}
	cancelled := false
	sess.TrackExec("late", func() { cancelled = true })
	if !cancelled {
		t.Fatal("TrackExec após Kill deveria cancelar imediatamente")
	}
}
