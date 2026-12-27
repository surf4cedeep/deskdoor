# Roadmap

No dates. Order is intent, not a promise.

## Before first public release

- Maintainer generates the offline Ed25519 update-signing key, hosts the
  signed manifest, and injects public key + manifest URL into the
  release build (see `docs/RELEASING.md`). Until then updates fail closed.
- Native Linux desktop runtime acceptance.
- Real UAC/admin acceptance on Windows.
- Short demo video in the README (placeholder there today).

## After that

- Hosted zero-config relay, only if revenue covers it. Self-hosted
  `deskdoor-relay` and Tailscale Funnel work today at no cost.
- Code signing for the Windows installer when adoption justifies it.

## Not planned

- Running in the background or starting with the system. Nothing
  starts on its own — that is the product.
- A DeskDoor account or cloud. Your machine, your tailnet (or your relay).
