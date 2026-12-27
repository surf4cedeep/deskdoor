package mcp

import (
	"sync"
	"time"
)

// Rate limit por token de sessão: janela fixa de 1 minuto.
// POSTs acima do teto recebem 429; GET (SSE) e OPTIONS não contam.
const maxPostsPerMinute = 120

type rateLimiter struct {
	mu     sync.Mutex
	window map[string]*rateWindow
}

type rateWindow struct {
	start time.Time
	count int
}

func newRateLimiter() *rateLimiter {
	return &rateLimiter{window: map[string]*rateWindow{}}
}

// allow registra um POST do token; false = acima do teto na janela atual.
func (rl *rateLimiter) allow(token string, now time.Time) bool {
	rl.mu.Lock()
	defer rl.mu.Unlock()
	w, ok := rl.window[token]
	if !ok || now.Sub(w.start) >= time.Minute {
		rl.window[token] = &rateWindow{start: now, count: 1}
		// Limpeza oportunista de janelas velhas.
		for k, v := range rl.window {
			if now.Sub(v.start) >= 2*time.Minute {
				delete(rl.window, k)
			}
		}
		return true
	}
	w.count++
	return w.count <= maxPostsPerMinute
}
