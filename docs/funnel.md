# Tailscale Funnel (embedded)

DeskDoor embeds a Tailscale node via `tsnet`. You do not need a separate
Tailscale client install for the basic path.

## Tailnet setup

1. Enable **MagicDNS** and **HTTPS Certificates** in the admin console.
2. Allow Funnel in Access controls, for example:

```json
"nodeAttrs": [
  {
    "target": ["autogroup:member"],
    "attr": ["funnel"]
  }
]
```

Narrow `target` to your user or tag if you prefer.

3. Open DeskDoor, create a session, use the public URL.

## Node state

- Identity persists across app restarts until you **Create new node** in
  Settings.
- `NODE_STATE_STALE` / `NODE_NEEDS_MACHINE_AUTH`: follow the on-screen
  cause and next step (PT/EN).
- TLS is pre-warmed (Let’s Encrypt) before the URL is treated as ready.

## Prefer no Tailscale account?

Run [self-hosted relay](relay.md) instead. There is no hosted DeskDoor
relay today.
