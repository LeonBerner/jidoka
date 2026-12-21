# internal/e2e

End-to-end tests of the whole run path. It holds only tests.

## Owns

- `internal/e2e`: tests that start the real control plane on SQLite, a real local runner and the
  factory files the binary ships (`factory.Shipped`), against a fake `claude`, a fake `gh`
  ([internal/fakegh](../fakegh)), a fake Forgejo ([internal/fakeforgejo](../fakeforgejo)) and a
  local Git remote.

## Invariants

- Only what lies outside Jidoka is fake: the agent, the forge and the Git remote. Steps run a
  `jidoka` that `TestMain` builds from this tree. A change to the shipped pipelines shows up here.
- Each test points `PATH` and the forge tokens at its own fakes, so the tests run in several
  processes through [internal/splittest](../splittest), not with `t.Parallel`. `TestMain` builds
  `jidoka` once and hands it to them in `JIDOKA_E2E_BIN`.
- Waits run until just before the test binary's deadline (`waitDeadline`), not for a fixed time,
  and fail at once when a job ends in another final state (`waitForState`, `eventually`).
- A scenario of the orchestrator's (a gate, a wait for checks and the merge, a rerun, a cancel)
  starts and signals jobs through the API, as a person does, so it goes through the
  orchestrator.
- `JIDOKA_E2E_API_REPLICAS=<n>` with `TEST_POSTGRES_URL` runs every system `startWith` builds
  as one `scheduler` and `n` `api` processes on a fresh PostgreSQL database, behind a proxy that
  sends each request to the next replica (`plane_test.go`,
  [ADR 0018](../../docs/adr/0018-a-stateless-api-tier.md)). A test reaches the replicas
  directly through `system.replicas`. The test's stores are the scheduler's, so a write it makes
  wakes the scheduler as a commit does. A system holds about 20 of PostgreSQL's 100 connections,
  so this mode runs at most 3 tests at once unless `JIDOKA_TEST_PROCESSES` says otherwise.
- A system on SQLite starts on a copy of a database that a control plane has run on once
  (`installed` in `plane_test.go`), so it skips the migrations that take most of a second under
  the race detector. The crash tests start `jidoka start` on a new database, as a fresh install
  does.
- `crash_test.go` runs the control plane as `jidoka start`, a process of its own on SQLite with
  the durable orchestrator, and kills it with SIGKILL once while one job waits at a gate and
  another waits for its checks. The test then ends the killed one's leader lease in the database,
  as its 45 s running out would, so the restarted process leads at once. The wait for checks lasts
  the default PR interval, a minute, so the test takes about that. Both jobs share the one kill so
  the suite pays that wait once.
- `usage_limit_test.go` waits out a usage limit as a job does, a minute past its reset, so it
  takes about that.
- `lost_runner_test.go` runs `jidoka runner start` as a process of its own and kills it with SIGKILL
  in the middle of a run. The step it leaves runs this test binary, since `ps` on macOS hides the
  environment of system programs.
- `TestLoad` (`load_test.go`) runs only with `JIDOKA_LOAD` set. It puts fake runners built on the
  runner SDK on a scheduler and API replicas on PostgreSQL, and fails when a run misses an
  objective in [docs/slo.md](../../docs/slo.md). Change an objective there and in its constant
  together. Its plane keeps the production poll and PR intervals; every other system checks
  every 20 ms (`testInterval`). It also fails when a runner opens a second stream or a watched job's stream ends
  before its run does, since each keeps one stream for the whole run, and when the processes open
  more than 32 connections each to PostgreSQL, since each keeps the connections it opens.
- Test files may import across the dependency rule; `internal/archtest` leaves them out.

## Tests

- `go test ./internal/e2e` (e2e).
- `JIDOKA_E2E_API_REPLICAS=3 TEST_POSTGRES_URL=postgres://... go test ./internal/e2e` (e2e on
  three API replicas behind a load balancer; CI runs it in the PostgreSQL job). It builds `cmd/jidoka` first and needs `git`. `TestMain` sets
  `GIT_CONFIG_GLOBAL` to `/dev/null`, so a machine that signs commits runs it as CI does.
- `JIDOKA_LOAD=1 TEST_POSTGRES_URL=postgres://... go test -run '^TestLoad$' -timeout 20m ./internal/e2e`
  (the load harness; the Load workflow runs it every day). It sets `JIDOKA_E2E_API_REPLICAS` to 3
  when unset.
