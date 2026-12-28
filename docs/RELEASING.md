# Releasing DeskDoor

Nothing here publishes by itself. A release is a maintainer decision.

## Update-signing key (offline, maintainer only)

The maintainer Ed25519 keypair was generated on 2026-12-27 on the
maintainer's machine. The **public** key is embedded in
`core/internal/updater/updater.go` (`DefaultPublicKeyHex`):

```
c2f5b9c8a866fb905a06365fdc7074768f0e929929ec7fcd693196f8fc5da8b8
```

The **private** key lives only in a protected local file outside this
repository (restricted ACL, maintainer account only). It is never
committed, pasted into chat, or put in CI secrets. Losing it means
shipping a new public key in a new build; there is no recovery path
by design. Back it up offline (paper / encrypted drive) apart from
the PC.

Updates are still **fail-closed** today: `DefaultManifestURL` in
`core/internal/updater/updater.go` is an empty placeholder, so no
update check can succeed until a release sets the real HTTPS URL of
the signed manifest (for example
`https://SEU-DOMINIO/deskdoor/signed.json` — replace with the real
host before shipping). There are no environment overrides for the
manifest URL or verification key: builds only trust the embedded
defaults, so a stray `DESKDOOR_UPDATE_*` variable cannot redirect
updates to a self-signed manifest.

Per release:

1. Build the signer from source on the maintainer machine:
   `go -C core build -o deskdoor-sign ./cmd/deskdoor-sign`
2. Write `manifest.json` (`version`, `published_at`, `notes`,
   `artifacts` keyed by platform with `url`, `sha256`, `size`).
3. Sign it offline with the private key:
   `./deskdoor-sign -in manifest.json -priv-hex <hex> -out signed.json`
4. Host `signed.json` at the manifest URL and the artifacts at their
   URLs, and set `DefaultManifestURL` to that HTTPS URL in the
   release build. The app verifies the Ed25519 signature before
   decoding, blocks downgrades, downloads only after explicit user
   approval, and verifies size + SHA-256. It never auto-executes
   the installer.

## CI / release artifacts

- `.github/workflows/ci.yml` — Go tests + vet (Windows/Linux),
  govulncheck, staticcheck, coverage gate, desktop typecheck/build
  and a Tauri build smoke on Windows; actions pinned by SHA.
- `.github/workflows/release.yml` — on a `v*` tag (or manual
  dispatch): builds core/relay/sign binaries for Windows + Linux and
  the Windows Setup, writes `SHA256SUMS.txt`, and attaches build
  provenance (`actions/attest-build-provenance`). Verify a download
  against `SHA256SUMS.txt` and the provenance attestation before
  running it. The Setup is not Authenticode-signed yet; SmartScreen
  will warn.

## Pre-publish checklist

- [ ] No secrets, backups, evidence folders, or binaries in the tree
      (`.gitignore` covers the known shapes, including the private
      update key file; still eyeball `git status`).
- [ ] README PT/EN match the shipped tool list and connector matrix.
- [ ] Manifest URL set to the real HTTPS host and signed manifest
      hosted, or updates honestly fail-closed.
- [ ] Checksums + provenance attached to the release.
