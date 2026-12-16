# cmd/jidoka

The `jidoka` binary: control plane, runner and step commands in one executable.

## Owns

- `cmd/jidoka`: `main`, which hides the environment of a control plane or a runner
  (`cli.HideEnvironment`), sets up signals and stdout and stderr, then calls
  [`cli.Execute`](../../internal/cli/AGENTS.md). It builds on macOS and Linux only.

## Invariants

- `main` holds no command logic. A command belongs in `internal/cli`.
- The release, the Dockerfiles and CI stamp the version with `-ldflags "-X main.version=..."`,
  so `version` stays a package-level `var` named `version` in `main`.
- On a pipe or socket, stdout and stderr are non-blocking duplicates, so an interrupt can end a
  write that a closed reader would otherwise block forever.

## Tests

- `go test ./cmd/jidoka` (e2e: builds the binary and runs `version` and `init`, and a runner
  whose environment no other process may read)
- The commands themselves are covered by `go test ./internal/cli` and `go test ./internal/e2e`.
