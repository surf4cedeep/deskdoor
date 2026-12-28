# Self-hosted relay

`deskdoor-relay` (`core/cmd/deskdoor-relay`) is an in-RAM relay so you
can expose MCP without a Tailscale account. You operate TLS and trust.

## Trust model

The relay **terminates TLS and sees MCP traffic**. Only use a host you
control or fully trust. Same capability-URL rules as Funnel: the URL is
the key.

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
