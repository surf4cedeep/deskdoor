# Architecture

DeskDoor is a local MCP gateway: a Tauri desktop shell talks to a Go
core over IPC. The core owns sessions, policy, execution, and the
public MCP HTTP endpoint.

```text
┌─────────────┐   IPC    ┌──────────────────┐
│  desktop    │◄────────►│  deskdoor-core   │
│  (Tauri UI) │          │  sessions/policy │
└─────────────┘          │  executor / DLP  │
                         │  MCP HTTP server │
                         └────────┬─────────┘
                                  │
              ┌───────────────────┼───────────────────┐
              ▼                   ▼                   ▼
        tsnet + Funnel      deskdoor-relay      127.0.0.1 dev
        (Tailscale)         (self-hosted)       (--dev-addr)
              │                   │                   │
              └───────────────────┴───────────────────┘
                                  │
                         /mcp/<session-token>
                                  │
                            AI / MCP client
```

## Process model

- Nothing starts with the OS. Closing the app kills the tunnel, all
  in-memory sessions, aggregated MCP children, and process trees.
- **STOP ALL** (`Ctrl+Alt+Shift+K`) is the same kill path from the UI.
- Child processes get a cleaned environment (operational allowlist),
  not the full owner shell environment.

## Auth surface

Auth is the capability URL: `/mcp/<token>` (192-bit random). Anyone
with the URL is the session. There is no second factor and no client
pinning. See [SECURITY.md](../SECURITY.md).

## Policy and tools

- Levels L0–L3: [policy.md](policy.md)
- Native tool inventory: [tools.md](tools.md)
