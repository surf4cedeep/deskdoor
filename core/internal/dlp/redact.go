package dlp

import (
	"fmt"
	"regexp"
	"strings"
)

// Hit resume quantas ocorrências de uma regra de DLP foram redigidas (sem guardar o segredo).
type Hit struct {
	Rule  string
	Count int
}

// Report consolida o resultado de uma passagem de redação DLP.
type Report struct {
	Total int
	Hits  []Hit
}

// Summary retorna uma marcação curta (ex.: "DLP: 2 redigido(s) [GITHUB_TOKEN, URL_CREDENTIAL]")
// ou string vazia quando nada foi redigido.
func (r Report) Summary() string {
	if r.Total == 0 {
		return ""
	}
	names := make([]string, 0, len(r.Hits))
	for _, h := range r.Hits {
		names = append(names, h.Rule)
	}
	return fmt.Sprintf("DLP: %d redigido(s) [%s]", r.Total, strings.Join(names, ", "))
}

type rule struct {
	name string
	re   *regexp.Regexp
	fn   func(match string) (string, bool)
}

var (
	// Blocos PEM completos ou truncados no limite de saída.
	rePEMBlock = regexp.MustCompile(`(?s)-----BEGIN [A-Z0-9 ]*PRIVATE KEY(?: BLOCK)?-----.*?-----END [A-Z0-9 ]*PRIVATE KEY(?: BLOCK)?-----`)
	rePEMOpen  = regexp.MustCompile(`(?s)-----BEGIN [A-Z0-9 ]*PRIVATE KEY(?: BLOCK)?-----.*$`)

	// Provedores / tokens de formato reconhecível.
	reAWSKey       = regexp.MustCompile(`\b(?:A3T[A-Z0-9]|AKIA|ASIA|AGPA|AIDA|AROA|AIPA|ANPA|ANVA)[A-Z0-9]{16}\b`)
	reGitHubToken  = regexp.MustCompile(`\b(?:gh[pousr]_[A-Za-z0-9_]{30,}|github_pat_[A-Za-z0-9_]{22,})\b`)
	reAnthropicKey = regexp.MustCompile(`\bsk-ant-[A-Za-z0-9_-]{20,}\b`)
	reOpenAIKey    = regexp.MustCompile(`\bsk-(?:proj-|svcacct-|admin-)?[A-Za-z0-9_-]{20,}\b`)
	reGoogleAPIKey = regexp.MustCompile(`\bAIza[0-9A-Za-z\-_]{35}\b`)
	reSlackToken   = regexp.MustCompile(`\bxox[baprs]-[0-9A-Za-z-]{10,}\b`)
	reStripeKey    = regexp.MustCompile(`\b(?:sk|rk)_(?:live|test)_[0-9A-Za-z]{20,}\b`)
	reTailscaleKey = regexp.MustCompile(`\btskey-(?:auth|api|client)-[A-Za-z0-9_-]{10,}\b`)
	reJWT          = regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{10,}\.eyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\b`)
	reDeskDoorTok  = regexp.MustCompile(`\bdd_[0-9a-f]{48}\b`)
	reGitLabTok    = regexp.MustCompile(`\bglpat-[A-Za-z0-9_-]{20,}\b`)
	reNPMToken     = regexp.MustCompile(`\bnpm_[A-Za-z0-9]{36}\b`)
	reGroqKey      = regexp.MustCompile(`\bgsk_[A-Za-z0-9]{20,}\b`)
	reXAIKey       = regexp.MustCompile(`\bxai-[A-Za-z0-9]{20,}\b`)
	reHFToken      = regexp.MustCompile(`\bhf_[A-Za-z0-9]{20,}\b`)
	reSupabaseKey  = regexp.MustCompile(`\bsbp_[A-Za-z0-9]{20,}\b`)
	reSendGridKey  = regexp.MustCompile(`\bSG\.[A-Za-z0-9_-]{16,}\.[A-Za-z0-9_-]{16,}\b`)
	reTelegramTok  = regexp.MustCompile(`\b[0-9]{8,10}:[A-Za-z0-9_-]{35}\b`)
	reAgeSecret    = regexp.MustCompile(`\bAGE-SECRET-KEY-1[A-Z0-9]{20,}\b`)
	rePasswordHash = regexp.MustCompile(`\$(?:2[aby]\$[0-9]{2}\$[./A-Za-z0-9]{53}|argon2(?:id|i|d)\$[A-Za-z0-9+/=$,.-]{20,}|[56]\$[A-Za-z0-9./$]{10,})`)
	reAPIKeyHeader = regexp.MustCompile(`(?i)((?:X-Api-Key|X-Auth-Token|Api-Key)\s*[:=]\s*)([^\s"'` + "`" + `;,]{8,})`)

	// Headers Authorization: Bearer / Basic / Token
	reAuthHeader = regexp.MustCompile("(?i)(Authorization\\s*[:=]\\s*(?:Bearer|Basic|Token)\\s+)([^\\s\"'`;,]{8,})")

	// Credenciais embutidas em URLs (postgres://user:pass@host, https://user:token@host, redis://:pass@host)
	reURLCred = regexp.MustCompile("([a-zA-Z][a-zA-Z0-9+.-]{1,15}://[^/\\s:@\"'`]*:)([^/\\s@\"'`]{3,})(@)")

	// Atribuições explícitas de segredo (env, INI, YAML, JSON)
	reGenericAssign = regexp.MustCompile(
		"(?i)([\"']?(?:[A-Z0-9_.-]*(?:API_KEY|APIKEY|API_SECRET|SECRET_KEY|SECRET_ACCESS_KEY|SECRETACCESSKEY|AWS_SECRET_ACCESS_KEY|ACCESS_TOKEN|AUTH_TOKEN|REFRESH_TOKEN|PRIVATE_KEY|PRIVATE_TOKEN|CLIENT_SECRET|SESSION_SECRET|JWT_SECRET|WEBHOOK_SECRET|ENCRYPTION_KEY|SIGNING_KEY|DB_PASSWORD|DATABASE_PASSWORD|PASSWORD|PASSWD|SECRET|TOKEN))[\"']?\\s*[:=]\\s*[\"']?)([^\\s\"'`,;\\)\\]}]{8,})([\"']?)",
	)
)

