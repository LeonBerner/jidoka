# internal/runner

A run's workspace, its steps as supervised processes, and its event log. Every runner kind
uses it.

## Owns

- `internal/runner`: preparing the workspace and private home, running each step, the event log
  (`events.jsonl`), reading the control files a step leaves, gate checkpoints, and the merge
  hand-off pipe.

## Invariants

- `workspaceGit` is the only way runner code runs git (`TestOnlyWorkspaceGitRunsGit`). It turns
  off hooks, filters, drivers, helpers, signing and command-running transports, and never looks
  inside submodules, because a step can write anything into `.git`.
- Treat a step's control directory as hostile. `readControlBytes` opens no link, only a regular
  file, within a size limit. Read control files through it.
- Only a step whose whole command is `jidoka merge` (`runnerv1.ParseMergeStep`) gets the hand-off
  pipe on fd 3, and it accepts exactly one `Ship` with no unknown fields ([ARCHITECTURE.md](../../ARCHITECTURE.md)).
- A timeout or cancel stops the step's whole process tree: SIGTERM, then a kill after `stopGrace`.
- A checkpoint over `runnerv1.MaxPatchBytes` fails closed. It is never cut short.
- Imports only runner-side modules and the shared kernel (`TestImportsFollowTheDependencyRule`).

## Tests

- `go test ./internal/runner` (contract). It sets its own git config, so commit signing does not
  matter. The process tests run on macOS and Linux only; the `_darwin_test.go` checkpoint test
  skips where Seatbelt cannot run.
