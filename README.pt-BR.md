<p align="center"><img src="assets/cover.svg" alt="DeskDoor" width="1280"></p>

# DeskDoor

[![CI](https://github.com/surf4cedeep/deskdoor/actions/workflows/ci.yml/badge.svg)](https://github.com/surf4cedeep/deskdoor/actions/workflows/ci.yml)

[English](README.md)

**Fechou a porta, parou tudo.**

Windows desktop · Linux core · macOS: não

Gateway [MCP](https://modelcontextprotocol.io/) local para o seu PC: nó Tailscale embutido (`tsnet` + Funnel) ou relay self-hosted, ferramentas por sessão, controle explícito do dono. Nada em segundo plano — sem daemon, sem auto-start. Fechar o app ou **STOP ALL** derruba túnel, tokens e processos filhos.

![Painel do DeskDoor](assets/panel.svg)

![Como o DeskDoor funciona](assets/how.svg)

> [!WARNING]
> **Build sem assinatura:** o `DeskDoor-Setup.exe` ainda não tem Authenticode. O SmartScreen vai avisar. Confira o SHA-256 publicado antes de rodar. Da v0.1.2 em diante, **atualização automática assinada está ativa, com a sua aprovação** — nada baixa nem instala sem o seu clique (veja o FAQ).

## Segurança em um parágrafo

A URL da sessão é chave da máquina para aquela sessão. L3 é shell no mesmo usuário, como o seu SSH. Paths protegidos e DLP são rede de segurança, não garantia. Leia [SECURITY.md](SECURITY.md) antes de entregar a URL a qualquer modelo.

## Começo rápido

**Windows (artefato de release):** baixe `DeskDoor-Setup.exe` em [Releases](https://github.com/surf4cedeep/deskdoor/releases), confira o SHA-256, instale, configure [Funnel](docs/funnel.md) (ou um [relay](docs/relay.md)), crie uma sessão, cole a URL MCP no cliente suportado.

**Do código:** [docs/building.md](docs/building.md).

MCP local sem Tailscale:

```bash
cd core && go run ./cmd/deskdoor-core --dev-addr 127.0.0.1:8787
```

Atalho de pânico: `Ctrl+Alt+Shift+K` → **STOP ALL**.

## Conectores

| Cliente | Status |
| --- | --- |
| Claude (web) | Testado |
| Gemini (web) | Testado |
| Grok (web) | Testado |
| ChatGPT (web) | Não testado ainda |

Detalhes: [docs/connectors.md](docs/connectors.md).

## O que faz (curto)

- Níveis **L0–L3** com aprovações e allowlist ([docs/policy.md](docs/policy.md))
- Tools nativas de arquivo/shell/git/teste + modo compacto ([docs/tools.md](docs/tools.md))
- DLP na saída, staging Git opcional, agregação MCP com pin de schema
- TTL padrão **30 minutos** no core; sem limite só com flag explícita
- **STOP ALL** (`Ctrl+Alt+Shift+K`) derruba túnel, tokens e processos filhos

Arquitetura: [docs/architecture.md](docs/architecture.md).

## FAQ

**Roda em segundo plano?** Não. Sem serviço de sistema, sem item de login.

**Precisa de conta Tailscale?** Para Funnel, sim. Ou use o [deskdoor-relay](docs/relay.md) num host seu.

**Existe relay hospedado do DeskDoor?** Não.

**Atualização automática?** Da v0.1.2 em diante, sim — com a sua aprovação.

O core consulta o manifesto assinado (`signed.json`) anexado à release
mais recente no GitHub e verifica a assinatura Ed25519 contra a chave
pública do mantenedor embutida no core. Nada baixa sem aprovação
explícita, o Setup baixado é conferido por tamanho + SHA-256 e o
instalador nunca é auto-executado. Builds 0.1.0/0.1.1 não têm URL de
manifesto e atualizam manualmente. Veja [docs/RELEASING.md](docs/RELEASING.md).

**Só Windows?** Core Windows e Linux; caminho principal de desktop/instalador é Windows. Aceitação Linux desktop ainda está no roadmap.

**É grátis?** Software Apache-2.0. Tailscale/Funnel e VPS de relay são custo seu.

**E se vazarem a URL da sessão?** Quem tem a URL é a sessão até TTL, STOP ALL ou fechar o app. Não cole em página não confiável.

## Docs

| Doc | Assunto |
| --- | --- |
| [SECURITY.md](SECURITY.md) | Modelo de ameaça |
| [docs/policy.md](docs/policy.md) | L0–L3, TTL, rate limits |
| [docs/tools.md](docs/tools.md) | Inventário de tools |
| [docs/funnel.md](docs/funnel.md) | Tailscale Funnel |
| [docs/relay.md](docs/relay.md) | Relay self-hosted |
| [docs/building.md](docs/building.md) | Build e teste |
| [docs/RELEASING.md](docs/RELEASING.md) | Release e assinatura de update |
| [ROADMAP.md](ROADMAP.md) | Antes do lançamento público |
| [CONTRIBUTING.md](CONTRIBUTING.md) | Contribuições |
| [SUPPORT.md](SUPPORT.md) | Como pedir ajuda |

## Licença

[Apache License 2.0](LICENSE)
