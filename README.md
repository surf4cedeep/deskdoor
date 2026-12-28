<p align="center"><img src="assets/cover.svg" alt="DeskDoor" width="1280"></p>

# DeskDoor

[![CI](https://github.com/surf4cedeep/deskdoor/actions/workflows/ci.yml/badge.svg)](https://github.com/surf4cedeep/deskdoor/actions/workflows/ci.yml)

[Português (BR)](README.pt-BR.md)

**Close the door, everything stops.**

Windows desktop · Linux core · macOS: no

Local [MCP](https://modelcontextprotocol.io/) gateway for your PC: embedded Tailscale node (`tsnet` + Funnel) or a self-hosted relay, per-session tools, explicit operator control. Nothing runs in the background — no daemon, no auto-start. Closing the app or **STOP ALL** tears down the tunnel, tokens, and child processes.

![DeskDoor panel](assets/panel.svg)

> [!WARNING]
> **Unsigned build:** `DeskDoor-Setup.exe` has no Authenticode signature yet. Windows SmartScreen will warn. Verify the published SHA-256 before running. **Auto-updates are not enabled** in current builds.

## Security in one paragraph

<<<<<<< HEAD
A session URL is a machine key for that session. L3 is same-user shell, like your own SSH. Protected paths and DLP are safety nets, not guarantees. Read [SECURITY.md](SECURITY.md) before handing a URL to any model.
=======
- **Embedded ingress (`tsnet` + Funnel or Zero-Config Relay)**:
  - Runs embedded inside `deskdoor-core`; keeps node identity across sessions and restarts, with one-click **Create new node** reset in Settings.
  - Optional **Zero-Config Relay** mode (`--relay-url` / `DESKDOOR_RELAY_URL` or in the Connect screen) backed by the included in-RAM `deskdoor-relay` server (`core/cmd/deskdoor-relay`) — no Tailscale account, DNS, or ACL needed, still auto-sleeping OFFLINE with zero background tunnels.
  - Fast stale/deleted-node detection (`NODE_STATE_STALE` / `NODE_NEEDS_MACHINE_AUTH`) with actionable cause + next step in PT and EN.
  - Pre-warms and validates the Let's Encrypt TLS certificate with retry before exposing the public URL.
  - Streamable HTTP MCP endpoint (`/mcp/<token>`) supporting `initialize` protocol negotiation, `tools/list`, `tools/call`, SSE streams, JSON-RPC batches, CORS preflight, and clean `404` on `/.well-known/*` OAuth discovery probes.
- **Freedom levels & fail-closed policy (`L0`–`L3`)**:
  - `L0_READ`: read-only inside the session workspace.
  - `L1_GUARDED`: writes and shell commands require explicit approval; session allowlist (`Allow pattern`) is restricted to simple, non-chained commands without shell metacharacters, path traversal, absolute paths, sensitive targets, or shell/interpreter binaries.
  - `L2_SCOPED`: automatic for files inside the workspace; shell/proc_start always require approval unless on your safe allowlist; external paths require approval.
  - `L3_UNCHAINED`: direct execution inside scope; protected paths (`.env`, `.ssh`, `.aws`, keys) remain blocked while locked, and the DeskDoor config directory is **always** blocked at every level.
- **Output DLP (secret redaction)**:
  - Automatically redacts private keys (PEM), provider tokens (AWS, GitHub, OpenAI, Anthropic, Google, Slack, Stripe, Tailscale), JWTs, `Authorization` headers, URL credentials, and explicit secret assignments from `fs_read`, `shell_exec`, aggregated MCP outputs, diffs, and errors before returning to the MCP client or logging to the stream.
- **Git Staging Workspace (optional per session)**:
  - Runs the session inside an ephemeral `git worktree` (`deskdoor/stage-*`) keeping the real repository untouched until the owner explicitly runs **Apply** (validated with `git apply --check`) or **Discard**; closing the session or triggering **STOP ALL** removes the worktree and branch with zero orphans.
- **Typed shell-less tools (`fs_search`, `git_read`, `test_run`)**:
  - Pure-Go workspace search (`fs_search`, automatically skipping protected paths), read-only typed Git (`git_read`: `status`, `diff`, `log`, `branch`), and typed test runners (`test_run`: `go`, `cargo`, `npm`, `pytest`) executed directly without spawning any shell, with strict argument validation and output DLP.
- **In-RAM Blackboard & Session Handoff (`blackboard_read`, `blackboard_write`, `session_handoff`)**:
  - Ephemeral per-workspace shared notes and structured handoff bundles (summary, next steps, blackboard snapshot, recent activity) kept 100% in RAM with DLP redaction — ready to transfer work between AI clients and wiped immediately on **STOP ALL** or shutdown.
- **Full action set**: `fs_glob` (gitignore-aware), `fs_search` with `file_glob`/`context_lines`/`files_only`, batch `fs_read`, atomic multi-file `fs_patch`, `fs_manage` (delete/move), background processes (`proc_start`/`proc_read`/`proc_stop`, killed on STOP ALL/close), `fs_read_image` (resized MCP image block), and `check_run` presets (`build`/`typecheck`/`lint`/`test`) or configurable `bin`+`args` — all under the same policy/approval/DLP/staging. Optional **compact mode** exposes only `deskdoor_read` + `deskdoor_act` so web AIs ask permission once; solo sessions hide blackboard/handoff.
- **Updates: not enabled yet.** The signed, user-approved updater code exists but stays fail-closed (maintainer public key embedded; signed manifest not hosted yet); it is not a shipped feature today.
- **MCP aggregation (local `stdio` + remote Streamable HTTP)**:
  - Persisted catalog (`upstreams.json`, `0600`) with ephemeral per-session runtime; servers only start when checked at session creation.
  - Mandatory `alias__` tool prefixing (reserved names blocked; never overrides `fs_list`, `fs_read`, `fs_write`, `shell_exec`).
  - Per-tool `enabled` + `require_approval` review (default: approve all; disabled tools are omitted from `tools/list`).
  - SHA-256 pinning of `name`/`description`/`inputSchema` with automatic blocking and diff-based re-approval on drift.
  - Tools only (`sampling` rejected; `resources` and `prompts` omitted).
  - Credentials stored exclusively in the OS vault (Windows DPAPI / Linux Secret Service, fail-closed if unavailable) and resolved in RAM only.
  - Local `stdio` MCPs start from a clean environment, run inside Job Objects / process groups, and are blocked when DeskDoor runs elevated (UAC/root).
  - Sessions with any remote HTTP MCP force approval on `shell_exec` and `fs_write` unless explicitly unlocked by checkbox.
- **Desktop app & Windows installer**:
  - Tauri v2 + React desktop UI (PT-BR and EN) with custom frameless titlebar, chronological execution stream, file-write undo, and global panic shortcut `Ctrl+Alt+Shift+K` (**STOP ALL**).
  - Standalone Windows installer (`DeskDoor-Setup.exe`) with silent install/uninstall and zero background services.
>>>>>>> origin/main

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
| ChatGPT (web) | Unsupported |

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

<<<<<<< HEAD
**Do I need a Tailscale account?** For Funnel, yes. Or run [deskdoor-relay](docs/relay.md) on a host you trust.

**Is there a hosted DeskDoor relay?** No.

**Are auto-updates on?** No.

=======
>>>>>>> origin/main
Not enabled in current builds. The maintainer Ed25519 public key is
embedded in the core, but the signed manifest is not hosted yet
(manifest URL still a placeholder), so the updater stays fail-closed;
until then, download new versions manually and verify the SHA-256.
See [docs/RELEASING.md](docs/RELEASING.md).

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
