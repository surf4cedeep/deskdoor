package session

import "testing"

// Regressão: formas perigosas de ferramenta multi-subcomando nunca
// auto-aprovam, mesmo com padrão amplo salvo manualmente. A sugestão
// presa ao subcomando não basta se os argumentos depois dele liberam
// segredo, escrita ou execução arbitrária.
func TestDangerousToolArgsNeverAutoApprove(t *testing.T) {
	cases := []struct{ pattern, command string }{
		{"kubectl get *", "kubectl get secret"},
		{"kubectl get *", "kubectl get secrets -o yaml"},
		{"kubectl get pods *", "kubectl get secret"},
		{"kubectl describe *", "kubectl describe secret x"},
		{"git branch *", "git branch -D feature"},
		{"git branch *", "git branch -m novo"},
		{"git log *", "git log --output=evil.txt"},
		{"docker inspect *", "docker inspect web"},
		{"go build *", "go build -o evil ."},
		{"go test *", "go test -exec=evil ./..."},
		{"go test *", "go test -toolexec=evil ./..."},
		{"cargo test *", "cargo test"},
		{"cargo build *", "cargo build"},
		{"cargo check *", "cargo check"},
	}
	for _, c := range cases {
		if MatchSafeAllowPattern(c.pattern, c.command) {
			t.Errorf("MatchSafeAllowPattern(%q, %q) = true, perigoso auto-aprovou", c.pattern, c.command)
		}
		if IsSafeAllowPattern(c.pattern) && c.pattern != "git branch *" && c.pattern != "git log *" && c.pattern != "go test *" && c.pattern != "kubectl get pods *" {
			t.Errorf("IsSafeAllowPattern(%q) = true, padrão perigoso salvável", c.pattern)
		}
	}
}

// O uso normal continua auto-aprovável: endurecer não pode quebrar
// a allowlist legítima.
func TestSafeToolArgsStillAutoApprove(t *testing.T) {
	cases := []struct{ pattern, command string }{
		{"kubectl get pods *", "kubectl get pods -o wide"},
		{"git status *", "git status --short"},
		{"git log *", "git log --oneline"},
		{"docker ps", "docker ps"},
		{"go test *", "go test ./..."},
		{"go vet *", "go vet ./..."},
	}
	for _, c := range cases {
		if !MatchSafeAllowPattern(c.pattern, c.command) {
			t.Errorf("MatchSafeAllowPattern(%q, %q) = false, uso seguro quebrou", c.pattern, c.command)
		}
	}
}
