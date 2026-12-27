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

Found a hole? Open a private security advisory on GitHub, or an issue
without exploit details if advisories are off. Please do not post a
working exploit in public first.
