# Contributing

Small and solid beats big and clever.

## Rules of the product

- Nothing starts on its own. No daemon, no login item, no telemetry.
- New freedom for the AI needs a matching control for the owner.
- No decorative UI. If it does not change behavior, it does not ship.
- Never commit secrets, session URLs, tokens, or binaries that belong in Releases.

## Dev setup

See [docs/building.md](docs/building.md).

Before you open a PR:

```bash
npm run test:core
npm run vet:core
# if you touched desktop/
npm --prefix desktop ci
npm --prefix desktop exec tsc -- --noEmit
```

## Pull requests

- One change per PR. Plain-language description of what and why.
- Use the PR template checklist.
- Policy or tool surface changes must update `docs/policy.md` or
  `docs/tools.md` and a `CHANGELOG.md` Unreleased bullet when user-facing.
- UI strings: keep EN and PT-BR in sync when you touch visible copy.

## License

By submitting a contribution you agree it is licensed under the Apache
License 2.0 (see [LICENSE](LICENSE)), unless stated otherwise in writing.
