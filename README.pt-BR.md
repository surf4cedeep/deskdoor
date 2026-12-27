<p align="center"><img src="assets/cover.svg" alt="DeskDoor" width="720"></p>

<h1 align="center">Melhor alternativa pra funçoes externas</h1>

<p align="center"><b>Suas IAs web trabalhando no seu PC — no nível de liberdade que você escolhe.</b><br>
Gemini, Claude, ChatGPT e Grok na sua máquina, sem ficar colando prompt. Fechou a janela, tudo para: túnel, sessões e processos filhos.</p>

<p align="center"><a href="README.md">English</a> · <a href="#download">Download</a> · <a href="#como-funciona">Como funciona</a> · <a href="#perguntas">Perguntas</a> · <a href="SECURITY.md">Segurança</a></p>

<p align="center">
<img src="https://github.com/surf4cedeep/deskdoor/actions/workflows/ci.yml/badge.svg" alt="CI">
<img src="https://img.shields.io/badge/license-Apache--2.0-blue" alt="Apache-2.0">
<img src="https://img.shields.io/badge/release-ainda%20n%C3%A3o-lightgrey" alt="Sem release ainda">
</p>

<p align="center"><img src="assets/panel.svg" alt="Painel do DeskDoor" width="880"></p>

Gateway local MCP com túnel embutido e controle total do dono. Você abre, escolhe a pasta e o nível, a IA trabalha. Você fecha, acabou. Sem daemon, sem entrada de inicialização, sem telemetria.

## Download

Ainda não há release — sem instalador, sem binário assinado, sem atualização automática. Até a primeira release sair aqui, compile do código abaixo. Qualquer outro "download do DeskDoor" não é nosso.

## Como funciona

- **Sessões** com nível de liberdade L0–L3, pasta de trabalho e tempo de vida que você escolhe. Sem limite forçado.
- **Aprovações** no painel para os níveis guardados: você vê o comando ou o diff exato antes.
- **Stream** de cada ação, com reverter para escritas de arquivo. Snapshot só em RAM.
- **STOP ALL** corta tudo: rede, sessões e árvores de processos. Atalho global `Ctrl+Alt+Shift+K`.
- **Modo bandeja** se quiser ele fora do caminho.
- Windows e Linux. A interface segue o idioma do sistema: português, ou inglês para o resto.

| Nível | O que a IA pode fazer |
|---|---|
| L0 READ | Lê dentro da pasta. Sem shell. |
| L1 GUARDED | Lê livre; escrita e shell pedem antes. |
| L2 SCOPED | Trabalha dentro da pasta; fora, sudo e destrutivo pedem. |
| L3 UNCHAINED | Permissão máxima, admin, mesmo usuário. Igual seu SSH. |

Caminhos protegidos (`.ssh`, `.aws`, `.env`, chaves, perfis de navegador) ficam travados até você destravar pra sessão.

## Quanto custa, e o que precisa

Open-core. O núcleo deste repositório é aberto em Apache-2.0 e grátis. Recursos premium, quando existirem, moram fora deste repo e pagam o caminho — nada aqui é capado pra vender premium.

Os limites, na cara:

- Você precisa de uma **conta Tailscale** com MagicDNS, HTTPS Certificates e Funnel liberado na ACL — uma vez, na sua conta. O Tailscale não precisa estar instalado: o nó vai embutido no app.
- Link de sessão no L3 é chave da máquina. Trate como chave.
- Sem build pra macOS. Windows e Linux.
- Sem release ainda, então sem instalador e sem atualização automática. Compilar pede Go, Node e Rust (abaixo).

Apoio: USDT na BNB Smart Chain (BEP20) — `0x4f4317c9F60CF49f233B181850424a4FF1A103D5`

## DeskDoor vs OpenBot vs Opensky

Ferramentas diferentes, sendo honesto. O OpenBot roda um time de agentes locais; o Opensky controla o desktop por voz; o DeskDoor deixa as IAs web que você já usa trabalharem no seu PC, no nível que você controla.

| | DeskDoor | [OpenBot](https://github.com/openbot-hub/openbot) | [Opensky](https://github.com/saadkamal/opensky) |
|---|---|---|---|
| O que é | Gateway MCP pra IAs web | Time de agentes locais num workspace | Controle do desktop por voz ou texto |
| Quem trabalha | Gemini, Claude, ChatGPT, Grok no navegador | Codex, Claude Code, Gemini, Grok locais | ChatGPT/Gemini Live, sua chave ou modelos locais |
| Permissão | Níveis L0–L3 por sessão, aprovação no painel | Acesso total por padrão; limite por agente nas configurações | Pergunta antes de enviar, comprar, apagar, mover |
| Fechado, roda o quê | Nada. Sem daemon, sem inicialização | App desktop local-first | Abrir no login opcional, atualização automática |
| Plataformas | Windows, Linux | macOS, Windows, Linux | macOS, Windows, Linux |
| Licença | Apache-2.0 (open-core) | PolyForm Noncommercial | MIT |
| Release | Ainda não — compile do código | Instaladores, releases frequentes | Instaladores assinados, atualização automática |

## Perguntas

**Roda em segundo plano?**
Não. Nada liga sozinho. Fechar a janela mata o túnel, as sessões e todo processo filho. Bandeja só existe enquanto você mantém aberto.

**Preciso instalar o Tailscale?**
Não, o nó é embutido. Você precisa de conta Tailscale com Funnel liberado na sua ACL, uma vez.

**O que a IA pode tocar?**
Só o que o nível permite, dentro da pasta que você escolheu. Caminhos protegidos ficam travados até você destravar pra sessão. L3 é permissão máxima com admin — só pra IA em que você confia.

**Dá pra reverter o que ela fez?**
Escrita de arquivo reverte pelo stream. Snapshot só em RAM, então o reverter acaba quando a sessão acaba.

**Quanto custa?**
O núcleo é grátis e aberto. Premium, quando existir, mora fora deste repo. Seu plano da IA web é seu — o DeskDoor não adiciona conta de modelo.

**Tem download?**
Ainda não. Compile abaixo; a primeira release sai anunciada aqui.

## Compilar

Go 1.23+, Node.js 20+, Rust stable e os pré-requisitos do Tauri v2.

```bash
cd core && go mod tidy && cd ..
npm --prefix desktop install
npm run build:core
npm run test:core
npm run vet:core
npm run dev
```

Servidor MCP local sem túnel:

```bash
cd core
go run ./cmd/deskdoor-core --dev-addr 127.0.0.1:8787
```

## Estrutura

```text
core/      núcleo Go: sessões, política, aprovações, MCP, túnel
desktop/   app Tauri: painel, seletor de pasta, atalho global, bandeja
scripts/   build do sidecar
assets/    capa e imagem do painel
```

## Do criador

Fiz o DeskDoor porque eu precisava em um caso específico. E talvez te ajude. É aberto, é simples, e roda só quando você abre. Se te ajudar, apoia aí. Na raiz o caminho é livre.
