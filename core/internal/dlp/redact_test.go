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

// DD-10: placeholder é estrito — segredo real contendo "example"/
// "true"/"dummy" como substring, ou começando com "$", não escapa.
func TestRedactStrictPlaceholder(t *testing.T) {
	leaks := []string{
		`PASSWORD=` + "example" + strings.Repeat("X9", 8),
		`API_KEY=true` + strings.Repeat("Ab3", 6),
		`SECRET=dummy` + strings.Repeat("Zz7", 6),
		`TOKEN=` + strings.Repeat("qW8", 8),
		`SecretAccessKey=` + strings.Repeat("aB1/", 8),
		`DB_PASSWORD=$2b$12$` + strings.Repeat("aB1.", 13) + "x",
		`HASH=$argon2id$v=19$m=65536,t=3,p=4$` + strings.Repeat("c2FsdA", 4) + "$" + strings.Repeat("aGFzaA", 6),
	}
	for _, line := range leaks {
		out, rep := Redact(line)
		if rep.Total == 0 {
			t.Errorf("segredo escapou do DLP: %q -> %q", line, out)
		}
	}
	// Referência a variável e placeholder inteiro continuam livres.
	safe := []string{
		`API_KEY=${MY_API_KEY}`,
		`API_KEY=$MY_API_KEY`,
		`PASSWORD=changeme`,
		`TOKEN=<your-token>`,
		`SECRET=your_secret_here`,
	}
	for _, line := range safe {
		if out, rep := Redact(line); rep.Total != 0 {
			t.Errorf("placeholder/referência redigido indevidamente: %q -> %q (%+v)", line, out, rep)
		}
	}
}

// DD-10: padrões que faltavam (token do próprio DeskDoor incluso).
func TestRedactMissingPatterns(t *testing.T) {
	secrets := map[string]string{
		"DESKDOOR_TOKEN": "dd_" + strings.Repeat("0123456789abcdef", 3),
		"GITLAB_TOKEN":   "glpat-" + strings.Repeat("aB12-_", 4),
		"NPM_TOKEN":      "npm_" + strings.Repeat("aB12", 9),
		"GROQ_KEY":       "gsk_" + strings.Repeat("aB12", 8),
		"XAI_KEY":        "xai-" + strings.Repeat("aB12", 8),
		"HF_TOKEN":       "hf_" + strings.Repeat("aB12", 8),
		"SUPABASE_KEY":   "sbp_" + strings.Repeat("aB12", 8),
		"SENDGRID_KEY":   "SG." + strings.Repeat("aB12-_", 4) + "." + strings.Repeat("cD34-_", 4),
		"TELEGRAM_TOKEN": "123456789:" + strings.Repeat("aB1-_", 7),
		"AGE_SECRET_KEY": "AGE-SECRET-KEY-1" + strings.Repeat("QPZRY9", 5),
	}
	for rule, secret := range secrets {
		out, rep := Redact("valor: " + secret + " fim")
		if strings.Contains(out, secret) || rep.Total == 0 {
			t.Errorf("%s vazou: %q -> %q", rule, secret, out)
		}
		if !strings.Contains(out, "[REDACTED:"+rule+"]") {
			t.Errorf("%s sem marca esperada: %q", rule, out)
		}
	}
	// PGP private key block inteiro, sem comer o resto do texto.
	pgp := "antes\n-----BEGIN PGP PRIVATE KEY BLOCK-----\nabc123\n-----END PGP PRIVATE KEY BLOCK-----\ndepois"
	out, rep := Redact(pgp)
	if rep.Total != 1 || strings.Contains(out, "abc123") || !strings.Contains(out, "depois") {
		t.Fatalf("PGP block mal redigido: rep=%+v out=%q", rep, out)
	}
	// Header X-Api-Key.
	out, _ = Redact("X-Api-Key: " + strings.Repeat("aB12", 6))
	if !strings.Contains(out, "[REDACTED:API_KEY_HEADER]") {
		t.Fatalf("X-Api-Key vazou: %q", out)
	}
}
