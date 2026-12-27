# DeskDoor

Suas IAs web trabalhando no seu PC.

[English](README.md)

Gateway local MCP com túnel embutido e controle total do dono. Nada liga sozinho: fechou a janela, tudo para — túnel, sessões e processos filhos.

## Como funciona

- **Sessões** com nível de liberdade L0–L3, pasta de trabalho e tempo de vida que você escolhe. Sem limite forçado.
- **L3 é permissão máxima**, no mesmo usuário e com admin, igual a um SSH seu.
- **Aprovações** no painel para os níveis guardados.
- **Stream** de cada ação, com reverter para escritas de arquivo.
- **STOP ALL** corta tudo: rede, sessões e árvores de processos.
- Windows e Linux. A interface segue o idioma do sistema: português, ou inglês para o resto.

O Tailscale não precisa estar instalado: o nó vai embutido no app. Você precisa de uma conta Tailscale com MagicDNS, HTTPS Certificates e Funnel liberado na ACL.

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

Atalho global de pânico: `Ctrl+Alt+Shift+K` dispara o STOP ALL.

## Estrutura

```text
core/      núcleo Go: sessões, política, aprovações, MCP, túnel
desktop/   app Tauri: painel, seletor de pasta, atalho global
scripts/   build do sidecar
```

## Modelo

Open-core. O núcleo é aberto em Apache-2.0; recursos premium pagam o caminho.

Apoio: USDT na BNB Smart Chain (BEP20) — `0x4f4317c9F60CF49f233B181850424a4FF1A103D5`

## Do criador

Fiz o DeskDoor porque eu precisava em um caso específico. E talvez te ajude. É aberto, é simples, e roda só quando você abre. Se te ajudar, apoia aí. Na raiz o caminho é livre.
