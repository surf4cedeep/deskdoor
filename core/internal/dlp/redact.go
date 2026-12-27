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
	rePEMBlock = regexp.MustCompile(`(?s)-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----.*?-----END [A-Z0-9 ]*PRIVATE KEY-----`)
	rePEMOpen  = regexp.MustCompile(`(?s)-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----.*$`)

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

	// Headers Authorization: Bearer / Basic / Token
	reAuthHeader = regexp.MustCompile("(?i)(Authorization\\s*[:=]\\s*(?:Bearer|Basic|Token)\\s+)([^\\s\"'`;,]{8,})")

	// Credenciais embutidas em URLs (postgres://user:pass@host, https://user:token@host, redis://:pass@host)
	reURLCred = regexp.MustCompile("([a-zA-Z][a-zA-Z0-9+.-]{1,15}://[^/\\s:@\"'`]*:)([^/\\s@\"'`]{3,})(@)")

	// Atribuições explícitas de segredo (env, INI, YAML, JSON)
	reGenericAssign = regexp.MustCompile(
		"(?i)([\"']?(?:[A-Z0-9_.-]*(?:API_KEY|API_SECRET|SECRET_KEY|AWS_SECRET_ACCESS_KEY|ACCESS_TOKEN|AUTH_TOKEN|REFRESH_TOKEN|PRIVATE_KEY|CLIENT_SECRET|DB_PASSWORD|DATABASE_PASSWORD|PASSWORD|PASSWD))[\"']?\\s*[:=]\\s*[\"']?)([^\\s\"'`,;\\)\\]}]{8,})([\"']?)",
	)
)

func isPlaceholderValue(val string) bool {
	if strings.HasPrefix(val, "[REDACTED:") {
		return true
	}
	if strings.HasPrefix(val, "$") || strings.HasPrefix(val, "${") || strings.HasPrefix(val, "{{") {
		return true
	}
	if strings.HasPrefix(val, "<") && strings.HasSuffix(val, ">") {
		return true
	}
	low := strings.ToLower(val)
	for _, p := range []string{
		"changeme", "change_me", "example", "placeholder", "your_", "my_secret",
		"redacted", "dummy", "not_set", "undefined", "null", "none", "false", "true",
		"localhost", "127.0.0.1",
	} {
		if strings.Contains(low, p) {
			return true
		}
	}
	// Somente asteriscos/pontos/traços (já mascarado)
	trimmedMask := strings.Trim(val, "*•.-_")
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
