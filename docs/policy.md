# Policy (L0–L3)

Policy is enforced in the Go core (`core/internal/policy`). The UI only
collects intent; the core decides allow / approve / deny.

## Levels

| Level | Files in workspace | Shell / proc_start | Outside workspace |
| --- | --- | --- | --- |
| **L0_READ** | Read only | Deny | Deny writes |
| **L1_GUARDED** | Writes need approval (or strict allowlist) | Approval or strict allowlist | Approval |
| **L2_SCOPED** | Automatic inside workspace | **Always approval** unless on the safe allowlist | Approval |
| **L3_UNCHAINED** | Direct in scope | Direct (same user) | Direct in scope |

L2 does **not** treat “cwd is the workspace” as containment for shell
effects. Metacharacters, redirects, and absolute paths inside a command
string are not a filesystem sandbox.

## Allowlist (L1 / L2 safe patterns)

Intended for simple, non-chained commands: no shell metacharacters, no
path traversal, no absolute sensitive targets, no shell/interpreter
binaries as the program. Exact rules live in the evaluator — treat the
allowlist as a convenience, not a jail.

## Protected paths

While locked: `.ssh`, `.aws`, `.env`, common key material, cloud CLIs,
password managers, npm credentials, and always the DeskDoor config
directory. Paths named *inside* a shell command string are not fully
parsed by policy at L3.

## TTL

- Default: **30 minutes** when `ttl_minutes` is omitted or `0`.
- Unlimited only with explicit `ttl_unlimited` (UI warns).
- Expired sessions are reaped; `GetByToken` rejects expired tokens.

## Rate limits (MCP POST)

| Key | Limit |
| --- | --- |
| Per session token | 120 POSTs / minute |
| Per source IP | 600 POSTs / minute |
| Invalid/expired token attempts per IP | 30 / minute → HTTP 429 |

GET/SSE and OPTIONS do not count. IP is `RemoteAddr` (no trust of
`X-Forwarded-For`).

## Remote MCP

Sessions that attach remote HTTP MCPs force approval on `shell_exec`
and `fs_write` unless the owner unlocks that explicitly.

## DLP

Output redaction is best-effort regex over known secret shapes. Encoded
or novel formats can pass. Not a guarantee.
