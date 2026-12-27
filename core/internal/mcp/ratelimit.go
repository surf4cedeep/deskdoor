package mcp

import (
	"net"
	"net/http"
	"sync"
	"time"
)

// Rate limits (janela fixa de 1 minuto):
//   - por token de sessão: 120 POSTs/min
//   - por IP de origem: 600 POSTs/min (soma de tokens)
//   - tentativas com token inválido/expirado: 30/min por IP, depois 429
//     (e sem novo alerta de segurança, para não virar spam no stream)
//
// GET (SSE) e OPTIONS não contam. IP = RemoteAddr (X-Forwarded-For não é
// confiável aqui: quem chama pode forjar).
const (
	maxPostsPerMinute        = 120
	maxPostsPerIPPerMinute   = 600
	maxInvalidPerIPPerMinute = 30
	maxRateWindows           = 10000
)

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

func (rl *rateLimiter) allowKey(key string, limit int, now time.Time) bool {
	rl.mu.Lock()
	defer rl.mu.Unlock()
	w, ok := rl.window[key]
	if !ok || now.Sub(w.start) >= time.Minute {
		if len(rl.window) >= maxRateWindows {
			for k, v := range rl.window {
				if now.Sub(v.start) >= time.Minute {
					delete(rl.window, k)
				}
			}
			if len(rl.window) >= maxRateWindows {
				return false
			}
		}
		rl.window[key] = &rateWindow{start: now, count: 1}
		return true
	}
	w.count++
	return w.count <= limit
}

// allow registra um POST do token; false = acima do teto na janela atual.
func (rl *rateLimiter) allow(token string, now time.Time) bool {
	return rl.allowKey("tok:"+token, maxPostsPerMinute, now)
}

func (rl *rateLimiter) allowIP(ip string, now time.Time) bool {
	return rl.allowKey("ip:"+ip, maxPostsPerIPPerMinute, now)
}

func (rl *rateLimiter) allowInvalid(ip string, now time.Time) bool {
	return rl.allowKey("inv:"+ip, maxInvalidPerIPPerMinute, now)
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil || host == "" {
		return r.RemoteAddr
	}
	return host
}
