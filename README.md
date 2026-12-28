<p align="center"><img src="assets/cover.svg" alt="DeskDoor" width="1280"></p>

# DeskDoor

[![CI](https://github.com/surf4cedeep/deskdoor/actions/workflows/ci.yml/badge.svg)](https://github.com/surf4cedeep/deskdoor/actions/workflows/ci.yml)

[Português (BR)](README.pt-BR.md)

**Close the door, everything stops.**

Windows desktop · Linux core · macOS: no

Local [MCP](https://modelcontextprotocol.io/) gateway for your PC: embedded Tailscale node (`tsnet` + Funnel) or a self-hosted relay, per-session tools, explicit operator control. Nothing runs in the background — no daemon, no auto-start. Closing the app or **STOP ALL** tears down the tunnel, tokens, and child processes.

![DeskDoor panel](assets/panel.svg)

![How DeskDoor works](assets/how.svg)

> [!WARNING]
> **Unsigned build:** `DeskDoor-Setup.exe` has no Authenticode signature yet. Windows SmartScreen will warn. Verify the published SHA-256 before running. From v0.1.2, **signed auto-updates are on, with your approval** — nothing downloads or installs without your click (see FAQ).

## Security in one paragraph

A session URL is a machine key for that session. L3 is same-user shell, like your own SSH. Protected paths and DLP are safety nets, not guarantees. Read [SECURITY.md](SECURITY.md) before handing a URL to any model.

## Quick start

**Windows (release artifact):** download `DeskDoor-Setup.exe` from [Releases](https://github.com/surf4cedeep/deskdoor/releases), verify SHA-256, install, enable [Funnel](docs/funnel.md) on your tailnet (or use a [relay](docs/relay.md)), create a session, paste the MCP URL into a supported client.

**From source:** [docs/building.md](docs/building.md).

Local MCP without Tailscale:

```bash
cd core && go run ./cmd/deskdoor-core --dev-addr 127.0.0.1:8787
```

Panic shortcut: `Ctrl+Alt+Shift+K` → **STOP ALL**.

## Connectors

| Client | Status |
| --- | --- |
| Claude (web) | Tested |
| Gemini (web) | Tested |
| Grok (web) | Tested |
| ChatGPT (web) | Not tested yet |

Details: [docs/connectors.md](docs/connectors.md).

## What it does (short)

- Freedom levels **L0–L3** with approvals and allowlists ([docs/policy.md](docs/policy.md))
- Native file/shell/git/test tools + optional compact mode ([docs/tools.md](docs/tools.md))
- Output DLP, optional Git staging worktree, MCP aggregation with schema pin
- TTL default **30 minutes** in core; unlimited only with an explicit flag
- **STOP ALL** (`Ctrl+Alt+Shift+K`) kills tunnel, tokens, and child processes

Architecture: [docs/architecture.md](docs/architecture.md).

## FAQ

**Does it run in the background?** No. No system service, no login item.

**Do I need a Tailscale account?** For Funnel, yes. Or run [deskdoor-relay](docs/relay.md) on a host you trust.

**Is there a hosted DeskDoor relay?** No.

**Are auto-updates on?** From v0.1.2, yes — with your approval.

The core checks the signed manifest (`signed.json`) attached to the
latest GitHub release and verifies its Ed25519 signature against the
maintainer public key embedded in the core. Nothing downloads without
explicit approval, the downloaded Setup is verified by size + SHA-256,
and the installer is never auto-executed. Builds 0.1.0/0.1.1 have no
manifest URL and update manually. See [docs/RELEASING.md](docs/RELEASING.md).

**Windows only?** Core builds for Windows and Linux; primary desktop/installer path is Windows. Linux desktop acceptance is still open on the roadmap.

**Is it free?** The software is Apache-2.0. Tailscale/Funnel and any VPS for a relay are your cost.

**What if someone gets my session URL?** They are the session until TTL, STOP ALL, or app close. Do not paste URLs into untrusted pages.

## Docs

| Doc | Topic |
| --- | --- |
| [SECURITY.md](SECURITY.md) | Threat model |
| [docs/policy.md](docs/policy.md) | L0–L3, TTL, rate limits |
| [docs/tools.md](docs/tools.md) | Tool inventory |
| [docs/funnel.md](docs/funnel.md) | Tailscale Funnel |
| [docs/relay.md](docs/relay.md) | Self-hosted relay |
| [docs/building.md](docs/building.md) | Build & test |
| [docs/RELEASING.md](docs/RELEASING.md) | Release & update signing |
| [ROADMAP.md](ROADMAP.md) | Before public release |
| [CONTRIBUTING.md](CONTRIBUTING.md) | Patches |
| [SUPPORT.md](SUPPORT.md) | How to ask for help |

## License

[Apache License 2.0](LICENSE)
