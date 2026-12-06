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
- Test files may import across the dependency rule; `internal/archtest` leaves them out.

## Tests

- `GIT_CONFIG_GLOBAL=/dev/null go test ./internal/e2e` (e2e). The variable is needed only on a
  machine that signs commits. It builds `cmd/jidoka` first and needs `git`.
