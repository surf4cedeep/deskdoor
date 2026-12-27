# Releasing DeskDoor

Nothing here publishes by itself. A release is a maintainer decision.

## Update-signing key (offline, maintainer only)

Updates are **fail-closed** today: `DefaultManifestURL` and the embedded
public key in `core/internal/updater/updater.go` are empty, so no update
check can succeed until a release build injects both. Never commit a
private key, and never generate one on a shared/CI machine.

1. On an offline machine you control, build the signer from source:
   `go -C core build -o deskdoor-sign ./cmd/deskdoor-sign`
2. Generate the pair there: `./deskdoor-sign -genkey`
   It prints `PUBLIC_KEY_HEX=...` and `PRIVATE_KEY_HEX=...` once.
3. Store the private key offline (paper / encrypted drive, apart from
   this repo). It is never pasted into chat, CI secrets, or the repo.
4. Inject only the **public** key and manifest URL into the release
   build (constants in `core/internal/updater/updater.go`, or the
   `DESKDOOR_UPDATE_PUBKEY_HEX` / `DESKDOOR_UPDATE_MANIFEST_URL`
   environment overrides for testing). Manifest URL must be HTTPS.
5. Per release, write `manifest.json` (`version`, `published_at`,
   `notes`, `artifacts` keyed by platform with `url`, `sha256`, `size`),
   sign it offline:
   `./deskdoor-sign -in manifest.json -priv-hex <hex> -out signed.json`
6. Host `signed.json` at the manifest URL and the artifacts at their
   URLs. The app verifies the Ed25519 signature before decoding,
   blocks downgrades, downloads only after explicit user approval, and
   verifies size + SHA-256. It never auto-executes the installer.

Losing the private key means shipping a new public key in a new build;
there is no recovery path by design.

## CI / release artifacts

- `.github/workflows/ci.yml` — Go tests + vet (Windows/Linux) and
  desktop typecheck/build on Windows and Linux.
- `.github/workflows/release.yml` — on a `v*` tag (or manual dispatch):
  builds core/relay/sign binaries for Windows + Linux, writes
  `SHA256SUMS.txt`, and attaches build provenance
  (`actions/attest-build-provenance`). Verify a download against
  `SHA256SUMS.txt` and the provenance attestation before running it.
- The Windows installer (`DeskDoor-Setup.exe`) is built from source
  with `npm run build` on Windows; do not upload a locally built `.exe`
  as a release asset without its checksum + provenance.

## Pre-publish checklist

- [ ] No secrets, backups, evidence folders, or binaries in the tree
      (`.gitignore` covers the known shapes; still eyeball `git status`).
- [ ] README PT/EN match the shipped tool list and connector matrix.
- [ ] Update key/manifest injected, or updates honestly fail-closed.
- [ ] Checksums + provenance attached to the release.
