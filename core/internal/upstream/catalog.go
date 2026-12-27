package upstream

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"deskdoor/core/internal/vault"
)

const catalogFileName = "upstreams.json"

type catalogFile struct {
	Version   int         `json:"version"`
	Upstreams []*Upstream `json:"upstreams"`
}

// Catalog gerencia o catálogo persistido (upstreams.json 0600) e integra segredos
// exclusivamente via cofre do sistema (vault.Vault), jamais gravando segredos no JSON.
type Catalog struct {
	mu        sync.RWMutex
	path      string
	vault     vault.Vault
	upstreams map[string]*Upstream
	nowFn     func() time.Time
}

func NewCatalog(configDir string, v vault.Vault) (*Catalog, error) {
	if configDir == "" {
		var err error
		configDir, err = vault.DefaultConfigDir()
		if err != nil {
			return nil, err
		}
	}
	if v == nil {
		var err error
		v, err = vault.NewSystemVault(configDir)
		if err != nil {
			return nil, err
		}
	}
	if err := os.MkdirAll(configDir, 0o700); err != nil {
		return nil, err
	}
	c := &Catalog{
		path:      filepath.Join(configDir, catalogFileName),
		vault:     v,
		upstreams: make(map[string]*Upstream),
		nowFn:     time.Now,
	}
	if err := c.Load(); err != nil {
		return nil, err
	}
	return c, nil
}

func (c *Catalog) FilePath() string   { return c.path }
func (c *Catalog) Vault() vault.Vault { return c.vault }

func (c *Catalog) VaultStatus() (backend string, available bool, errMsg string) {
	if c.vault == nil {
		return "none", false, vault.ErrUnavailable.Error()
	}
	backend = c.vault.BackendName()
	if err := c.vault.Available(); err != nil {
		return backend, false, err.Error()
	}
	return backend, true, ""
}

func (c *Catalog) Load() error {
	c.mu.Lock()
	defer c.mu.Unlock()

	raw, err := os.ReadFile(c.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			c.upstreams = make(map[string]*Upstream)
			return nil
		}
		return err
	}
	if len(strings.TrimSpace(string(raw))) == 0 {
		c.upstreams = make(map[string]*Upstream)
		return nil
	}

	var cf catalogFile
	if err := json.Unmarshal(raw, &cf); err != nil {
		return fmt.Errorf("falha ao carregar %s: %w", catalogFileName, err)
	}
	loaded := make(map[string]*Upstream, len(cf.Upstreams))
	for _, u := range cf.Upstreams {
		if u == nil || u.ID == "" {
			continue
		}
		loaded[u.ID] = cloneUpstream(u)
	}
	c.upstreams = loaded
	return nil
}

func (c *Catalog) List() []*Upstream {
	c.mu.RLock()
	defer c.mu.RUnlock()

	out := make([]*Upstream, 0, len(c.upstreams))
	for _, u := range c.upstreams {
		out = append(out, cloneUpstream(u))
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].Alias < out[j].Alias
	})
	return out
}

func (c *Catalog) Get(id string) (*Upstream, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	u, ok := c.upstreams[id]
	if !ok {
		return nil, false
	}
	return cloneUpstream(u), true
}

func (c *Catalog) GetByAlias(alias string) (*Upstream, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	for _, u := range c.upstreams {
		if u.Alias == alias {
			return cloneUpstream(u), true
		}
	}
	return nil, false
}

