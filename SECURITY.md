# Security

DeskDoor gives web AIs access to your PC. Treat a session link like a key
to the machine, because at L3 it is one.

- Sessions are ephemeral. Closing the app kills the tunnel, the tokens
  and every child process.
- L3 runs with admin, same user, like your own SSH. Only hand it to an
  AI you trust, on a folder you chose.
- Protected paths (`.ssh`, `.aws`, `.env`, key files) stay locked unless
  you unlock them for that session.
- Output DLP redacts known secret formats on the way out; it is a
  safety net, not a guarantee — unformatted/encoded secrets can pass.
- Aggregated MCP tools are schema-pinned; drift blocks until re-approved.
- `Ctrl+Alt+Shift+K` or STOP ALL cuts everything at once.

## Threat model

- **Capability URL:** auth is the per-session `/mcp/<token>` URL
  (192-bit random token). Anyone with the URL is the session — no
  second factor, no client pinning. Treat it like a machine key;
  it dies with the session, TTL, STOP ALL, or closing the app.
  POSTs are rate-limited per token (120/min) and per source IP
  (600/min); invalid/expired-token attempts are limited to 30/min
  per IP, then HTTP 429.
- **TTL:** enforced in the core, not just the UI: omitted/`0`
  `ttl_minutes` means the 30-minute default. No limit requires the
  explicit `ttl_unlimited` flag (the UI sends it only for `0`, with a
  warning); a forgotten infinite session is an open door until the
  app closes.
- **Levels:** L0 read-only. L1 guarded (approval or a strict
  owner-approved allowlist). L2 automatic file work inside the
  workspace, but `shell_exec`/`proc_start` always need approval
  unless they match the safe allowlist — a shell's working directory
  does not contain its effects. The same rule covers `check_run`
  with a free `bin`+`args` (arbitrary execution; the full command is
  shown on the approval card); typed presets/`test_run` run
  automatically in L2 and therefore execute workspace code (tests,
  build scripts) without a click — that is the L2 tradeoff, and
  preset extra args cannot be flags. Writes inside `.git` are denied
  below L3-unlocked, and every git DeskDoor invokes runs with
  executable config neutralized (fsmonitor, hooks, external diff).
  L3 is full shell, same user, like your own SSH; protected paths
  only hold while locked, and paths named inside a shell command are
  not parsed by policy.
- **Child environment:** spawned processes get a cleaned environment
  (operational allowlist); owner tokens in the app environment are
  not inherited.
- **DLP:** output redaction is best-effort regex over known secret
  formats. Encoded or unformatted secrets can pass.
- **Relay:** the self-hosted relay terminates TLS and sees MCP
  traffic. Only use a relay you operate or trust; Tailscale Funnel
  avoids a third-party relay.
- **CORS:** `Access-Control-Allow-Origin: *` is required for web AI
  clients; it means any page holding the URL could call it. Never
  paste a session URL into an untrusted page.
- **Updates:** from v0.1.2 the core checks the signed manifest
  (`signed.json`) of the latest GitHub release and verifies its
  Ed25519 signature against the maintainer public key embedded in
  the core before decoding. Downloads need explicit user approval,
  are verified by size + SHA-256, and the installer is never
  auto-executed. Builds 0.1.0/0.1.1 have no manifest URL and update
  manually. Environment variables cannot override the manifest URL
  or the verification key.
  The Windows Setup is not Authenticode-signed yet; SmartScreen will warn.

Found a hole? Open a private security advisory on GitHub, or an issue
without exploit details if advisories are off. Please do not post a
working exploit in public first.