// isPlaceholderValue é estrito (DD-10): só valores que são
// placeholder por inteiro escapam. Substring não basta — um segredo
// real contendo "example"/"true"/"dummy" no meio era liberado, e
// qualquer valor começando com "$" escapava, incluindo hash bcrypt
// ($2b$...) e argon2 ($argon2id$...).
var placeholderExact = map[string]bool{
	"changeme": true, "change-me": true, "change_me": true,
	"example": true, "placeholder": true, "redacted": true,
	"dummy": true, "not_set": true, "not-set": true,
	"undefined": true, "null": true, "none": true,
	"false": true, "true": true, "todo": true,
	"localhost": true, "127.0.0.1": true,
	"your-key-here": true, "your_key_here": true,
	"replace-me": true, "replace_me": true,
	"insert-here": true, "xxx": true, "xxxx": true,
}

var (
	// $VAR ou ${VAR} por inteiro = referência, não segredo.
	reEnvRef = regexp.MustCompile(`^\$\{?[A-Za-z_][A-Za-z0-9_]*\}?$`)
	// {{ VAR }} por inteiro = template.
	reTemplateRef = regexp.MustCompile(`^\{\{[^}]*\}\}$`)
)

func isPlaceholderValue(val string) bool {
	if strings.HasPrefix(val, "[REDACTED:") {
		return true
	}
	if reEnvRef.MatchString(val) || reTemplateRef.MatchString(val) {
		return true
	}
	if strings.HasPrefix(val, "<") && strings.HasSuffix(val, ">") && len(val) > 2 {
		return true
	}
	low := strings.ToLower(val)
	if placeholderExact[low] {
		return true
	}
	// Convenções de placeholder como prefixo do valor inteiro.
	for _, p := range []string{"your_", "your-", "example_", "example-", "placeholder_", "placeholder-", "changeme_", "changeme-"} {
		if strings.HasPrefix(low, p) {
			return true
		}
	}
	// Somente asteriscos/pontos/traços (já mascarado)
	trimmedMask := strings.Trim(val, "*•.-_xX")
	return trimmedMask == ""
}

