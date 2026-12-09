# internal/updater

`jidoka update`: replace the running binary with a release from GitHub.

## Owns

- `internal/updater`: `Update`, which finds the release, downloads and checks its archive, and
  swaps the executable.

## Invariants

- A version that is not `vX.Y.Z` is refused before any network access
  (`TestUpdateRejectsInvalidVersionBeforeNetworkAccess`).
- `checksums.txt` must carry a valid Ed25519 signature, `checksums.txt.sig`, by the release key
  whose public half is embedded from `release-key.pem`, before anything else is downloaded
  (`TestUpdateRefusesChecksumsNotSignedByTheReleaseKey`). The `Release` workflow signs with the
  `RELEASE_SIGNING_KEY` secret, and `scripts/verify-release.sh` checks the signature against
  the same file.
- The archive's SHA-256 must match its line in the release's `checksums.txt` before anything is
  written. A mismatch leaves the executable untouched
  (`TestUpdateChecksumFailureLeavesExecutableUntouched`).
- A release older than the running version is refused unless `AllowDowngrade` is set
  (`jidoka update --allow-downgrade`), so an old release that was signed cannot be passed off
  as the latest (`TestUpdateRefusesADowngradeUnlessAllowed`). A running version that is not
  semver, such as a local build, can update to anything.
- The new binary goes to a temporary file beside the symlink's target, then is renamed over it,
  so the swap is atomic and the installation's links stay (`TestReplaceExecutablePreservesSymlinks`).
- Every download has a size limit.
- The archive name `jidoka_<version>_<os>_<arch>.tar.gz` and `checksums.txt` are what
  `scripts/release.sh` writes, and `checksums.txt.sig` is what the `Release` workflow writes.
  Change them together.

## Tests

- `go test ./internal/updater` (contract, against an `httptest` server)
