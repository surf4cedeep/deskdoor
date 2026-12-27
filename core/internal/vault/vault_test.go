package vault

import (
	"errors"
	"strings"
	"testing"
)

func TestUnavailableVaultFailsClosed(t *testing.T) {
	v := &UnavailableVault{Reason: "sem chaveiro Secret Service"}
	if err := v.Available(); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("esperava ErrUnavailable, obteve %v", err)
	}
	if err := v.Set("k", []byte("v")); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("Set deveria falhar fechado com ErrUnavailable, obteve %v", err)
	}
	if _, err := v.Get("k"); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("Get deveria falhar fechado com ErrUnavailable, obteve %v", err)
	}
	if err := v.Delete("k"); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("Delete deveria falhar fechado com ErrUnavailable, obteve %v", err)
	}
}

func TestRedactorScrubsSecretsWithoutPartialLeak(t *testing.T) {
	r := NewRedactor()
	r.Add([]byte("tok_short_1234"))
	r.Add([]byte("tok_short_1234_extended_secret"))

	in := "erro chamando upstream com header Bearer tok_short_1234_extended_secret e backup tok_short_1234"
	out := r.Scrub(in)
	if strings.Contains(out, "tok_short_1234") || strings.Contains(out, "extended_secret") {
		t.Fatalf("segredo vazou após redação: %q", out)
	}
	if strings.Count(out, "[SEGREDO_REDIGIDO]") != 2 {
		t.Fatalf("esperava 2 redações, obteve: %q", out)
	}
}

func TestValidateKeyRejectsInvalid(t *testing.T) {
	for _, bad := range []string{"", "com espaco", "linha\nnova", "tab\taqui"} {
		if err := ValidateKey(bad); !errors.Is(err, ErrInvalidKey) {
			t.Fatalf("esperava ErrInvalidKey para %q, obteve %v", bad, err)
		}
	}
	if err := ValidateKey("upstream/up_123/env/GITHUB_TOKEN"); err != nil {
		t.Fatalf("chave válida rejeitada: %v", err)
	}
}