var defaultRules = []rule{
	{
		name: "PRIVATE_KEY",
		re:   rePEMBlock,
		fn:   func(_ string) (string, bool) { return "[REDACTED:PRIVATE_KEY]", true },
	},
	{
		name: "PRIVATE_KEY",
		re:   rePEMOpen,
		fn:   func(_ string) (string, bool) { return "[REDACTED:PRIVATE_KEY]", true },
	},
	{
		name: "TAILSCALE_KEY",
		re:   reTailscaleKey,
		fn:   func(_ string) (string, bool) { return "[REDACTED:TAILSCALE_KEY]", true },
	},
	{
		name: "AWS_ACCESS_KEY",
		re:   reAWSKey,
		fn:   func(_ string) (string, bool) { return "[REDACTED:AWS_ACCESS_KEY]", true },
	},
	{
		name: "GITHUB_TOKEN",
		re:   reGitHubToken,
		fn:   func(_ string) (string, bool) { return "[REDACTED:GITHUB_TOKEN]", true },
	},
	{
		name: "ANTHROPIC_KEY",
		re:   reAnthropicKey,
		fn:   func(_ string) (string, bool) { return "[REDACTED:ANTHROPIC_KEY]", true },
	},
	{
		name: "OPENAI_KEY",
		re:   reOpenAIKey,
		fn:   func(_ string) (string, bool) { return "[REDACTED:OPENAI_KEY]", true },
	},
	{
		name: "GOOGLE_API_KEY",
		re:   reGoogleAPIKey,
		fn:   func(_ string) (string, bool) { return "[REDACTED:GOOGLE_API_KEY]", true },
	},
	{
		name: "SLACK_TOKEN",
		re:   reSlackToken,
		fn:   func(_ string) (string, bool) { return "[REDACTED:SLACK_TOKEN]", true },
	},
	{
		name: "STRIPE_KEY",
		re:   reStripeKey,
		fn:   func(_ string) (string, bool) { return "[REDACTED:STRIPE_KEY]", true },
	},
	{
		name: "JWT",
		re:   reJWT,
		fn:   func(_ string) (string, bool) { return "[REDACTED:JWT]", true },
	},
	{
		name: "DESKDOOR_TOKEN",
		re:   reDeskDoorTok,
		fn:   func(_ string) (string, bool) { return "[REDACTED:DESKDOOR_TOKEN]", true },
	},
	{
		name: "GITLAB_TOKEN",
		re:   reGitLabTok,
		fn:   func(_ string) (string, bool) { return "[REDACTED:GITLAB_TOKEN]", true },
	},
	{
		name: "NPM_TOKEN",
		re:   reNPMToken,
		fn:   func(_ string) (string, bool) { return "[REDACTED:NPM_TOKEN]", true },
	},
	{
		name: "GROQ_KEY",
		re:   reGroqKey,
		fn:   func(_ string) (string, bool) { return "[REDACTED:GROQ_KEY]", true },
	},
	{
		name: "XAI_KEY",
		re:   reXAIKey,
		fn:   func(_ string) (string, bool) { return "[REDACTED:XAI_KEY]", true },
	},
	{
		name: "HF_TOKEN",
		re:   reHFToken,
		fn:   func(_ string) (string, bool) { return "[REDACTED:HF_TOKEN]", true },
	},
	{
		name: "SUPABASE_KEY",
		re:   reSupabaseKey,
		fn:   func(_ string) (string, bool) { return "[REDACTED:SUPABASE_KEY]", true },
	},
	{
		name: "SENDGRID_KEY",
		re:   reSendGridKey,
		fn:   func(_ string) (string, bool) { return "[REDACTED:SENDGRID_KEY]", true },
	},
	{
		name: "TELEGRAM_TOKEN",
		re:   reTelegramTok,
		fn:   func(_ string) (string, bool) { return "[REDACTED:TELEGRAM_TOKEN]", true },
	},
	{
		name: "AGE_SECRET_KEY",
		re:   reAgeSecret,
		fn:   func(_ string) (string, bool) { return "[REDACTED:AGE_SECRET_KEY]", true },
	},
	{
		name: "PASSWORD_HASH",
		re:   rePasswordHash,
		fn:   func(_ string) (string, bool) { return "[REDACTED:PASSWORD_HASH]", true },
	},
	{
		name: "API_KEY_HEADER",
		re:   reAPIKeyHeader,
		fn: func(m string) (string, bool) {
			sub := reAPIKeyHeader.FindStringSubmatch(m)
			if len(sub) != 3 || isPlaceholderValue(sub[2]) {
				return m, false
			}
			return sub[1] + "[REDACTED:API_KEY_HEADER]", true
		},
	},
	{
		name: "BEARER_TOKEN",
		re:   reAuthHeader,
		fn: func(m string) (string, bool) {
			sub := reAuthHeader.FindStringSubmatch(m)
			if len(sub) != 3 || isPlaceholderValue(sub[2]) {
				return m, false
			}
			return sub[1] + "[REDACTED:BEARER_TOKEN]", true
		},
	},
	{
		name: "URL_CREDENTIAL",
		re:   reURLCred,
		fn: func(m string) (string, bool) {
			sub := reURLCred.FindStringSubmatch(m)
			if len(sub) != 4 || isPlaceholderValue(sub[2]) {
				return m, false
			}
			return sub[1] + "[REDACTED:URL_CREDENTIAL]" + sub[3], true
		},
	},
	{
		name: "GENERIC_SECRET",
		re:   reGenericAssign,
		fn: func(m string) (string, bool) {
			sub := reGenericAssign.FindStringSubmatch(m)
			if len(sub) != 4 || isPlaceholderValue(sub[2]) {
				return m, false
			}
			return sub[1] + "[REDACTED:GENERIC_SECRET]" + sub[3], true
		},
	},
}

