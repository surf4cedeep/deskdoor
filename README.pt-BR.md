<p align="center"><img src="assets/cover.svg" alt="DeskDoor" width="720"></p>

<h1 align="center">Melhor alternativa para ferramentas como Claude Code</h1>

<p align="center"><b>Suas IAs web trabalhando no seu PC.</b><br>
Gemini, Claude, ChatGPT e Grok juntos na sua máquina — sem ficar colando prompt.</p>

<p align="center"><a href="README.md">English</a> · <a href="#compilar">Compilar</a> · <a href="#como-funciona">Como funciona</a> · <a href="SECURITY.md">Segurança</a></p>

<p align="center"><img src="assets/panel.svg" alt="Painel do DeskDoor" width="880"></p>

Gateway local MCP com túnel embutido e controle total do dono. Nada liga sozinho: fechou a janela, tudo para — túnel, sessões e processos filhos.

Download e demo chegam com a primeira release. Até lá, compile abaixo.

## Como funciona

- **Sessões** com nível de liberdade L0–L3, pasta de trabalho e tempo de vida que você escolhe. Sem limite forçado.
- **L3 é permissão máxima**, no mesmo usuário e com admin, igual a um SSH seu.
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

O Tailscale não precisa estar instalado: o nó vai embutido no app. Você precisa de uma conta Tailscale com MagicDNS, HTTPS Certificates e Funnel liberado na ACL — uma vez, na sua conta.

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

## Modelo

Open-core. O núcleo é aberto em Apache-2.0; recursos premium pagam o caminho.

Apoio: USDT na BNB Smart Chain (BEP20) — `0x4f4317c9F60CF49f233B181850424a4FF1A103D5`

## Do criador

Fiz o DeskDoor porque eu precisava em um caso específico. E talvez te ajude. É aberto, é simples, e roda só quando você abre. Se te ajudar, apoia aí. Na raiz o caminho é livre.
