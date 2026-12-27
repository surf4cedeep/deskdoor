# DeskDoor

Your web AIs working on your PC.

[Português](README.pt-BR.md)

A local MCP gateway with an embedded tunnel and full owner control. Nothing starts on its own: close the window and everything stops — tunnel, sessions and child processes.

## How it works

- **Sessions** with a freedom level (L0–L3), a working folder and a lifetime you choose. No forced limit.
- **L3 is maximum permission**, same user, with admin — like your own SSH.
- **Approvals** in the panel for the guarded levels.
- **Stream** of every action, with undo for file writes.
- **STOP ALL** cuts everything: network, sessions and process trees.
- Windows and Linux. The interface follows your system language: Portuguese, or English for everything else.

Tailscale does not need to be installed. The node ships inside the app. You need a Tailscale account with MagicDNS, HTTPS Certificates and Funnel allowed in the ACL.

## Build

Go 1.23+, Node.js 20+, Rust stable and the Tauri v2 prerequisites.

```bash
cd core && go mod tidy && cd ..
npm --prefix desktop install
npm run build:core
npm run test:core
npm run vet:core
npm run dev
```

Local MCP server without the tunnel:

```bash
cd core
go run ./cmd/deskdoor-core --dev-addr 127.0.0.1:8787
```

Global panic shortcut: `Ctrl+Alt+Shift+K` fires STOP ALL.

## Layout

```text
core/      Go core: sessions, policy, approvals, MCP, tunnel
desktop/   Tauri app: panel, folder picker, global shortcut
scripts/   sidecar build
```

## Model

Open-core. The core is open under Apache-2.0; premium features pay for the road.

Support: USDT on BNB Smart Chain (BEP20) — `0x4f4317c9F60CF49f233B181850424a4FF1A103D5`

## From the creator

Fiz o DeskDoor porque eu precisava em um caso específico. E talvez te ajude. É aberto, é simples, e roda só quando você abre. Se te ajudar, apoia aí. Na raiz o caminho é livre.