// Save valida, grava segredos no cofre do sistema (fail-closed) e persiste upstreams.json (0600).
func (c *Catalog) Save(req SaveUpstreamRequest) (*Upstream, error) {
	if err := ValidateAlias(req.Alias); err != nil {
		return nil, err
	}
	if req.Transport != TransportStdio && req.Transport != TransportHTTP {
		return nil, fmt.Errorf("transporte inválido: %q (use stdio ou http)", req.Transport)
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	var existing *Upstream
	id := strings.TrimSpace(req.ID)
	if id != "" {
		var ok bool
		existing, ok = c.upstreams[id]
		if !ok {
			return nil, fmt.Errorf("MCP %s não encontrado", id)
		}
	} else {
		id = "up_" + randHex(6)
	}

	// Alias único no catálogo.
	for _, other := range c.upstreams {
		if other.ID != id && other.Alias == req.Alias {
			return nil, fmt.Errorf("já existe um MCP cadastrado com o alias %q", req.Alias)
		}
	}

	nowStr := c.nowFn().UTC().Format(time.RFC3339)

	u := &Upstream{
		ID:          id,
		Alias:       req.Alias,
		DisplayName: strings.TrimSpace(req.DisplayName),
		Transport:   req.Transport,
		CreatedAt:   nowStr,
		UpdatedAt:   nowStr,
	}
	if existing != nil && existing.CreatedAt != "" {
		u.CreatedAt = existing.CreatedAt
	}

	// Config por transporte + gestão fail-closed de segredos no cofre do sistema.
	switch req.Transport {
	case TransportStdio:
		if req.Stdio == nil {
			return nil, errors.New("configuração stdio é obrigatória")
		}
		sc := &StdioConfig{
			Command: strings.TrimSpace(req.Stdio.Command),
			Args:    append([]string(nil), req.Stdio.Args...),
			CWD:     strings.TrimSpace(req.Stdio.CWD),
			Env:     make(map[string]string, len(req.Stdio.Env)),
		}
		for k, v := range req.Stdio.Env {
			sc.Env[k] = v
		}

		// Monta conjunto final de chaves secretas de ambiente.
		secretSet := make(map[string]struct{})
		if existing != nil && existing.Stdio != nil {
			for _, k := range existing.Stdio.SecretEnvKeys {
				secretSet[k] = struct{}{}
			}
		}
		for _, k := range req.Stdio.SecretEnvKeys {
			k = strings.TrimSpace(k)
			if k != "" {
				secretSet[k] = struct{}{}
			}
		}
		for _, rm := range req.RemoveSecretEnvKeys {
			delete(secretSet, strings.TrimSpace(rm))
		}
		for k := range req.SecretEnvValues {
			k = strings.TrimSpace(k)
			if k != "" {
				secretSet[k] = struct{}{}
			}
		}
		// Garante que nenhuma chave secreta fique também no Env em texto claro.
		for k := range secretSet {
			delete(sc.Env, k)
		}
		keys := make([]string, 0, len(secretSet))
		for k := range secretSet {
			keys = append(keys, k)
		}
		sc.SecretEnvKeys = normalizeUniqueSortedKeys(keys)

		if err := ValidateStdioConfig(sc); err != nil {
			return nil, err
		}

		// Persiste segredos no cofre (fail-closed: se o cofre falhar, aborta o Save inteiro).
		if len(req.SecretEnvValues) > 0 || len(req.RemoveSecretEnvKeys) > 0 {
			if c.vault == nil {
				return nil, vault.ErrUnavailable
			}
		}
		for k, val := range req.SecretEnvValues {
			k = strings.TrimSpace(k)
			if !envNameRe.MatchString(k) {
				return nil, fmt.Errorf("nome de variável secreta inválido: %q", k)
			}
			secBytes := []byte(val)
			err := c.vault.Set(EnvSecretKey(id, k), secBytes)
			vault.ZeroBytes(secBytes)
			if err != nil {
				return nil, fmt.Errorf("falha gravando segredo %s no cofre: %w", k, err)
			}
		}
		for _, rm := range req.RemoveSecretEnvKeys {
			rm = strings.TrimSpace(rm)
			if rm != "" && c.vault != nil {
				if err := c.vault.Delete(EnvSecretKey(id, rm)); err != nil && !errors.Is(err, vault.ErrNotFound) {
					return nil, fmt.Errorf("falha removendo segredo %s do cofre: %w", rm, err)
				}
			}
		}
		u.Stdio = sc

	case TransportHTTP:
		if req.HTTP == nil {
			return nil, errors.New("configuração HTTP é obrigatória")
		}
		hc := &HTTPConfig{
			URL: strings.TrimSpace(req.HTTP.URL),
			Auth: HTTPAuthConfig{
				Enabled: req.HTTP.Auth.Enabled,
				Header:  strings.TrimSpace(req.HTTP.Auth.Header),
				Prefix:  req.HTTP.Auth.Prefix,
			},
		}
		if err := ValidateHTTPConfig(hc); err != nil {
			return nil, err
		}

		if req.ClearAuthSecret || !hc.Auth.Enabled {
			if c.vault != nil {
				_ = c.vault.Delete(AuthSecretKey(id))
			}
		}
		if hc.Auth.Enabled {
			if req.AuthSecret != "" {
				if c.vault == nil {
					return nil, vault.ErrUnavailable
				}
				secBytes := []byte(req.AuthSecret)
				err := c.vault.Set(AuthSecretKey(id), secBytes)
				vault.ZeroBytes(secBytes)
				if err != nil {
					return nil, fmt.Errorf("falha gravando credencial remota no cofre: %w", err)
				}
			} else {
				// Precisa já existir segredo salvo no cofre se Auth está habilitada sem novo segredo.
				if c.vault == nil {
					return nil, vault.ErrUnavailable
				}
				has, err := c.vault.Has(AuthSecretKey(id))
				if err != nil {
					return nil, fmt.Errorf("falha verificando cofre do sistema: %w", err)
				}
				if !has {
					return nil, errors.New("autenticação remota habilitada exige um segredo (Bearer/API key) salvo no cofre")
				}
			}
		}
		u.HTTP = hc
	}

	// Processa pins de ferramentas (padrão require_approval = true).
	seenTools := make(map[string]struct{}, len(req.Tools))
	pins := make([]ToolPin, 0, len(req.Tools))
	for _, ti := range req.Tools {
		tName := strings.TrimSpace(ti.Name)
		if tName == "" {
			return nil, errors.New("nome de ferramenta não pode ser vazio")
		}
		if _, dup := seenTools[tName]; dup {
			return nil, fmt.Errorf("ferramenta duplicada no catálogo: %q", tName)
		}
		seenTools[tName] = struct{}{}

		if _, err := ExposeToolName(req.Alias, tName); err != nil {
			return nil, err
		}
		canonSchema, err := CanonicalSchema(ti.InputSchema)
		if err != nil {
			return nil, fmt.Errorf("ferramenta %s: %w", tName, err)
		}
		sum, err := ComputeToolSHA256(tName, ti.Description, canonSchema)
		if err != nil {
			return nil, fmt.Errorf("ferramenta %s: %w", tName, err)
		}
		reqApproval := true // padrão aprovar tudo
		if ti.RequireApproval != nil {
			reqApproval = *ti.RequireApproval
		}
		pins = append(pins, ToolPin{
			Name:            tName,
			Description:     ti.Description,
			InputSchema:     canonSchema,
			SHA256:          sum,
			Enabled:         ti.Enabled,
			RequireApproval: reqApproval,
			PinnedAt:        nowStr,
		})
	}
	sort.Slice(pins, func(i, j int) bool { return pins[i].Name < pins[j].Name })
	u.Tools = pins

	c.upstreams[id] = cloneUpstream(u)
	if err := c.saveLocked(); err != nil {
		if existing != nil {
			c.upstreams[id] = existing
		} else {
			delete(c.upstreams, id)
		}
		return nil, err
	}
	return cloneUpstream(u), nil
}

// ReapprovePin atualiza o pin SHA-256 de uma ferramenta após revisão explícita do dono com diff.
func (c *Catalog) ReapprovePin(upstreamID, toolName, expectedSHA256 string, live LiveTool) (*Upstream, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	u, ok := c.upstreams[upstreamID]
	if !ok {
		return nil, fmt.Errorf("MCP %s não encontrado", upstreamID)
	}
	canonSchema, err := CanonicalSchema(live.InputSchema)
	if err != nil {
		return nil, err
	}
	computed, err := ComputeToolSHA256(toolName, live.Description, canonSchema)
	if err != nil {
		return nil, err
	}
	if expectedSHA256 != "" && computed != expectedSHA256 {
		return nil, fmt.Errorf("hash esperado (%s) não coincide com a definição atual (%s)", shortHash(expectedSHA256), shortHash(computed))
	}

	found := false
	nowStr := c.nowFn().UTC().Format(time.RFC3339)
	for i := range u.Tools {
		if u.Tools[i].Name == toolName {
			u.Tools[i].Description = live.Description
			u.Tools[i].InputSchema = canonSchema
			u.Tools[i].SHA256 = computed
			u.Tools[i].PinnedAt = nowStr
			found = true
			break
		}
	}
	if !found {
		return nil, fmt.Errorf("ferramenta %q não está cadastrada no MCP %s", toolName, u.Alias)
	}
	u.UpdatedAt = nowStr
	if err := c.saveLocked(); err != nil {
		return nil, err
	}
	return cloneUpstream(u), nil
}

// Delete remove o MCP do catálogo e limpa todas as credenciais associadas no cofre.
func (c *Catalog) Delete(id string) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	u, ok := c.upstreams[id]
	if !ok {
		return fmt.Errorf("MCP %s não encontrado", id)
	}

	// Remove segredos associados (best-effort se cofre indisponível ao deletar um MCP sem segredos).
	if c.vault != nil {
		if u.HTTP != nil && u.HTTP.Auth.Enabled {
			_ = c.vault.Delete(AuthSecretKey(id))
		}
		if u.Stdio != nil {
			for _, k := range u.Stdio.SecretEnvKeys {
				_ = c.vault.Delete(EnvSecretKey(id, k))
			}
		}
	}

	delete(c.upstreams, id)
	return c.saveLocked()
}

