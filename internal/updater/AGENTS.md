# internal/updater

`jidoka update`: replace the running binary with a release from GitHub.

## Owns

- `internal/updater`: `Update`, which finds the release, downloads and checks its archive, and
  swaps the executable.

## Invariants

- A version that is not `vX.Y.Z` is refused before any network access
  (`TestUpdateRejectsInvalidVersionBeforeNetworkAccess`).
- The archive's SHA-256 must match its line in the release's `checksums.txt` before anything is
  written. A mismatch leaves the executable untouched
  (`TestUpdateChecksumFailureLeavesExecutableUntouched`).
- The new binary goes to a temporary file beside the symlink's target, then is renamed over it,
  so the swap is atomic and the installation's links stay (`TestReplaceExecutablePreservesSymlinks`).
- Every download has a size limit.
- The archive name `jidoka_<version>_<os>_<arch>.tar.gz` and `checksums.txt` are what
  `scripts/release.sh` writes. Change them together.

## Tests

- `go test ./internal/updater` (contract, against an `httptest` server)
