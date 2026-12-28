<p align="center"><img src="assets/cover.svg" alt="DeskDoor" width="1280"></p>

# DeskDoor

[English](README.md)

**Fechou a porta, parou tudo.**

Gateway local MCP com nó Tailscale embutido (`tsnet` + Funnel), agregação de MCPs por sessão, cofre de credenciais do sistema e controle explícito do dono.

Nada roda em segundo plano: sem daemon, sem inicialização automática, sem conexões silenciosas. O túnel só liga quando você cria uma sessão, entra em auto-sleep quando todas as sessões fecham e derruba toda árvore de processos filhos ao fechar o aplicativo ou acionar **STOP ALL**.

![Painel do DeskDoor](assets/panel.svg)

> [!WARNING]
> **Build sem assinatura:** o `DeskDoor-Setup.exe` ainda não tem assinatura Authenticode, então o SmartScreen do Windows vai avisar na primeira execução. Confira o SHA-256 publicado antes de rodar. Atualizações automáticas **não estão ativas** nos builds atuais.

## O que está implementado hoje

- **Ingresso embutido (`tsnet` + Funnel ou Relay zero-config)**:
  - Roda embutido direto no `deskdoor-core`; mantém a identidade do nó entre aberturas e instalações, com troca em um clique (**Criar novo nó**) em Ajustes.
  - Modo **Relay zero-config** opcional (`--relay-url` / `DESKDOOR_RELAY_URL` ou na tela Conectar nó) com servidor `deskdoor-relay` 100% em RAM (`core/cmd/deskdoor-relay`) — sem precisar de conta Tailscale, DNS ou ACL, mantendo auto-sleep OFFLINE sem túneis em segundo plano.
  - Detecção rápida de nó obsoleto ou removido no Tailscale (`NODE_STATE_STALE` / `NODE_NEEDS_MACHINE_AUTH`) com causa e próximo passo em PT e EN.
  - Emissão e validação antecipada do certificado TLS Let's Encrypt com retry antes de liberar a URL pública.
  - Endpoint MCP Streamable HTTP (`/mcp/<token>`) com negociação de `initialize`, `tools/list`, `tools/call`, SSE, batches JSON-RPC, CORS preflight e `404` limpo em sondagens `/.well-known/*` de OAuth.
- **Níveis de liberdade e policy fail-closed (`L0`–`L3`)**:
  - `L0_READ`: somente leitura dentro da pasta da sessão.
  - `L1_GUARDED`: escritas e comandos exigem aprovação explícita; a allowlist de sessão (**Permitir padrão**) aceita apenas comandos simples sem metacaracteres de shell, sem encadeamento/redirecionamento/subshell, sem path traversal ou caminhos absolutos, sem alvos sensíveis e sem shells/interpretadores.
  - `L2_SCOPED`: automático para arquivos dentro da pasta; shell/proc_start sempre pedem aprovação, salvo allowlist segura sua; ações externas pedem aprovação.
  - `L3_UNCHAINED`: execução direta dentro do escopo; caminhos protegidos (`.env`, `.ssh`, `.aws`, chaves) permanecem bloqueados enquanto a trava estiver ativa, e o diretório de configuração do DeskDoor fica **sempre** bloqueado em todos os níveis.
- **DLP na saída (redação de segredos)**:
  - Redige automaticamente chaves privadas (PEM), tokens de provedores (AWS, GitHub, OpenAI, Anthropic, Google, Slack, Stripe, Tailscale), JWTs, headers `Authorization`, credenciais em URLs e atribuições explícitas de segredos nas saídas de `fs_read`, `shell_exec`, MCPs agregados, diffs e erros antes de devolver ao cliente MCP ou gravar no stream.
- **Workspace Staging Git (opcional por sessão)**:
  - Executa a sessão dentro de um `git worktree` efêmero (`deskdoor/stage-*`), mantendo o repositório real intocado até o dono acionar **Aplicar** (validado com `git apply --check`) ou **Descartar**; encerrar a sessão ou acionar **STOP ALL** remove o worktree e a branch sem órfãos.
- **Ações tipadas sem shell (`fs_search`, `git_read`, `test_run`)**:
  - Busca em Go puro (`fs_search`, pulando automaticamente caminhos protegidos), leitura Git tipada (`git_read`: `status`, `diff`, `log`, `branch`) e execução tipada de testes (`test_run`: `go`, `cargo`, `npm`, `pytest`) rodados diretamente sem abrir shell, com validação estrita de argumentos e DLP na saída.
- **Blackboard em RAM e Handoff de Sessão (`blackboard_read`, `blackboard_write`, `session_handoff`)**:
  - Notas compartilhadas efêmeras por workspace e pacotes estruturados de handoff (resumo, próximos passos, snapshot do blackboard e atividade recente) mantidos 100% em RAM com redação DLP — prontos para transferir trabalho entre IAs e zerados imediatamente no **STOP ALL** ou ao fechar.