// ResolveAuthSecret lê a credencial HTTP do cofre para uso momentâneo em RAM.
func (c *Catalog) ResolveAuthSecret(u *Upstream) ([]byte, error) {
	if u == nil || u.HTTP == nil || !u.HTTP.Auth.Enabled {
		return nil, nil
	}
	if c.vault == nil {
		return nil, vault.ErrUnavailable
	}
	return c.vault.Get(AuthSecretKey(u.ID))
}

// ResolveEnvSecrets lê todas as variáveis secretas de um MCP stdio do cofre para RAM (fail-closed).
func (c *Catalog) ResolveEnvSecrets(u *Upstream) (map[string][]byte, error) {
	if u == nil || u.Stdio == nil || len(u.Stdio.SecretEnvKeys) == 0 {
		return nil, nil
	}
	if c.vault == nil {
		return nil, vault.ErrUnavailable
	}
	res := make(map[string][]byte, len(u.Stdio.SecretEnvKeys))
	for _, k := range u.Stdio.SecretEnvKeys {
		val, err := c.vault.Get(EnvSecretKey(u.ID, k))
		if err != nil {
			for _, prev := range res {
				vault.ZeroBytes(prev)
			}
			return nil, fmt.Errorf("segredo de ambiente %q indisponível no cofre: %w", k, err)
		}
		res[k] = val
	}
	return res, nil
}

