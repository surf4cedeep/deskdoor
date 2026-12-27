package upstream

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strings"
)

type TransportType string

const (
	TransportStdio TransportType = "stdio"
	TransportHTTP  TransportType = "http"
)

var (
	aliasRegexp = regexp.MustCompile(`^[a-z][a-z0-9_-]{1,31}$`)
	envNameRe   = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	headerRe    = regexp.MustCompile(`^[A-Za-z0-9-]+$`)
)

// nativeToolNames são imutáveis e jamais podem ser sobrescritas por tools agregadas.
var nativeToolNames = map[string]struct{}{
	"fs_list":    {},
	"fs_read":    {},
	"fs_write":   {},
	"shell_exec": {},
	"fs_search":  {}, "git_read": {}, "test_run": {}, "blackboard_read": {},
	"blackboard_write": {}, "session_handoff": {}, "fs_glob": {}, "fs_patch": {},
	"fs_manage": {}, "proc_start": {}, "proc_read": {}, "proc_stop": {},
	"fs_read_image": {}, "check_run": {}, "deskdoor_read": {}, "deskdoor_act": {},
}

// reservedAliases bloqueia prefixos que possam confundir o operador ou colidir com o núcleo.
var reservedAliases = map[string]struct{}{
	"deskdoor":   {},
	"native":     {},
	"core":       {},
	"system":     {},
	"internal":   {},
	"admin":      {},
	"root":       {},
	"mcp":        {},
	"fs":         {},
	"shell":      {},
	"fs_list":    {},
	"fs_read":    {},
	"fs_write":   {},
	"shell_exec": {},
	"builtin":    {},
	"local":      {},
	"self":       {},
	"gateway":    {},
	"policy":     {},
	"session":    {},
	"approval":   {},
	"vault":      {},
	"config":     {},
}

var forbiddenAuthHeaders = map[string]struct{}{
	"host":                 {},
	"content-length":       {},
	"transfer-encoding":    {},
	"connection":           {},
	"mcp-session-id":       {},
	"mcp-protocol-version": {},
	"content-type":         {},
	"accept":               {},
}

type StdioConfig struct {
	Command       string            `json:"command"`
	Args          []string          `json:"args,omitempty"`
	CWD           string            `json:"cwd,omitempty"`
	Env           map[string]string `json:"env,omitempty"`
	SecretEnvKeys []string          `json:"secret_env_keys,omitempty"` // apenas nomes; valores só no cofre do SO
}

type HTTPAuthConfig struct {
	Enabled bool   `json:"enabled"`
	Header  string `json:"header,omitempty"` // ex.: "Authorization" ou "X-API-Key"
	Prefix  string `json:"prefix,omitempty"` // ex.: "Bearer " ou ""
	// Valor do segredo NUNCA é gravado aqui — vive exclusivamente no cofre do sistema.
}

type HTTPConfig struct {
	URL  string         `json:"url"`
	Auth HTTPAuthConfig `json:"auth"`
}

type ToolPin struct {
	Name            string          `json:"name"`
	Description     string          `json:"description"`
	InputSchema     json.RawMessage `json:"input_schema"`
	SHA256          string          `json:"sha256"`
	Enabled         bool            `json:"enabled"`
	RequireApproval bool            `json:"require_approval"`
	PinnedAt        string          `json:"pinned_at"`
}

type Upstream struct {
	ID          string        `json:"id"`
	Alias       string        `json:"alias"`
	DisplayName string        `json:"display_name,omitempty"`
	Transport   TransportType `json:"transport"`
	Stdio       *StdioConfig  `json:"stdio,omitempty"`
	HTTP        *HTTPConfig   `json:"http,omitempty"`
	Tools       []ToolPin     `json:"tools"`
	CreatedAt   string        `json:"created_at"`
	UpdatedAt   string        `json:"updated_at"`
}

type LiveTool struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	InputSchema json.RawMessage `json:"inputSchema"`
	SHA256      string          `json:"sha256,omitempty"`
}

