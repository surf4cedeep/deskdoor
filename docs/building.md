# Building from source

## Prerequisites

- Go 1.23+
- Node.js 20+
- Rust (stable) + [Tauri v2](https://v2.tauri.app/start/prerequisites/) deps for your OS
- For Funnel: Tailscale account with MagicDNS, HTTPS certs, Funnel ACL

## Commands (repo root)

```bash
# Core tests + cross-OS vet
npm run test:core
npm run vet:core

# Desktop frontend
npm --prefix desktop ci
npm --prefix desktop exec tsc -- --noEmit
npm --prefix desktop run build

# Go sidecar for current platform
npm run build:core

# Dev app
npm run dev
```

Windows installer (on Windows):

```bash
npm run build          # desktop no-bundle + Setup via scripts
# or
npm run build:installer
```

## MCP only (no Tailscale)

```bash
cd core
go run ./cmd/deskdoor-core --dev-addr 127.0.0.1:8787
```

## Release

See [RELEASING.md](RELEASING.md). From v0.1.2 the updater checks
the signed manifest of the latest GitHub release; every release
attaches its own `signed.json`.
