# internal/updater

The updater module is `jidoka update`. It replaces the running binary with a release from GitHub.

## Owns

- `internal/updater`: `Update`, which finds the release, downloads and checks its archive, and
  swaps the executable.

## Invariants

### Checks before any write

- **Version form.** `Update` refuses a version that is not `vX.Y.Z` before any network access.
  Held by `TestUpdateRejectsInvalidVersionBeforeNetworkAccess`.
- **Signed checksums.** `checksums.txt` must carry a valid Ed25519 signature,
  `checksums.txt.sig`, by the release key. The binary embeds the key's public half from
  `release-key.pem`. `Update` checks the signature before it downloads anything else. Held by
  `TestUpdateRefusesChecksumsNotSignedByTheReleaseKey`.
- **The archive's hash.** The archive's SHA-256 must match its line in the release's
  `checksums.txt` before `Update` writes anything. A mismatch leaves the executable untouched.
  Held by `TestUpdateChecksumFailureLeavesExecutableUntouched`.
- **No silent downgrades.** `Update` refuses a release older than the running version unless
  `AllowDowngrade` is set (`jidoka update --allow-downgrade`). This means that nobody can pass off
  an old signed release as the latest. A running version that is not semver, such as a local
  build, can update to anything. Held by `TestUpdateRefusesADowngradeUnlessAllowed`.
- **Size limits.** Every download has a size limit.

### The swap

- **Atomic and link-safe.** `Update` writes the new binary to a temporary file beside the symlink's
  target, then renames it over the target. This means that the swap is atomic, and the
  installation's links stay. Held by `TestReplaceExecutablePreservesSymlinks`.

### Release files

These names must match what the release writes. Change them together.

| File | Written by |
| --- | --- |
| `jidoka_<version>_<os>_<arch>.tar.gz` | `scripts/release.sh` |
| `checksums.txt` | `scripts/release.sh` |
| `checksums.txt.sig` | the `Release` workflow, with the `RELEASE_SIGNING_KEY` secret |

`scripts/verify-release.sh` checks the signature against the same `release-key.pem`.

## Tests

- `go test ./internal/updater` (contract, against an `httptest` server)