// Redact aplica todas as regras de DLP em text, substituindo segredos por [REDACTED:<REGRA>].
func Redact(text string) (string, Report) {
	if text == "" {
		return "", Report{}
	}
	out := text
	counts := make(map[string]int)
	order := make([]string, 0, 4)

	for _, r := range defaultRules {
		out = r.re.ReplaceAllStringFunc(out, func(match string) string {
			repl, changed := r.fn(match)
			if !changed {
				return match
			}
			if counts[r.name] == 0 {
				order = append(order, r.name)
			}
			counts[r.name]++
			return repl
		})
	}

	if len(order) == 0 {
		return out, Report{}
	}
	rep := Report{Hits: make([]Hit, 0, len(order))}
	for _, name := range order {
		c := counts[name]
		rep.Total += c
		rep.Hits = append(rep.Hits, Hit{Rule: name, Count: c})
	}
	return out, rep
}

// Merge soma relatórios de DLP de múltiplos campos (ex.: stdout + stderr).
func Merge(reports ...Report) Report {
	counts := make(map[string]int)
	order := make([]string, 0, 4)
	for _, r := range reports {
		for _, h := range r.Hits {
			if counts[h.Rule] == 0 {
				order = append(order, h.Rule)
			}
			counts[h.Rule] += h.Count
		}
	}
	if len(order) == 0 {
		return Report{}
	}
	out := Report{Hits: make([]Hit, 0, len(order))}
	for _, name := range order {
		c := counts[name]
		out.Total += c
		out.Hits = append(out.Hits, Hit{Rule: name, Count: c})
	}
	return out
}
