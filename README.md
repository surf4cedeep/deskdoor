<p align="center"><img src="assets/cover.svg" alt="DeskDoor" width="1280"></p>

# DeskDoor

[Português (BR)](README.pt-BR.md)

**Close the door, everything stops.**

Local MCP gateway with an embedded Tailscale node (`tsnet` + Funnel), per-session MCP aggregation, OS-vault secret storage, and explicit operator control.

Nothing runs in the background: no daemon, no auto-start, no silent connections. The tunnel only turns on when you create a session, auto-sleeps when all sessions close, and tears down every child process tree when you close the app or hit **STOP ALL**.

![DeskDoor panel](assets/panel.svg)

> [!WARNING]
> **Unsigned build:** `DeskDoor-Setup.exe` has no Authenticode signature yet, so Windows SmartScreen will warn on first run. Verify the published SHA-256 before running it. Auto-updates are **not enabled** in current builds.

## What is implemented today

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

## Prerequisites (building from source)

- Go 1.23+
- Node.js 20+
- Rust (stable) + Tauri v2 prerequisites for Windows or Linux
- A Tailscale account with **MagicDNS**, **HTTPS Certificates**, and **Funnel** enabled in the Tailnet ACL

## Build & test

```bash
# 1. Go dependencies, tests, and cross-OS vet
cd core
go test -v ./...
GOOS=windows GOARCH=amd64 go vet ./...
GOOS=linux GOARCH=amd64 go vet ./...
cd ..

# 2. Desktop frontend dependencies, typecheck, and bundle
npm --prefix desktop install
npm --prefix desktop exec tsc -- --noEmit
npm --prefix desktop run build

# 3. Build Go sidecar for current target
npm run build:core

# 4. Run in development mode
npm run dev
```

## Local MCP server test without Tailscale

```bash
cd core
go run ./cmd/deskdoor-core --dev-addr 127.0.0.1:8787
```

## Global panic shortcut

- `Ctrl+Alt+Shift+K`: triggers **STOP ALL** directly in the Go core (closes the tunnel, clears in-memory sessions, disconnects aggregated MCPs, and kills all child process trees).

## Connector matrix (honest status)

| Client | Status |
| --- | --- |
| Claude (web) | Tested end to end: list/read/write/shell passed live |
| Gemini (web) | Tested end to end, including compact mode (`deskdoor_read`/`deskdoor_act`) |
| Grok (web) | Tested end to end: list/read/write/shell passed live |
| ChatGPT (web) | **Unsupported** until validated end to end |
| Other MCP clients | Streamable HTTP; untested unless listed above |

## Tailscale Funnel in 60 seconds

1. In the Tailscale admin console, enable **MagicDNS** and **HTTPS
   Certificates** for your tailnet.
2. In **Access controls**, allow Funnel for your user, e.g. merge into
   your policy: `"nodeAttrs": [{ "target": ["autogroup:member"], "attr": ["funnel"] }]`
   (narrow the target to your own user/tag if you prefer).
3. Open DeskDoor, create a session, paste the session URL into your AI
   client. No separate Tailscale install: the node is embedded.

Prefer no Tailscale account? Run the included `deskdoor-relay` on a
machine you control and point DeskDoor at its HTTPS URL. There is no
hosted DeskDoor relay today.

## Demo

<!-- TODO(maintainer): short demo video/GIF goes here. Not recorded yet. -->
Demo video: not recorded yet.

## Updates

Not enabled in current builds. The maintainer Ed25519 public key is
embedded in the core, but the signed manifest is not hosted yet
(manifest URL still a placeholder), so the updater stays fail-closed;
until then, download new versions manually and verify the SHA-256.
See [docs/RELEASING.md](docs/RELEASING.md).
