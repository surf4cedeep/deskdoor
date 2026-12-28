# Changelog

## 0.1.3 - 2026-12-28

- Typed runner: timeouts and errors now kill the whole process tree,
  not just the direct child.
- Relay: per-connection deadlines, real client IP handling, and
  connection/message caps; a late success no longer masks an error.
- Security hygiene: DLP redaction, allowlist and sudo hardening, and
  tighter size/count caps across tools.
- Allowlist: safe-command suggestions no longer propose dangerous
  commands.
- Funnel auth URL is validated before opening; removal docs added.
- Installer: `windows` crate updated to 0.62.2.

## 0.1.2 - 2026-12-28

- Updates: signed-manifest check active from this version. The core
  reads `signed.json` from the latest GitHub release, verifies the
  Ed25519 signature before decoding, downloads only after explicit
  approval, verifies size + SHA-256, and never auto-executes the
  installer. Builds 0.1.0/0.1.1 have no manifest URL and update
  manually.
- Release tooling: `deskdoor-sign -priv-file` signs from the labeled
  private-key file (key never in argv/logs) and refuses to sign if
  the public half does not match the embedded key.

## 0.1.1 - 2026-12-28

- Approvals: the taskbar button now flashes while an approval is
  pending and the window is minimized or unfocused (urgency hint on
  Linux). Focusing stops it; minimizing again without deciding
  restarts it; deciding, expiring or cancelling stops it.
- MCP: long tool calls stream progress notifications while waiting
  for approval or executing, so clients do not time out; expired
  approvals now say so instead of failing silently.
- Build: local filesystem paths are remapped out of the release
  binaries (Rust --remap-path-prefix, Go -trimpath).

## Unreleased

- Docs/repo: lean README (EN/PT) with FAQ; docs for architecture,
  policy, tools, connectors, funnel, relay, building; issue/PR
  templates, CODEOWNERS, label catalog; expanded CONTRIBUTING/SUPPORT.
- Security: L2 `shell_exec`/`proc_start` now require approval unless
  they match the safe allowlist (cwd alone does not contain shell
  effects); child processes get a cleaned environment; protected
  paths expanded (Azure, gcloud, gh, 1Password, Bitwarden, npm).
- Security: per-token MCP rate limit (120 POSTs/min, 429 above);
  TTL default enforced in the core (omitted/`0` = 30 minutes; no
  limit only via the explicit `ttl_unlimited` flag, UI warns).
- CI: govulncheck, staticcheck, CodeQL, Dependabot, npm audit,
  cargo check; release workflow builds the Windows Setup with hashes
  and provenance.
- Full action set: `fs_glob`, upgraded `fs_search`, batch `fs_read`,
  atomic `fs_patch`, `fs_manage`, background `proc_*`, `fs_read_image`,
  `check_run`.
- Compact mode (`deskdoor_read` + `deskdoor_act`) and solo sessions
  hiding blackboard/handoff.
- Output DLP, Git staging workspace, typed shell-less tools,
  blackboard/handoff, self-hosted relay, signed user-approved updates
  (public key embedded; signed manifest active from v0.1.2).
- MCP aggregation (local stdio + remote HTTP) with schema pinning and
  OS-vault credentials.

## 0.1.0 â€” 2026-12-26

- First build. Panel, sessions L0â€“L3, approvals, stream with undo.
- Embedded Tailscale node with Funnel; disposable session URL.
- L3 with admin, same user. Session lifetime with no forced limit.
- Tray mode, settings, GitHub and support wallet links.
- Interface in Portuguese or English, from the system language.
- Windows and Linux core.
