package mcp

import (
	"testing"
	"time"
)

func TestRateLimiterPerToken(t *testing.T) {
	rl := newRateLimiter()
	now := time.Now()
	for i := 0; i < maxPostsPerMinute; i++ {
		if !rl.allow("tok-a", now) {
			t.Fatalf("post %d bloqueado antes do teto", i)
		}
	}
	if rl.allow("tok-a", now) {
		t.Fatal("post acima do teto deveria bloquear")
	}
	if !rl.allow("tok-b", now) {
		t.Fatal("outro token não pode ser afetado")
	}
	if !rl.allow("tok-a", now.Add(61*time.Second)) {
		t.Fatal("janela nova deveria liberar")
	}
}
