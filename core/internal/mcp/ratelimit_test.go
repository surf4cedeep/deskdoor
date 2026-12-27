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

func TestRateLimiterIPAndInvalid(t *testing.T) {
	rl := newRateLimiter()
	now := time.Now()
	for i := 0; i < maxInvalidPerIPPerMinute; i++ {
		if !rl.allowInvalid("1.2.3.4", now) {
			t.Fatalf("tentativa inválida %d bloqueada antes do teto", i)
		}
	}
	if rl.allowInvalid("1.2.3.4", now) {
		t.Fatal("token inválido acima do teto deveria bloquear (429)")
	}
	if !rl.allowInvalid("5.6.7.8", now) {
		t.Fatal("outro IP não pode ser afetado")
	}
	if !rl.allowIP("1.2.3.4", now) {
		t.Fatal("limite de IP válido é separado do de inválidos")
	}
	for i := 0; i < maxPostsPerIPPerMinute; i++ {
		rl.allowIP("9.9.9.9", now)
	}
	if rl.allowIP("9.9.9.9", now) {
		t.Fatal("IP acima do teto deveria bloquear")
	}
}
