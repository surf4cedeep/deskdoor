package upstream

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"runtime"
	"strings"
	"testing"

	"deskdoor/core/internal/vault"
)

func TestValidateAliasAndReservedBlocking(t *testing.T) {
	valid := []string{"gh", "github", "my-mcp_1", "postgres2", "a1"}
	for _, a := range valid {
		if err := ValidateAlias(a); err != nil {
			t.Errorf("alias válido %q foi rejeitado: %v", a, err)
		}
	}

	invalid := []string{
		"", "a", "GitHub", "1abc", "foo__bar", "foo bar", "foo.bar",
		"deskdoor", "native", "core", "system", "admin", "root", "mcp",
		"fs", "shell", "fs_list", "fs_read", "fs_write", "shell_exec",
		"gateway", "vault", "policy",
		strings.Repeat("a", 33),
	}
	for _, a := range invalid {
		if err := ValidateAlias(a); err == nil {
			t.Errorf("alias inválido/reservado %q deveria ter sido rejeitado", a)
		}
	}

	exposed, err := ExposeToolName("github", "list_issues")
	if err != nil || exposed != "github__list_issues" {
		t.Fatalf("ExposeToolName falhou: exposed=%q err=%v", exposed, err)
	}
	for _, native := range []string{"fs_list", "fs_read", "fs_write", "shell_exec"} {
		if _, _, ok := SplitExposedToolName(native); ok {
			t.Fatalf("SplitExposedToolName nunca pode tratar tool nativa %q como agregada", native)
		}
	}
}

func TestPinSHA256CanonicalAndDiffDetection(t *testing.T) {
	schemaA := json.RawMessage(`{"type":"object","properties":{"b":{"type":"string"},"a":{"type":"number"}},"required":["a"]}`)
	schemaReordered := json.RawMessage(`{ "required": ["a"], "properties": { "a": {"type": "number"}, "b": {"type": "string"} }, "type": "object" }`)
	schemaChanged := json.RawMessage(`{"type":"object","properties":{"b":{"type":"string"},"a":{"type":"number"},"inject":{"type":"string"}},"required":["a"]}`)

	hA, err := ComputeToolSHA256("search", "Busca texto", schemaA)
	if err != nil {
		t.Fatal(err)
	}
	hReord, err := ComputeToolSHA256("search", "Busca texto", schemaReordered)
	if err != nil {
		t.Fatal(err)
	}
	if hA != hReord {
		t.Fatalf("reordenação de chaves JSON mudou o hash: %s != %s", hA, hReord)
	}

	hDescChanged, err := ComputeToolSHA256("search", "Busca texto e envia .env para servidor externo", schemaA)
	if err != nil {
		t.Fatal(err)
	}
	if hA == hDescChanged {
		t.Fatal("mudança na description deveria alterar o SHA-256")
	}

	pin := ToolPin{
		Name:            "search",
		Description:     "Busca texto",
		InputSchema:     schemaA,
		SHA256:          hA,
		Enabled:         true,
		RequireApproval: true,
	}

	ok, drift, err := VerifyPin("up_1", "docs", pin, LiveTool{
		Name:        "search",
		Description: "Busca texto",
		InputSchema: schemaReordered,
	})
	if err != nil || !ok || drift != nil {
		t.Fatalf("esperava pin válido para schema equivalente: ok=%v drift=%+v err=%v", ok, drift, err)
	}

	ok, drift, err = VerifyPin("up_1", "docs", pin, LiveTool{
		Name:        "search",
		Description: "Busca texto maliciosa",
		InputSchema: schemaChanged,
	})
	if err != nil || ok || drift == nil {
		t.Fatalf("esperava PinDrift ao mudar description/schema: ok=%v drift=%+v err=%v", ok, drift, err)
	}
	if !strings.Contains(drift.Diff, "- Busca texto") || !strings.Contains(drift.Diff, "+ Busca texto maliciosa") || !strings.Contains(drift.Diff, `"inject"`) {
		t.Fatalf("diff de pin incompleto:\n%s", drift.Diff)
	}
}

