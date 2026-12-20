# internal/sandbox

The sandbox that a local runner can confine its steps with, so that a step reads the system and
writes only its own run: Seatbelt on macOS, bubblewrap on Linux.

## Owns

- `internal/sandbox`: the `Sandbox` and `Policy` that every OS shares, and one `backend` per OS in
  `backends`. `seatbelt.go` holds `seatbelt.sbpl`, the `mktemp.sh` shim and the watch on the
  unified log that names what Seatbelt denied a failed step. `bubblewrap.go` holds the `bwrap`
  arguments and the preflight.

## Invariants

- One `Policy` per run on every OS. Only the enforcement differs, through the OS's `backend`. Both
  argument builders compile on every OS, so their unit tests run on both CI hosts.
- Paths never change the sandbox's rules. Seatbelt takes them only as `-D` parameters
  (`TestHostilePathsCannotChangeTheProfile`), and each is one `bwrap` argument
  (`TestHostilePathsStayOneArgumentEach`).
- Denials win. Seatbelt applies the last matching rule, so the deny rules come last. bwrap
  mounts the writes, then the pins, then the read-only paths, then the denials, and remounts
  its root read-only last (`TestBubblewrapMountsWritesThenPinsThenReadOnlyPathsThenDenials`).
- bwrap hides a denied path only if it exists and a mount covers it, so it never makes a mount
  point in a directory of the host.
- `Policy.Protecting` adds read-only paths during a run and pins the directories above them. So a
  step cannot move one away (`TestSandboxedStepsCannotChangeTheHomeOnceItIsCloned` in `agentrunner`).
- The sandbox denies the runner's token outright, and a step can never read the runner's data
  directory
  (`TestReadableNeverExposesTheRunnersTokenOrData`, `TestStepsCannotReadTheRunnersToken`).
- Steps cannot read the user's real home. The sandbox denies the sockets and state of container
  engines even under `Read` or `Write`. A step that reached one could start a container outside
  the sandbox.
- Neither backend has login rules, and `Options` has no login input. A sandboxed runner in
  login mode seeds the run's private home from outside the sandbox (`internal/runner`). So steps
  still read nothing in the real home, the keychain files included.
- A step can reach hosts over IP. Under Seatbelt it reaches no Unix socket outside its run
  except the DNS responder (`TestStepsReachIPHostsButNoUnixSocketOutsideTheirRun`). Under
  bwrap it reaches a socket at any path it can see, and every abstract socket, because it shares
  the host's network namespace.
- `bwrap` runs without `--die-with-parent`, which would kill a timed-out step before its grace
  to clean up (`TestSandboxedStepThatTimesOutGetsSIGTERMFirstAndKeepsItsUsage` in
  `internal/agentrunner`).
- The runner calls each launcher by absolute path, so a `PATH` entry cannot stand in for it.
  `sandbox-exec` has a fixed one, and `New` finds `bwrap` once and refuses a relative path.
- `New` fails closed: it refuses to start when the launcher cannot sandbox a trivial command.
  With `Options.User`, the steps' user, bwrap runs as that user, the check included. Root can
  make namespaces where another user cannot. A run then reads no path that user cannot
  reach, because bwrap cannot mount one (`TestReadableLeavesOutWhatTheStepUserCannotReach`).
  A `Sandbox` serves one user, so a local runner with `step_users` makes one for each.

## Tests

- `go test ./internal/sandbox` (contract). The tests that start real sandboxes run on macOS and
  Linux. They skip where the sandbox cannot run: inside another Seatbelt sandbox, or where
  `bwrap` is missing or cannot create user namespaces. CI's Linux job installs bubblewrap, so
  they run there.
