# internal/sandbox

The sandbox module confines the steps of a local runner. A sandboxed step reads the system and
writes only its own run. The sandbox is Seatbelt on macOS and bubblewrap on Linux.

## Owns

- `internal/sandbox`: the `Sandbox` and `Policy` that every OS shares, and one `backend` for each
  OS in `backends`.
- `seatbelt.go` holds `seatbelt.sbpl`, the `mktemp.sh` shim, and the watch on the unified log
  that names what Seatbelt denied a failed step.
- `bubblewrap.go` holds the `bwrap` arguments and the preflight.

## Invariants

### One policy

- **Same policy on every OS.** There is one `Policy` for each run on every OS. Only the
  enforcement differs, through the OS's `backend`. Both argument builders compile on every OS, so
  their unit tests run on both CI hosts.
- **Paths cannot change the rules.** Seatbelt takes paths only as `-D` parameters, and each path is
  one `bwrap` argument, so a hostile path cannot add a rule. Held by
  `TestHostilePathsCannotChangeTheProfile` and `TestHostilePathsStayOneArgumentEach`.
- **Denials win.** Seatbelt applies the last rule that matches, so the deny rules come last.
  bwrap mounts the writes, then the pins, then the read-only paths, then the denials. It remounts
  its root read-only last. Held by `TestBubblewrapMountsWritesThenPinsThenReadOnlyPathsThenDenials`.
- **No new mount points.** bwrap hides a denied path only if it exists and a mount covers it. This
  means that bwrap never makes a mount point in a directory of the host.
- **Pins.** `Policy.Protecting` adds read-only paths during a run and pins the directories above
  them, so a step cannot move one away. Held by
  `TestSandboxedStepsCannotChangeTheHomeOnceItIsCloned` in `agentrunner`.

### What a step cannot reach

- **The runner's secrets.** The sandbox denies the runner's token outright. A step can never read
  the runner's data directory. Held by `TestReadableNeverExposesTheRunnersTokenOrData` and
  `TestStepsCannotReadTheRunnersToken`.
- **The real home.** Steps cannot read the user's real home.
- **Container engines.** The sandbox denies the sockets and state of container engines even under
  `Read` or `Write`. A step that reached one could start a container outside the sandbox.
- **Logins.** Neither backend has login rules, and `Options` has no login input. A sandboxed runner
  in login mode seeds the run's private home from outside the sandbox (`internal/runner`). This
  means that steps still read nothing in the real home, the keychain files included.
- **Sockets under Seatbelt.** A step can reach hosts over IP. Under Seatbelt it reaches no Unix
  socket outside its run except the DNS responder. Held by
  `TestStepsReachIPHostsButNoUnixSocketOutsideTheirRun`.
- **Sockets under bwrap.** Under bwrap a step reaches a socket at any path that it can see, and
  every abstract socket. The step shares the host's network namespace.

### Launchers

- **No `--die-with-parent`.** `bwrap` runs without `--die-with-parent`, because that flag would
  kill a timed-out step before its grace to clean up. Held by
  `TestSandboxedStepThatTimesOutGetsSIGTERMFirstAndKeepsItsUsage` in `internal/agentrunner`.
- **Absolute paths.** The runner calls each launcher by absolute path, so a `PATH` entry cannot
  stand in for it. `sandbox-exec` has a fixed path. `New` finds `bwrap` once and refuses a
  relative path.
- **Fail closed.** `New` refuses to start when the launcher cannot sandbox a trivial command, so
  a runner never runs a step without the sandbox that it promised.
- **The steps' user.** With `Options.User`, the steps' user, bwrap runs as that user, the check
  included. Root can make namespaces where another user cannot. A run then reads no path that
  the user cannot reach, because bwrap cannot mount one. Held by
  `TestReadableLeavesOutWhatTheStepUserCannotReach`.
- **One user for each sandbox.** A `Sandbox` serves one user, so a local runner with `step_users`
  makes one for each user.

## Tests

- `go test ./internal/sandbox` (contract). The tests that start real sandboxes run on macOS and
  Linux. They skip where the sandbox cannot run: inside another Seatbelt sandbox, or where
  `bwrap` is missing or cannot create user namespaces. CI's Linux job installs bubblewrap, so
  they run there.