// Views produz a projeção segura de todos os MCPs para o frontend (zero segredos).
func (c *Catalog) Views() []UpstreamView {
	list := c.List()
	views := make([]UpstreamView, 0, len(list))
	for _, u := range list {
		views = append(views, c.ViewOf(u))
	}
	return views
}

func (c *Catalog) ViewOf(u *Upstream) UpstreamView {
	hasAuth := false
	if u.HTTP != nil && u.HTTP.Auth.Enabled && c.vault != nil {
		if ok, err := c.vault.Has(AuthSecretKey(u.ID)); err == nil && ok {
			hasAuth = true
		}
	}
	toolViews := make([]ToolPinView, 0, len(u.Tools))
	enabled := 0
	for _, tp := range u.Tools {
		if tp.Enabled {
			enabled++
		}
		exposed, _ := ExposeToolName(u.Alias, tp.Name)
		toolViews = append(toolViews, ToolPinView{
			Name:            tp.Name,
			ExposedName:     exposed,
			Description:     tp.Description,
			InputSchema:     tp.InputSchema,
			SHA256:          tp.SHA256,
			Enabled:         tp.Enabled,
			RequireApproval: tp.RequireApproval,
			PinnedAt:        tp.PinnedAt,
		})
	}
	return UpstreamView{
		ID:            u.ID,
		Alias:         u.Alias,
		DisplayName:   u.DisplayName,
		Transport:     u.Transport,
		Stdio:         u.Stdio,
		HTTP:          u.HTTP,
		HasAuthSecret: hasAuth,
		Tools:         toolViews,
		EnabledCount:  enabled,
		TotalCount:    len(u.Tools),
		CreatedAt:     u.CreatedAt,
		UpdatedAt:     u.UpdatedAt,
	}
}

func (c *Catalog) saveLocked() error {
	if err := os.MkdirAll(filepath.Dir(c.path), 0o700); err != nil {
		return err
	}
	list := make([]*Upstream, 0, len(c.upstreams))
	for _, u := range c.upstreams {
		list = append(list, cloneUpstream(u))
	}
	sort.Slice(list, func(i, j int) bool {
		return list[i].Alias < list[j].Alias
	})
	raw, err := json.MarshalIndent(catalogFile{
		Version:   1,
		Upstreams: list,
	}, "", "  ")
	if err != nil {
		return err
	}
	tmp := c.path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	if err := os.Chmod(tmp, 0o600); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, c.path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func cloneUpstream(u *Upstream) *Upstream {
	if u == nil {
		return nil
	}
	cp := *u
	if u.Stdio != nil {
		sc := *u.Stdio
		if u.Stdio.Args != nil {
			sc.Args = append([]string(nil), u.Stdio.Args...)
		}
		if u.Stdio.Env != nil {
			sc.Env = make(map[string]string, len(u.Stdio.Env))
			for k, v := range u.Stdio.Env {
				sc.Env[k] = v
			}
		}
		if u.Stdio.SecretEnvKeys != nil {
			sc.SecretEnvKeys = append([]string(nil), u.Stdio.SecretEnvKeys...)
		}
		cp.Stdio = &sc
	}
	if u.HTTP != nil {
		hc := *u.HTTP
		cp.HTTP = &hc
	}
	if u.Tools != nil {
		cp.Tools = make([]ToolPin, len(u.Tools))
		for i, t := range u.Tools {
			cp.Tools[i] = t
			if t.InputSchema != nil {
				cp.Tools[i].InputSchema = append(json.RawMessage(nil), t.InputSchema...)
			}
		}
	}
	return &cp
}

func randHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}
