# DeskDoor

Suas IAs web trabalhando no seu PC.

Gateway local MCP com túnel embutido e controle total do dono. Nada liga sozinho: fechou a janela, tudo para — túnel, sessões e processos filhos.

## Como funciona

- **Sessões** com nível de liberdade L0–L3, pasta de trabalho e tempo de vida configurável, sem limite forçado.
- **L3 é permissão máxima**, no mesmo usuário e com admin, igual a um SSH seu.
- **Aprovações** no painel para os níveis guardados.
- **Stream** de cada ação, com reverter para escritas de arquivo.
- **STOP ALL** corta tudo: rede, sessões e árvores de processos.
- Windows e Linux.

## Pré-requisitos

- Go 1.23+
- Node.js 20+
- Rust (stable) + pré-requisitos do Tauri v2
- Conta Tailscale com MagicDNS, HTTPS Certificates e permissão Funnel na ACL

O Tailscale não precisa estar instalado: o nó vai embutido no app.

## Desenvolvimento

```bash
cd core && go mod tidy && cd ..
npm --prefix desktop install
npm run build:core
npm run test:core
npm run vet:core
npm run dev
```

Teste local do servidor MCP sem túnel:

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

Open-core: o núcleo é aberto; recursos premium pagam o caminho. Apoio com carteira em breve.

## Do criador

Fiz o DeskDoor porque eu precisava em um caso específico. E talvez te ajude. É aberto, é simples, e roda só quando você abre. Se te ajudar, apoia aí. Na raiz o caminho é livre.
