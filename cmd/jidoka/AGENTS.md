# cmd/jidoka

The `jidoka` binary: the control plane, runner and step commands in one executable.

## Owns

- `cmd/jidoka`: `main`. It hides the environment of a control plane or a runner
  (`cli.HideEnvironment`), and sets up signals, stdout and stderr. Then it calls
  [`cli.Execute`](../../internal/cli/AGENTS.md). It builds on macOS and Linux only.

## Invariants

- **No logic in `main`.** `main` holds no command logic. A command belongs in `internal/cli`,
  where its tests are.
- **Version stamp.** The release, the Dockerfiles and CI stamp the version with
  `-ldflags "-X main.version=..."`. `version` must stay a package-level `var` named `version` in
  `main`, or the stamp does nothing.
- **Web app.** A binary for people is built with `-tags webapp`. Without the tag, it serves a page that
  says how to build the web app.
- **Writes that can end.** On a pipe or socket, stdout and stderr are non-blocking duplicates.
  A write to a closed reader could otherwise block forever. With the duplicates, an interrupt can
  end the write.

## Tests

- `go test ./cmd/jidoka` (e2e). It builds the binary and runs `version` and `init`. It also runs
  a runner whose environment no other process can read.
- `go test ./internal/cli` and `go test ./internal/e2e` cover the commands themselves.
