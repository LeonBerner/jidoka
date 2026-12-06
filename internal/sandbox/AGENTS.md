# internal/sandbox

The macOS Seatbelt profile a local runner can confine its steps with, so a step reads the
system and writes only its own run.

## Owns

- `internal/sandbox`: `seatbelt.sbpl`, the `Policy` and `Seatbelt` that build its parameters,
  the `mktemp.sh` shim, and the watch that names what the sandbox denied a failed step.

## Invariants

- The profile denies by default. Paths reach it only as `-D` parameters, so no path can change
  the profile text (`TestHostilePathsCannotChangeTheProfile`).
- Seatbelt applies the last matching rule, so the deny rules come last. The runner's token is
  denied outright and its data directory is never readable
  (`TestReadableNeverExposesTheRunnersTokenOrData`, `TestStepsCannotReadTheRunnersToken`).
- Steps cannot read the user's real home. Container-engine sockets and state are denied even
  under `Read` or `Write`, since a step that reached one could start a container outside the sandbox.
- A step can reach hosts over IP, but no Unix socket outside its run except the DNS responder
  (`TestStepsReachIPHostsButNoUnixSocketOutsideTheirRun`).
- `sandbox-exec` is always called by absolute path, so a `PATH` entry cannot stand in for it.
- Imports only runner-side modules and the shared kernel (`TestImportsFollowTheDependencyRule`).

## Tests

- `go test ./internal/sandbox` (contract). The `_darwin_test.go` files run only on macOS and
  skip where Seatbelt cannot run, such as inside another sandbox.
