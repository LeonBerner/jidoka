# internal/e2e

The e2e module holds end-to-end tests of the whole run path, and nothing else.

## Owns

- `internal/e2e`: tests that start the real control plane on SQLite, a real local runner and the
  factory files that the binary ships (`factory.Shipped`). The tests run against these fakes:
  - a fake `claude`
  - a fake `gh` ([internal/fakegh](../fakegh))
  - a fake Forgejo ([internal/fakeforgejo](../fakeforgejo))
  - a local Git remote.

## Invariants

### What is real

- **Only the outside is fake.** Only what lies outside Jidoka is fake: the agent, the forge and the
  Git remote. Steps run a `jidoka` that `TestMain` builds from this tree, so a change to the shipped
  pipelines shows up here.
- **Scenarios go through the API.** A scenario of the orchestrator's starts and signals jobs
  through the API, as a person does. Such scenarios are a gate, a wait for checks and the merge, a
  rerun and a cancel. Through the API, the scenario goes through the orchestrator.
- **The dependency rule.** Test files can import across the dependency rule, because
  `internal/archtest` leaves them out.

### Processes and waits

- **Processes, not `t.Parallel`.** Each test points `PATH` and the forge tokens at its own fakes.
  These are process-wide, so the tests run in several processes through
  [internal/splittest](../splittest), not with `t.Parallel`. `TestMain` builds `jidoka` once and
  hands it to them in `JIDOKA_E2E_BIN`.
- **Waits follow the deadline.** A wait runs until just before the test binary's deadline
  (`waitDeadline`), not for a fixed time. It fails at once when a job ends in another final state
  (`waitForState`, `eventually`). So a slow machine passes, and a wrong state fails fast.
- **A migrated copy.** A system on SQLite starts on a copy of a database that a control plane has
  run on once (`installed` in `plane_test.go`). So it skips the migrations, which take most of a
  second under the race detector. The crash tests start `jidoka start` on a new database, as a
  fresh install does.

### API replicas

- **The mode.** `JIDOKA_E2E_API_REPLICAS=<n>` with `TEST_POSTGRES_URL` runs every system that
  `startWith` builds as one `scheduler` and `n` `api` processes. They share a fresh PostgreSQL
  database. A proxy in front of them sends each request to the next replica
  ([ADR 0018](../../docs/adr/0018-a-stateless-api-tier.md)). Held by `plane_test.go`.
- **Direct access.** A test reaches the replicas directly through `system.replicas`. The test's
  stores are the scheduler's, so a write that the test makes wakes the scheduler as a commit does.
- **Connections.** Because a system holds about 20 of PostgreSQL's 100 connections, this mode runs
  at most 3 tests at once unless `JIDOKA_TEST_PROCESSES` says otherwise.

### Slow tests

- **`crash_test.go`.** It runs the control plane as `jidoka start`, a process of its own on SQLite
  with the durable orchestrator. It kills the process with SIGKILL once, while one job waits at a
  gate and another waits for its checks. Both jobs share the one kill, so the suite restarts the
  control plane once.
- **Lease after the crash.** The test then ends the killed process's leader lease in the database,
  as the end of its 45 s would. So the restarted process leads at once.
- **Waits of a minute.** A job looks at its checks once a minute, and waits a minute past the reset
  of a usage limit. `system.wake` ends such a wait, as a change to the job does. The crash test and
  `usage_limit_test.go` use it. The tests of `internal/engine` hold that a wait ends on time after a
  restart (`TestADurableGateTimesOutOnceAcrossARestart`).
- **`lost_runner_test.go`.** It runs `jidoka runner start` as a process of its own and kills it
  with SIGKILL in the middle of a run. The step that it leaves runs this test binary, because
  `ps` on macOS hides the environment of system programs.
- **`TestLoad`.** `TestLoad` (`load_test.go`) runs only with `JIDOKA_LOAD` set. It puts fake
  runners built on the runner SDK on a scheduler and API replicas on PostgreSQL. It fails when a
  run misses an objective in [docs/slo.md](../../docs/slo.md). Change an objective there and in
  its constant together.
- **Intervals in `TestLoad`.** The plane of `TestLoad` keeps the production poll and PR
  intervals. Every other system checks every 20 ms (`testInterval`).
- **Streams in `TestLoad`.** `TestLoad` also fails when a runner opens a second stream. It fails
  when a watched job's stream ends before its run does too. Each keeps one stream for the whole
  run.
- **Connections in `TestLoad`.** `TestLoad` fails when a process opens more than 32 connections to
  PostgreSQL, because each process keeps the connections that it opens.

## Tests

- `go test ./internal/e2e` (e2e). It builds `cmd/jidoka` first and needs `git`. `TestMain` sets
  `GIT_CONFIG_GLOBAL` to `/dev/null`, so a machine that signs commits runs it as CI does.
- `TestGoSeesTheCodeOfTheBinary` lists the folders of the binary that no test imports. Go records
  that, so it runs the tests again when a file there changes.
- `JIDOKA_E2E_API_REPLICAS=3 TEST_POSTGRES_URL=postgres://... go test ./internal/e2e` (e2e on
  three API replicas behind a load balancer). CI runs it in the PostgreSQL job.
- `JIDOKA_LOAD=1 TEST_POSTGRES_URL=postgres://... go test -run '^TestLoad$' -timeout 20m ./internal/e2e`
  (the load harness). The Load workflow runs it every day. It sets `JIDOKA_E2E_API_REPLICAS` to 3
  when it is unset.