- **Conjunto completo de ações**: `fs_glob` (respeita .gitignore), `fs_search` com `file_glob`/`context_lines`/`files_only`, `fs_read` em lote, `fs_patch` atômico multi-arquivo, `fs_manage` (delete/move), processos em background (`proc_start`/`proc_read`/`proc_stop`, mortos no STOP ALL/fechar), `fs_read_image` (bloco image MCP redimensionado) e `check_run` com presets (`build`/`typecheck`/`lint`/`test`) ou `bin`+`args` configurável — tudo na mesma política/aprovação/DLP/staging. **Modo compacto** opcional expõe só `deskdoor_read` + `deskdoor_act` pra IA web pedir permissão uma vez; sessão solo esconde blackboard/handoff.
- **Atualizações: ainda não ativas.** O código do atualizador assinado e aprovado pelo dono existe, mas fica fail-closed (chave pública do mantenedor embutida; manifesto assinado ainda não hospedado); não é um recurso entregue hoje.
- **Agregação de MCPs (local `stdio` + remoto Streamable HTTP)**:
  - Catálogo persistido (`upstreams.json`, `0600`) com runtime efêmero por sessão; servidores só sobem quando marcados na criação da sessão.
  - Prefixo obrigatório `alias__` em toda ferramenta agregada (nomes reservados bloqueados; nunca sobrescreve `fs_list`, `fs_read`, `fs_write`, `shell_exec`).
  - Revisão por ferramenta com `enabled` + `require_approval` (padrão: aprovar tudo; ferramenta desmarcada não aparece no `tools/list`).
  - Pinning SHA-256 de `name`/`description`/`inputSchema` com bloqueio automático e reaprovação com diff quando houver alteração.
  - Apenas `tools` (`sampling` rejeitado; `resources` e `prompts` fora).
  - Credenciais salvas exclusivamente no cofre do sistema (Windows DPAPI / Linux Secret Service, falhando fechado se indisponível) e resolvidas apenas em RAM.
  - MCPs locais `stdio` partem de ambiente limpo, rodam em Job Objects / grupos de processo e ficam bloqueados sob UAC/root.
  - Sessões com MCP remoto forçam aprovação em `shell_exec` e `fs_write`, liberando automático apenas via checkbox explícito.
- **Aplicativo desktop e instalador Windows**:
  - Interface Tauri v2 + React (PT-BR e EN) com barra própria sem moldura nativa, stream cronológico, reversão de escrita em arquivo e atalho global `Ctrl+Alt+Shift+K` (**STOP ALL**).
  - Instalador Windows dedicado (`DeskDoor-Setup.exe`) com instalação/desinstalação silenciosa e zero serviços em segundo plano.

## Pré-requisitos (compilando do código-fonte)

- Go 1.23+
- Node.js 20+
- Rust (stable) + pré-requisitos do Tauri v2 para Windows ou Linux
- Conta Tailscale com **MagicDNS**, **HTTPS Certificates** e permissão **Funnel** na ACL

## Compilação e testes

```bash
# 1. Dependências Go, testes e checagem cruzada Windows/Linux
cd core
go test -v ./...
GOOS=windows GOARCH=amd64 go vet ./...
GOOS=linux GOARCH=amd64 go vet ./...
cd ..

# 2. Frontend desktop: dependências, typecheck e bundle
npm --prefix desktop install
npm --prefix desktop exec tsc -- --noEmit
npm --prefix desktop run build

# 3. Compilar o sidecar Go para o target atual
npm run build:core

# 4. Subir o DeskDoor em modo dev
npm run dev
```

## Teste local do servidor MCP sem Tailscale

```bash
cd core
go run ./cmd/deskdoor-core --dev-addr 127.0.0.1:8787
```

## Atalho global de pânico

- `Ctrl+Alt+Shift+K`: dispara **STOP ALL** direto no core Go (corta o túnel, limpa sessões em RAM, desconecta MCPs agregados e mata todas as árvores de processos filhos).

## Matriz de conectores (status honesto)

| Cliente | Status |
| --- | --- |
| Claude (web) | Testado de ponta a ponta: listar/ler/escrever/shell ao vivo |
| Gemini (web) | Testado de ponta a ponta, incluindo modo compacto (`deskdoor_read`/`deskdoor_act`) |
| Grok (web) | Testado de ponta a ponta: listar/ler/escrever/shell ao vivo |
| ChatGPT (web) | **Não suportado** até validar de ponta a ponta |
| Outros clientes MCP | Streamable HTTP; sem teste salvo os acima |

## Tailscale Funnel em 60 segundos

1. No console do Tailscale, ative **MagicDNS** e **HTTPS Certificates**
   na sua tailnet.
2. Em **Access controls**, libere Funnel pro seu usuário, ex. mescle na
   policy: `"nodeAttrs": [{ "target": ["autogroup:member"], "attr": ["funnel"] }]`
   (estreite o alvo pro seu usuário/tag se preferir).
3. Abra o DeskDoor, crie uma sessão e cole a URL da sessão na sua IA.
   Sem instalar Tailscale à parte: o nó é embutido.

Prefere sem conta Tailscale? Rode o `deskdoor-relay` incluído numa
máquina sua e aponte o DeskDoor pra URL HTTPS dele. Não existe relay
hospedado do DeskDoor hoje.

## Demonstração

<!-- TODO(mantenedor): vídeo/GIF curto de demonstração aqui. Ainda não gravado. -->
Vídeo de demonstração: ainda não gravado.

## Atualizações

Não ativas nos builds atuais. A chave pública Ed25519 do mantenedor
está embutida no core, mas o manifesto assinado ainda não está
hospedado (URL do manifesto ainda é placeholder), então o
atualizador fica fail-closed; até lá, baixe versões novas
manualmente e confira o SHA-256. Veja [docs/RELEASING.md](docs/RELEASING.md).