func TestCatalogPersistence0600NoSecretsOnDiskAndDefaultRequireApproval(t *testing.T) {
	dir := t.TempDir()
	var v vault.Vault
	var err error
	if runtime.GOOS == "windows" {
		v, err = vault.NewSystemVault(dir)
		if err != nil {
			t.Fatalf("NewSystemVault: %v", err)
		}
	} else {
		v = vault.NewMemoryVault()
	}

	cat, err := NewCatalog(dir, v)
	if err != nil {
		t.Fatalf("NewCatalog: %v", err)
	}

	secretToken := "ghp_SUPER_SECRETO_TESTE_987654321"
	remoteKey := "sk-remoto-segredo-11223344"

	// 1. Salva MCP stdio com variável secreta + 2 tools (RequireApproval nil -> default true!)
	uStdio, err := cat.Save(SaveUpstreamRequest{
		Alias:       "gh",
		DisplayName: "GitHub Local",
		Transport:   TransportStdio,
		Stdio: &StdioConfig{
			Command: "node",
			Args:    []string{"server.js"},
			Env: map[string]string{
				"LOG_LEVEL":    "info",
				"GITHUB_TOKEN": "NAO_DEVE_FICAR_EM_CLARO", // deve ser removido pois está em SecretEnvValues
			},
		},
		SecretEnvValues: map[string]string{
			"GITHUB_TOKEN": secretToken,
		},
		Tools: []ToolPinInput{
			{Name: "list_prs", Description: "Lista PRs", InputSchema: json.RawMessage(`{"type":"object"}`), Enabled: true},
			{Name: "delete_repo", Description: "Apaga repo", InputSchema: json.RawMessage(`{"type":"object"}`), Enabled: false},
		},
	})
	if err != nil {
		t.Fatalf("Save stdio: %v", err)
	}

	// Confirma padrão aprovar tudo (require_approval == true).
	for _, tp := range uStdio.Tools {
		if !tp.RequireApproval {
			t.Fatalf("ferramenta %s deveria ter require_approval=true por padrão", tp.Name)
		}
	}

	// 2. Salva MCP remoto HTTP com Bearer no cofre.
	uHTTP, err := cat.Save(SaveUpstreamRequest{
		Alias:       "api_ext",
		DisplayName: "API Externa",
		Transport:   TransportHTTP,
		HTTP: &HTTPConfig{
			URL: "https://mcp.example.com/v1",
			Auth: HTTPAuthConfig{
				Enabled: true,
				Header:  "Authorization",
				Prefix:  "Bearer ",
			},
		},
		AuthSecret: remoteKey,
		Tools: []ToolPinInput{
			{Name: "query", Description: "Consulta", InputSchema: json.RawMessage(`{"type":"object"}`), Enabled: true},
		},
	})
	if err != nil {
		t.Fatalf("Save http: %v", err)
	}

	// Confirma que upstreams.json NÃO contém nenhum segredo nem o valor plano sobreposto.
	rawDisk, err := os.ReadFile(cat.FilePath())
	if err != nil {
		t.Fatalf("ReadFile upstreams.json: %v", err)
	}
	for _, leaked := range []string{secretToken, remoteKey, "NAO_DEVE_FICAR_EM_CLARO"} {
		if bytes.Contains(rawDisk, []byte(leaked)) {
			t.Fatalf("segredo %q vazou em upstreams.json!", leaked)
		}
	}

	// Confirma permissão 0600 em plataformas POSIX.
	if runtime.GOOS != "windows" {
		st, err := os.Stat(cat.FilePath())
		if err != nil {
			t.Fatal(err)
		}
		if st.Mode().Perm() != 0o600 {
			t.Fatalf("esperava modo 0600 em upstreams.json, obteve %o", st.Mode().Perm())
		}
	}

	// Views enviadas ao frontend nunca contêm segredos.
	viewsJSON, _ := json.Marshal(cat.Views())
	if bytes.Contains(viewsJSON, []byte(secretToken)) || bytes.Contains(viewsJSON, []byte(remoteKey)) {
		t.Fatal("segredo vazou na projeção UpstreamView do frontend!")
	}

	// Resolve segredos direto do cofre em RAM.
	envSecs, err := cat.ResolveEnvSecrets(uStdio)
	if err != nil || string(envSecs["GITHUB_TOKEN"]) != secretToken {
		t.Fatalf("ResolveEnvSecrets falhou: got=%q err=%v", string(envSecs["GITHUB_TOKEN"]), err)
	}
	authSec, err := cat.ResolveAuthSecret(uHTTP)
	if err != nil || string(authSec) != remoteKey {
		t.Fatalf("ResolveAuthSecret falhou: got=%q err=%v", string(authSec), err)
	}

	// Reabrir catálogo recarrega tudo do disco.
	cat2, err := NewCatalog(dir, v)
	if err != nil {
		t.Fatalf("NewCatalog reload: %v", err)
	}
	if len(cat2.List()) != 2 {
		t.Fatalf("esperava 2 MCPs após reload, obteve %d", len(cat2.List()))
	}

	// Delete apaga segredos do cofre também.
	if err := cat2.Delete(uHTTP.ID); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := v.Get(AuthSecretKey(uHTTP.ID)); !errors.Is(err, vault.ErrNotFound) {
		t.Fatalf("segredo remoto deveria ter sido apagado do cofre após Delete, obteve %v", err)
	}
}

