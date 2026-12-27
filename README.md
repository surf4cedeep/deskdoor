<p align="center"><img src="assets/cover.svg" alt="DeskDoor" width="720"></p>

<h1 align="center">The best alternative for external functions</h1>

<p align="center"><b>Your web AIs working on your PC — at the freedom level you pick.</b><br>
Gemini, Claude, ChatGPT and Grok on your own machine, no copy-pasting prompts. Close the window and everything stops: tunnel, sessions, child processes.</p>

<p align="center"><a href="README.pt-BR.md">Português</a> · <a href="#download">Download</a> · <a href="#how-it-works">How it works</a> · <a href="#faq">FAQ</a> · <a href="SECURITY.md">Security</a></p>

<p align="center">
<img src="https://github.com/surf4cedeep/deskdoor/actions/workflows/ci.yml/badge.svg" alt="CI">
<img src="https://img.shields.io/badge/license-Apache--2.0-blue" alt="Apache-2.0">
<img src="https://img.shields.io/badge/release-none%20yet-lightgrey" alt="No release yet">
</p>

<p align="center"><img src="assets/panel.svg" alt="DeskDoor panel" width="880"></p>

A local MCP gateway with an embedded tunnel and full owner control. You open it, you pick the folder and the level, the AI works. You close it, it is gone. No daemon, no startup entry, no telemetry.

## Download

There is no release yet — no installer, no signed binary, no auto-update. Until the first release lands here, build it from source below. Anything else claiming to be a DeskDoor download is not from us.

## How it works

- **Sessions** with a freedom level (L0–L3), a working folder and a lifetime you choose. No forced limit.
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

## What it costs, and what it needs

Open-core. The core in this repository is open under Apache-2.0 and free. Premium features, when they exist, live outside this repo and pay for the road — nothing here is crippled to sell them.

The honest limits, up front:

- You need a **Tailscale account** with MagicDNS, HTTPS Certificates and Funnel allowed in the ACL — set up once, in your own account. Tailscale itself does not need to be installed; the node ships inside the app.
- A session link at L3 is a key to the machine. Treat it like one.
- No macOS build. Windows and Linux only.
- No release yet, so no installer and no auto-update. Building needs Go, Node and Rust (below).

Support: USDT on BNB Smart Chain (BEP20) — `0x4f4317c9F60CF49f233B181850424a4FF1A103D5`

## DeskDoor vs OpenBot vs Opensky

Different tools, honestly. OpenBot runs a team of local agents; Opensky controls your desktop by voice; DeskDoor lets the web AIs you already use work on your PC, at a level you control.

| | DeskDoor | [OpenBot](https://github.com/openbot-hub/openbot) | [Opensky](https://github.com/saadkamal/opensky) |
|---|---|---|---|
| What it is | MCP gateway for web AIs | Team of local AI agents in one workspace | Desktop control by voice or text |
| Who does the work | Gemini, Claude, ChatGPT, Grok in the browser | Codex, Claude Code, Gemini, Grok locally | ChatGPT/Gemini Live, your key, or local models |
| Permission model | Levels L0–L3 per session, approvals in the panel | Full access by default; per-agent limits in settings | Asks before sending, buying, deleting, moving |
| Runs when closed | Nothing. No daemon, no startup | Local-first desktop app | Optional open-at-login, auto-update |
| Platforms | Windows, Linux | macOS, Windows, Linux | macOS, Windows, Linux |
| License | Apache-2.0 (open-core) | PolyForm Noncommercial | MIT |
| Release | None yet — build from source | Installers, frequent releases | Signed installers, auto-update |

## FAQ

**Does it run in the background?**
No. Nothing starts on its own. Closing the window kills the tunnel, the sessions and every child process. Tray mode exists only while you keep it open.

**Do I need to install Tailscale?**
No, the node is embedded. You do need a Tailscale account with Funnel allowed in your ACL, once.

**What can the AI touch?**
Only what the level allows, inside the folder you picked. Protected paths stay locked unless you unlock them for that session. L3 is maximum permission with admin — hand it only to an AI you trust.

**Can I undo what it did?**
File writes can be reverted from the stream. Snapshots live in RAM only, so undo ends when the session ends.

**What does it cost?**
The core is free and open. Premium, when it exists, lives outside this repo. Your web AI plan is yours — DeskDoor adds no model bill.

**Is there a download?**
Not yet. Build from source below; the first release will be announced here.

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

## From the creator

Fiz o DeskDoor porque eu precisava em um caso específico. E talvez te ajude. É aberto, é simples, e roda só quando você abre. Se te ajudar, apoia aí. Na raiz o caminho é livre.
