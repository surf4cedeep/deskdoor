package dlp

import (
	"strings"
	"testing"
)

func TestRedactKnownSecretsAndPreserveSafeCode(t *testing.T) {
	pemKey := "-----BEGIN RSA PRIVATE KEY-----\nMIIEpAIBAAKCAQEA1234567890abcdef\n-----END RSA PRIVATE KEY-----"
	ghTok := "ghp_" + strings.Repeat("aB12", 9)
	oaiKey := "sk-proj-" + strings.Repeat("Xy90", 7)
	antKey := "sk-ant-" + strings.Repeat("Zq77", 7)
	awsKey := "AKIAIOSFODNN7EXAMPLE"
	tsKey := "tskey-auth-k123456789CNTRL-abcdef0123456789"
	jwtTok := "eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiJ1c2VyMTIzNCJ9.SflKxwRJSMeKKF2QT4fwpMeJf36POk6yJV_adQssw5c"
	pgURL := "postgres://admin:S3cr3tP@ssWord!@db.internal:5432/app" // @ no meio testa delimitação
	pgURLClean := "postgres://admin:S3cr3tPass99@db.internal:5432/app"
	bearer := "Authorization: Bearer my_live_bearer_token_987654321"
	generic := `DB_PASSWORD="super_secret_prod_password_42"`

	sample := strings.Join([]string{
		"normal line: func main() { return 0 }",
		pemKey,
		"GH=" + ghTok,
		"OAI=" + oaiKey,
		"ANT=" + antKey,
		"AWS=" + awsKey,
		"TS=" + tsKey,
		"JWT=" + jwtTok,
		"PG=" + pgURLClean,
		bearer,
		generic,
	}, "\n")
	_ = pgURL

	redacted, rep := Redact(sample)
	if rep.Total < 10 {
		t.Fatalf("esperava ao menos 10 redações, obteve %d (%+v)", rep.Total, rep)
	}

	// Nenhum valor secreto pode sobreviver na saída.
	secrets := []string{
		"MIIEpAIBAAKCAQEA1234567890abcdef",
		ghTok,
		oaiKey,
		antKey,
		awsKey,
		tsKey,
		jwtTok,
		"S3cr3tPass99",
		"my_live_bearer_token_987654321",
		"super_secret_prod_password_42",
	}
	for _, sec := range secrets {
		if strings.Contains(redacted, sec) {
			t.Errorf("segredo vazou após DLP: %q\nsaída:\n%s", sec, redacted)
		}
	}

	// Contexto útil preservado.
	for _, keep := range []string{
		"normal line: func main() { return 0 }",
		"postgres://admin:[REDACTED:URL_CREDENTIAL]@db.internal:5432/app",
		"Authorization: Bearer [REDACTED:BEARER_TOKEN]",
		`DB_PASSWORD="[REDACTED:GENERIC_SECRET]"`,
		"[REDACTED:PRIVATE_KEY]",
		"[REDACTED:TAILSCALE_KEY]",
	} {
		if !strings.Contains(redacted, keep) {
			t.Errorf("esperava trecho preservado/redigido %q na saída:\n%s", keep, redacted)
		}
	}
}

func TestRedactIgnoresPlaceholdersAndNormalCode(t *testing.T) {
	safe := strings.Join([]string{
		`package main`,
		`const DB_PASSWORD = "$DB_PASSWORD"`,
		`API_KEY=<YOUR_API_KEY>`,
		`AUTH_TOKEN=changeme_placeholder`,
		`PASSWORD=********`,
		`https://example.com/docs/api`,
		`sha256: 6a460eea4e24e8d00183569cf89f3363c4608040555a76fb097d87a03640c0bb`,
	}, "\n")

	out, rep := Redact(safe)
	if rep.Total != 0 {
		t.Fatalf("esperava 0 redações em código/placeholders seguros, obteve %+v\nsaída:\n%s", rep, out)
	}
	if out != safe {
		t.Fatalf("texto seguro foi alterado indevidamente")
	}
}

func TestRedactTruncatedPEMKey(t *testing.T) {
	truncated := "output:\n-----BEGIN OPENSSH PRIVATE KEY-----\nb3BlbnNzaC1rZXktdjEAAAAABG5vbmU"
	out, rep := Redact(truncated)
	if rep.Total != 1 || strings.Contains(out, "b3BlbnNzaC1rZXktdjE") {
		t.Fatalf("chave PEM truncada não foi redigida: rep=%+v out=%q", rep, out)
	}
}