type PinDrift struct {
	SessionID       string          `json:"session_id,omitempty"`
	UpstreamID      string          `json:"upstream_id"`
	UpstreamAlias   string          `json:"upstream_alias"`
	ToolName        string          `json:"tool_name"`
	ExposedName     string          `json:"exposed_name"`
	PinnedSHA256    string          `json:"pinned_sha256"`
	LiveSHA256      string          `json:"live_sha256"`
	Diff            string          `json:"diff"`
	LiveDescription string          `json:"live_description"`
	LiveInputSchema json.RawMessage `json:"live_input_schema"`
}

// ToolPinInput representa uma ferramenta configurada pelo dono ao salvar um MCP.
type ToolPinInput struct {
	Name            string          `json:"name"`
	Description     string          `json:"description"`
	InputSchema     json.RawMessage `json:"input_schema"`
	Enabled         bool            `json:"enabled"`
	RequireApproval *bool           `json:"require_approval,omitempty"` // nil => true (padrão aprovar tudo)
}

// SaveUpstreamRequest é o payload IPC de cadastro/edição (segredos entram só aqui e vão direto pro cofre).
type SaveUpstreamRequest struct {
	ID                  string            `json:"id,omitempty"`
	Alias               string            `json:"alias"`
	DisplayName         string            `json:"display_name,omitempty"`
	Transport           TransportType     `json:"transport"`
	Stdio               *StdioConfig      `json:"stdio,omitempty"`
	HTTP                *HTTPConfig       `json:"http,omitempty"`
	AuthSecret          string            `json:"auth_secret,omitempty"`            // só entra, nunca volta
	ClearAuthSecret     bool              `json:"clear_auth_secret,omitempty"`      // limpa segredo remoto do cofre
	SecretEnvValues     map[string]string `json:"secret_env_values,omitempty"`      // só entra, nunca volta
	RemoveSecretEnvKeys []string          `json:"remove_secret_env_keys,omitempty"` // remove chaves secretas
	Tools               []ToolPinInput    `json:"tools"`
}

// UpstreamView é a projeção segura enviada ao frontend — NUNCA contém valores de segredo.
type UpstreamView struct {
	ID            string        `json:"id"`
	Alias         string        `json:"alias"`
	DisplayName   string        `json:"display_name,omitempty"`
	Transport     TransportType `json:"transport"`
	Stdio         *StdioConfig  `json:"stdio,omitempty"`
	HTTP          *HTTPConfig   `json:"http,omitempty"`
	HasAuthSecret bool          `json:"has_auth_secret"`
	Tools         []ToolPinView `json:"tools"`
	EnabledCount  int           `json:"enabled_count"`
	TotalCount    int           `json:"total_count"`
	CreatedAt     string        `json:"created_at"`
	UpdatedAt     string        `json:"updated_at"`
}

type ToolPinView struct {
	Name            string          `json:"name"`
	ExposedName     string          `json:"exposed_name"`
	Description     string          `json:"description"`
	InputSchema     json.RawMessage `json:"input_schema"`
	SHA256          string          `json:"sha256"`
	Enabled         bool            `json:"enabled"`
	RequireApproval bool            `json:"require_approval"`
	PinnedAt        string          `json:"pinned_at"`
}

func AuthSecretKey(upstreamID string) string {
	return "upstream/" + upstreamID + "/auth"
}

func EnvSecretKey(upstreamID, envName string) string {
	return "upstream/" + upstreamID + "/env/" + envName
}

func IsNativeTool(name string) bool {
	_, ok := nativeToolNames[name]
	return ok
}

func ValidateAlias(alias string) error {
	a := strings.TrimSpace(alias)
	if a == "" {
		return errors.New("alias é obrigatório")
	}
	if a != alias {
		return errors.New("alias não pode conter espaços nas extremidades")
	}
	if !aliasRegexp.MatchString(a) {
		return errors.New("alias deve ter 2..32 caracteres: começar com letra minúscula e usar apenas a-z, 0-9, _ ou -")
	}
	if strings.Contains(a, "__") {
		return errors.New("alias não pode conter duplo sublinhado (__)")
	}
	if _, reserved := reservedAliases[strings.ToLower(a)]; reserved {
		return fmt.Errorf("alias %q é reservado pelo DeskDoor e não pode ser usado", a)
	}
	return nil
}

