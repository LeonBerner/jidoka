# internal/e2e

End-to-end tests of the whole run path. It holds only tests.

## Owns

- `internal/e2e`: tests that start the real control plane on SQLite, a real local runner and the
  starter factory in `examples/factory`, against a fake `claude`, a fake `gh`
  ([internal/fakegh](../fakegh)), a fake Forgejo ([internal/fakeforgejo](../fakeforgejo)) and a
  local Git remote.

## Invariants

- Only what lies outside Jidoka is fake: the agent, the forge and the Git remote. Steps run a
  `jidoka` that `TestMain` builds from this tree. A change to the shipped pipelines shows up here.
- Waits run until just before the test binary's deadline (`waitDeadline`), not for a fixed time,
  and fail at once when a job ends in another final state (`waitForState`, `eventually`).
- A scenario of the orchestrator's (a gate, a wait for checks and the merge, a rerun, a cancel)
  runs once against each orchestrator, through `forEachOrchestrator`, so the durable one keeps
  the built-in engine's behaviour. Such a scenario starts and signals jobs through the API, as a
  person does, so it goes through the orchestrator.
- `crash_test.go` runs the control plane as `jidoka start`, a process of its own on SQLite with
  the durable orchestrator, and kills it with SIGKILL during a gate wait and during a wait for
  checks. The restarted process becomes leader only once the killed one's 45 s lease runs out,
  and the wait for checks lasts the default PR interval, a minute, so each test takes about that.
- Test files may import across the dependency rule; `internal/archtest` leaves them out.

## Tests

- `go test ./internal/e2e` (e2e). It builds `cmd/jidoka` first and needs `git`. `TestMain` sets
  `GIT_CONFIG_GLOBAL` to `/dev/null`, so a machine that signs commits runs it as CI does.