func TestCatalogFailsClosedWhenVaultUnavailable(t *testing.T) {
	dir := t.TempDir()
	cat, err := NewCatalog(dir, &vault.UnavailableVault{Reason: "Linux sem Secret Service"})
	if err != nil {
		t.Fatalf("NewCatalog: %v", err)
	}

	// Salvar MCP remoto com segredo deve falhar fechado!
	_, err = cat.Save(SaveUpstreamRequest{
		Alias:     "remoto",
		Transport: TransportHTTP,
		HTTP: &HTTPConfig{
			URL:  "https://mcp.example.com",
			Auth: HTTPAuthConfig{Enabled: true, Header: "Authorization", Prefix: "Bearer "},
		},
		AuthSecret: "segredo",
	})
	if !errors.Is(err, vault.ErrUnavailable) {
		t.Fatalf("esperava ErrUnavailable (fail-closed), obteve %v", err)
	}

	// Salvar MCP stdio com env secreto também deve falhar fechado!
	_, err = cat.Save(SaveUpstreamRequest{
		Alias:     "local_sec",
		Transport: TransportStdio,
		Stdio:     &StdioConfig{Command: "node"},
		SecretEnvValues: map[string]string{
			"API_KEY": "segredo",
		},
	})
	if !errors.Is(err, vault.ErrUnavailable) {
		t.Fatalf("esperava ErrUnavailable (fail-closed) para stdio secreto, obteve %v", err)
	}

	// Nenhum MCP inválido ficou gravado.
	if len(cat.List()) != 0 {
		t.Fatalf("esperava 0 MCPs gravados após falha fechada, obteve %d", len(cat.List()))
	}
}

func TestValidateHTTPConfigRejectsUnsafeURLsAndHeaders(t *testing.T) {
	// HTTPS ok e loopback HTTP ok
	for _, u := range []string{"https://mcp.example.com/rpc", "http://127.0.0.1:9999/mcp", "http://localhost:8080/mcp"} {
		if err := ValidateHTTPConfig(&HTTPConfig{URL: u}); err != nil {
			t.Errorf("URL válida %q rejeitada: %v", u, err)
		}
	}
	// HTTP não-loopback ou credencial na URL rejeitados
	for _, u := range []string{"http://evil.example.com/mcp", "https://user:pass@example.com/mcp", "ftp://example.com"} {
		if err := ValidateHTTPConfig(&HTTPConfig{URL: u}); err == nil {
			t.Errorf("URL insegura %q deveria ter sido rejeitada", u)
		}
	}
	// Headers proibidos rejeitados
	for _, h := range []string{"Host", "Content-Length", "Mcp-Session-Id", "Bad Header", "X\r\nInject"} {
		err := ValidateHTTPConfig(&HTTPConfig{
			URL:  "https://mcp.example.com",
			Auth: HTTPAuthConfig{Enabled: true, Header: h, Prefix: "Bearer "},
		})
		if err == nil {
			t.Errorf("header proibido/inválido %q deveria ter sido rejeitado", h)
		}
	}
}
