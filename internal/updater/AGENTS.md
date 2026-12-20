# internal/updater

`jidoka update`: replace the running binary with a release from GitHub.

## Owns

- `internal/updater`: `Update`, which finds the release, downloads and checks its archive, and
  swaps the executable.

## Invariants

- `Update` refuses a version that is not `vX.Y.Z` before any network access
  (`TestUpdateRejectsInvalidVersionBeforeNetworkAccess`).
- `checksums.txt` must carry a valid Ed25519 signature, `checksums.txt.sig`, by the release key.
  The binary embeds the key's public half from `release-key.pem`. `Update` checks the signature
  before it downloads anything else (`TestUpdateRefusesChecksumsNotSignedByTheReleaseKey`).
  The `Release` workflow signs with the
  `RELEASE_SIGNING_KEY` secret, and `scripts/verify-release.sh` checks the signature against
  the same file.
- The archive's SHA-256 must match its line in the release's `checksums.txt` before `Update`
  writes anything. A mismatch leaves the executable untouched
  (`TestUpdateChecksumFailureLeavesExecutableUntouched`).
- `Update` refuses a release older than the running version unless `AllowDowngrade` is set
  (`jidoka update --allow-downgrade`). So nobody can pass off an old signed release as the latest
  (`TestUpdateRefusesADowngradeUnlessAllowed`). A running version that is not
  semver, such as a local build, can update to anything.
- `Update` writes the new binary to a temporary file beside the symlink's target, then renames
  it over the target. The swap is atomic, and the installation's links stay
  (`TestReplaceExecutablePreservesSymlinks`).
- Every download has a size limit.
- The archive name `jidoka_<version>_<os>_<arch>.tar.gz` and `checksums.txt` are what
  `scripts/release.sh` writes, and `checksums.txt.sig` is what the `Release` workflow writes.
  Change them together.

## Tests

- `go test ./internal/updater` (contract, against an `httptest` server)