func ExposeToolName(alias, origTool string) (string, error) {
	if err := ValidateAlias(alias); err != nil {
		return "", err
	}
	t := strings.TrimSpace(origTool)
	if t == "" {
		return "", errors.New("nome de ferramenta vazio")
	}
	if strings.ContainsAny(t, "\r\n\x00") {
		return "", errors.New("nome de ferramenta contém caractere inválido")
	}
	exposed := alias + "__" + t
	if IsNativeTool(exposed) {
		return "", fmt.Errorf("ferramenta agregada %q não pode sobrescrever tool nativa", exposed)
	}
	return exposed, nil
}

func SplitExposedToolName(name string) (alias, origTool string, ok bool) {
	if IsNativeTool(name) {
		return "", "", false
	}
	idx := strings.Index(name, "__")
	if idx <= 0 || idx+2 >= len(name) {
		return "", "", false
	}
	alias = name[:idx]
	origTool = name[idx+2:]
	if ValidateAlias(alias) != nil {
		return "", "", false
	}
	return alias, origTool, true
}

func ValidateStdioConfig(cfg *StdioConfig) error {
	if cfg == nil {
		return errors.New("configuração stdio obrigatória")
	}
	if strings.TrimSpace(cfg.Command) == "" {
		return errors.New("comando stdio é obrigatório")
	}
	if strings.ContainsAny(cfg.Command, "\r\n\x00") {
		return errors.New("comando stdio contém caractere de controle")
	}
	for _, a := range cfg.Args {
		if strings.ContainsRune(a, '\x00') {
			return errors.New("argumento stdio contém byte NUL")
		}
	}
	for k, v := range cfg.Env {
		if !envNameRe.MatchString(k) {
			return fmt.Errorf("nome de variável de ambiente inválido: %q", k)
		}
		if strings.ContainsAny(v, "\r\n\x00") {
			return fmt.Errorf("valor inválido para variável de ambiente %q", k)
		}
	}
	for _, k := range cfg.SecretEnvKeys {
		if !envNameRe.MatchString(k) {
			return fmt.Errorf("nome de variável secreta inválido: %q", k)
		}
	}
	return nil
}

func ValidateHTTPConfig(cfg *HTTPConfig) error {
	if cfg == nil {
		return errors.New("configuração HTTP obrigatória")
	}
	rawURL := strings.TrimSpace(cfg.URL)
	if rawURL == "" {
		return errors.New("URL do servidor MCP remoto é obrigatória")
	}
	u, err := url.Parse(rawURL)
	if err != nil || u.Host == "" {
		return errors.New("URL do servidor MCP remoto inválida")
	}
	scheme := strings.ToLower(u.Scheme)
	host := strings.ToLower(u.Hostname())
	isLoopback := host == "127.0.0.1" || host == "localhost" || host == "::1"
	if scheme != "https" && !(scheme == "http" && isLoopback) {
		return errors.New("MCP remoto exige https:// (http:// permitido apenas em loopback local)")
	}
	if u.User != nil {
		return errors.New("credenciais na URL (user:pass@host) não são permitidas; use o campo de autenticação no cofre")
	}

	if cfg.Auth.Enabled {
		hdr := strings.TrimSpace(cfg.Auth.Header)
		if hdr == "" {
			return errors.New("nome do header de autenticação é obrigatório quando auth está ativada")
		}
		if !headerRe.MatchString(hdr) {
			return fmt.Errorf("nome de header HTTP inválido: %q", hdr)
		}
		if _, blocked := forbiddenAuthHeaders[strings.ToLower(hdr)]; blocked {
			return fmt.Errorf("header %q não pode ser usado como header de autenticação", hdr)
		}
		if strings.ContainsAny(cfg.Auth.Prefix, "\r\n\x00") {
			return errors.New("prefixo de autenticação contém caractere inválido")
		}
	}
	return nil
}

func normalizeUniqueSortedKeys(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(in))
	out := make([]string, 0, len(in))
	for _, s := range in {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		if _, ok := seen[s]; ok {
			continue
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}
	sort.Strings(out)
	return out
}
