# Changelog

## Unreleased

- Updates: maintainer Ed25519 public key embedded in the core
  (private key offline, outside the repo); signed manifest not
  hosted yet, so updates remain fail-closed until its HTTPS URL
  is configured.

<<<<<<< HEAD
- Docs/repo: lean README (EN/PT) with FAQ; docs for architecture,
  policy, tools, connectors, funnel, relay, building; issue/PR
  templates, CODEOWNERS, label catalog; expanded CONTRIBUTING/SUPPORT.
=======
>>>>>>> origin/main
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
  (public key embedded; fail-closed until the signed manifest is hosted).
- MCP aggregation (local stdio + remote HTTP) with schema pinning and
  OS-vault credentials.

## 0.1.0 — 2026-12-26

- First build. Panel, sessions L0–L3, approvals, stream with undo.
- Embedded Tailscale node with Funnel; disposable session URL.
- L3 with admin, same user. Session lifetime with no forced limit.
- Tray mode, settings, GitHub and support wallet links.
- Interface in Portuguese or English, from the system language.
- Windows and Linux core.
