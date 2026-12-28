# Self-hosted relay

`deskdoor-relay` (`core/cmd/deskdoor-relay`) is an in-RAM relay so you
can expose MCP without a Tailscale account. You operate TLS and trust.

## Trust model

The relay **terminates TLS and sees MCP traffic**. Only use a host you
control or fully trust. Same capability-URL rules as Funnel: the URL is
the key.

**Tunnel creation is anonymous.** There is no provisioning token:
anyone who can reach the relay can create a tunnel and serve their own
content under your relay domain (for example a phishing page at
`/t/<their-tunnel>/`). They cannot reach your PC — forwarding only
delivers to whoever holds that tunnel's secret, and your sessions
still require their own token — but the abuse lands on your domain
and your bill. Only run a relay for yourself or people you trust;
do not publish a shared relay expecting DeskDoor to gate it.

Built-in limits bound the damage, they do not remove it: at most 64
tunnels (16 per source IP, 20 creations/minute/IP), 32 pending calls
per tunnel (512 total), 4 MiB bodies, idle tunnels reaped after
90 s. Calls time out after at most 65 s, and that deadline cancels
the pending approval/execution on the PC — approving late does
nothing. SSE streams do not cross the relay (GET returns 405; MCP
clients fall back to POST).

The relay forwards the caller's real TCP address to the core for
rate limiting and audit; `X-Forwarded-For` and friends are ignored
(they can be forged). If you put the relay behind your own reverse
proxy, the core sees the proxy's address for everyone — rate-limit
buckets collapse to one. Prefer exposing the relay directly over
TLS, or accept that tradeoff knowingly.

## Run

Build from `core`:

```bash
go -C core build -o deskdoor-relay ./cmd/deskdoor-relay
```

Point DeskDoor at the HTTPS URL via Connect UI, `--relay-url`, or
`DESKDOOR_RELAY_URL`.

Sessions still auto-sleep when idle and tear down when the app closes;
the relay does not keep a permanent tunnel by itself in the product
model.
