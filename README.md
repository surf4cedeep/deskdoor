<p align="center"><img src="assets/cover.svg" alt="DeskDoor" width="720"></p>

<h1 align="center">The best alternative to tools like Claude Code</h1>

<p align="center"><b>Your web AIs working on your PC.</b><br>
Bring Gemini, Claude, ChatGPT and Grok together on your own machine — no copy-pasting prompts.</p>

<p align="center"><a href="README.pt-BR.md">Português</a> · <a href="#build">Build</a> · <a href="#how-it-works">How it works</a> · <a href="SECURITY.md">Security</a></p>

<p align="center"><img src="assets/panel.svg" alt="DeskDoor panel" width="880"></p>

A local MCP gateway with an embedded tunnel and full owner control. Nothing starts on its own: close the window and everything stops — tunnel, sessions and child processes.

Download and demo links land with the first release. Until then, build it below.

## How it works

- **Sessions** with a freedom level (L0–L3), a working folder and a lifetime you choose. No forced limit.
- **L3 is maximum permission**, same user, with admin — like your own SSH.
- **Approvals** in the panel for the guarded levels: you see the exact command or diff first.
- **Stream** of every action, with undo for file writes. Snapshots live in RAM only.
- **STOP ALL** cuts everything: network, sessions and process trees. Global shortcut `Ctrl+Alt+Shift+K`.
- **Tray mode** if you want it out of the way.
- Windows and Linux. The interface follows your system language: Portuguese, or English for everything else.

| Level | What the AI can do |
|---|---|
| L0 READ | Read inside the folder. No shell. |
| L1 GUARDED | Read freely; writes and shell ask first. |
| L2 SCOPED | Work inside the folder; outside, sudo and destructive actions ask. |
| L3 UNCHAINED | Maximum permission, admin, same user. Like your SSH. |

Protected paths (`.ssh`, `.aws`, `.env`, keys, browser profiles) stay locked unless you explicitly unlock them for a session.

Tailscale does not need to be installed. The node ships inside the app. You need a Tailscale account with MagicDNS, HTTPS Certificates and Funnel allowed in the ACL — once, in your own account.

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

## Layout

```text
core/      Go core: sessions, policy, approvals, MCP, tunnel
desktop/   Tauri app: panel, folder picker, global shortcut, tray
scripts/   sidecar build
assets/    cover and panel image
```

## Model

Open-core. The core is open under Apache-2.0; premium features pay for the road.

Support: USDT on BNB Smart Chain (BEP20) — `0x4f4317c9F60CF49f233B181850424a4FF1A103D5`

## From the creator

Fiz o DeskDoor porque eu precisava em um caso específico. E talvez te ajude. É aberto, é simples, e roda só quando você abre. Se te ajudar, apoia aí. Na raiz o caminho é livre.
