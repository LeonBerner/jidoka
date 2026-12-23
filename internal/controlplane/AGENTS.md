# internal/controlplane

This module is the control plane's HTTP server and the web app that the server embeds. People,
agents and runners all reach Jidoka through it.

## Owns

- `internal/controlplane` owns no table. It owns these parts:
  - the API under `/api/`, with Connect handlers for each service in
    [`api/jidoka/v1`](../../api/jidoka/v1)
  - `/mcp`
  - the [runner protocol](../../docs/runner-protocol.md) (`runner_protocol.go`,
    `runner_stream.go`)
  - GitHub OAuth, live reload and audit logs
  - the leader that runs the background loops.
- `internal/controlplane/web` is the React app in TypeScript. It owns its generated client in
  `src/gen`, and the built `dist/`.

## Invariants

### The API contract

- The API is the contract in `api/jidoka/v1` ([ADR 0003](../../docs/adr/0003-api-contract.md)).
  Start a change in a `.proto` file, then run `just generate`.
- Never edit the generated Go or `web/src/gen` by hand. CI fails when they differ from what the
  script writes.
- MCP has no actions of its own. A method with `(jidoka.v1.mcp_tool) = true` is a tool that runs
  that procedure.
- `docs/mcp.md` lists every tool (`TestMCPDocListsEveryTool`). Each example in `docs/run-api.md`
  parses into its message (`TestRunAPIDocExamples`).

### Write access

- Every method sets `(jidoka.v1.forge_permission)`. A method that needs `WRITE` refuses a caller
  whom the forge does not let write to the repository. The forge decides, so Jidoka never gives
  more than the repository does
  ([ADR 0024](../../docs/adr/0024-the-forge-decides-who-may-have-jidoka-write.md),
  `checkWrites` in `access_test.go`).
- A refused write answers `PERMISSION_DENIED`, or `UNAVAILABLE` when the forge gives no answer.
  The audit log gets `forge.write.refused`.
- A method that acts on an existing job or automation goes through `writableJob` or
  `checkExisting` in `access_read.go` first. It does this before it looks at any state, so a
  caller who cannot read the job or automation gets `NOT_FOUND`.
- A new method needs a call in `writeCalls`
  (`TestEveryWriteIsTestedWithoutWriteAccessOnTheForge`).
- `access.go` builds the one `access.Checker` from the team and the live config.
- `MergePullRequest` also asks the forge whether the pull request meets the rules of the base
  branch (`rulesMet`).

### Read access

- A method that shows anything of a repository needs `READ`, and goes through the helpers in
  `access_read.go`
  ([ADR 0027](../../docs/adr/0027-the-forge-decides-who-may-read-a-repositorys-jobs.md)).
- `readable` and `readableJobRepos` serve a list. Their set goes into the store's query, so a
  page and its total hold only what the caller can read.
- `readableJob` and `readableRun` serve one item. They answer `NOT_FOUND` when the caller cannot
  read it, so a caller cannot learn that the item exists.
- `FindJobsByCommit` answers in the same way for a repository with no job and for one that the
  caller cannot read. When the forge does not answer, the call fails, because an empty answer says
  that no job brought the commit in (`TestFindJobsByCommitRefusesWhatItCannotAnswer`).
- A new method needs a call in `readCalls`
  (`TestEveryReadIsTestedWithoutReadAccessOnTheForge`). A new stream needs a case in
  `TestStreamsShowOnlyTheJobsAPersonMayRead`.
- Every method sets `(jidoka.v1.access)`, which `requireAccess` applies. `requireAccess` refuses a
  call to a method without it, so no method is open by mistake
  (`TestEveryMethodInTheContractStatesItsAccess`).

### Forge access for other agents

- `forgeRead` decides each read of a token with `RoleForge`. The token must name the repository, the
  repository must be a project, and the forge must say that the owner reads all of it. An admin is
  no exception ([ADR 0031](../../docs/adr/0031-other-agents-read-as-their-owner-through-the-control-plane.md),
  `TestAForgeTokenReadsOnlyWhatItsOwnerMayReadEvenForAnAdmin`).
- `CreateReadToken` asks the forge for `ScopeRead` alone, and is not an MCP tool.
- `/forge/` passes on reads of a forge that has no such token. It takes the token from the request
  and never from a cookie, and its answers run no script. So no page can read through a person's
  browser (`TestAForgeTokenReadsForgejoThroughTheControlPlane`).
- The audit log gets each answer and each refusal, and never a token.

### Errors and caching

- On the API, MCP, the runner protocol and GitHub sign-in, the control plane answers a failure on
  its own side with `internal error`. The cause goes to the log (`hideInternalErrors`,
  `Server.internal`, `TestAFailureOnTheControlPlanesSideIsLoggedNotAnswered`).
- Every answer under `/api/`, `/mcp` and `/auth/` carries `Cache-Control: no-store`, so no cache
  keeps private data (`TestAPIAnswersAreNeverStored`).

### Whose comments count

- `commentWriter` is the one place that says whose comments on a pull request count
  (`TestWhoseCommentsCount`).
- A comment counts when its author is a member who can start jobs, and whom the forge lets write to
  the repository. The control plane finds the member by the ID of their linked account.
- A comment from a bot that `review_bots` names also counts.
- Any failure is an error and never a guess.

### Roles, replicas and the leader

- The handlers keep no state that changes an answer. Any `api` replica therefore answers a request
  the same way ([ADR 0018](../../docs/adr/0018-a-stateless-api-tier.md)).
- The sign-in limit belongs to identity, in the database. The cache of GitHub lookups is per
  process, and lives for `githubCacheTTL`.
- `Serve` runs one `Role` ([ADR 0016](../../docs/adr/0016-control-plane-roles.md)).
  `Role.serves` says which methods a role answers. `Role.schedules` says whether it runs the
  leader's work.
- A role other than `RoleAll` needs the changes channel, so the control plane refuses it on
  SQLite.
- Such a role answers `Reload` with FAILED_PRECONDITION, because each process loaded the factory
  itself. The answer says to restart instead
  (`TestASplitControlPlaneSaysToRestartInsteadOfReloading`).
- Only the leader runs `runBackgroundWorkers` (`leader.go`). The leader holds the `control-plane`
  row of `leader_leases`, so one process at a time does this work.
- The background workers are the job workflows with their supervisor, the lease sweep and the
  outbox worker. They also include the automation schedules, the tracker pollers, the pruning of
  sign-ins and retention.

### Streams

- `WatchJobs` and `WatchJob` are server streams that `feed` drives
  ([ADR 0008](../../docs/adr/0008-live-updates-over-connect-streams.md)).
- `feed` hears the stores' `OnChange` and `OnOutput` only after a commit. On PostgreSQL it also
  hears the changes of the other processes over the changes channel.
- The feed only wakes a stream. `WatchJob` reads the event log from the database after the last
  seq that it sent.
- `WatchJob` subscribes before it reads, so a reconnect has no gap and no duplicate. `publish`
  never blocks.
- A watch sends a heartbeat when it sends nothing for `watchKeepalive`. A proxy that closes an
  idle response therefore keeps it open
  (`TestAQuietWatchSendsAHeartbeatEvery30SecondsUntilItsClientLeaves`).
- A server-streaming procedure lives past `httpReadTimeout` and `httpWriteTimeout`
  (`outliveTimeouts`). Each message has a write deadline, which `send` clears after it writes the
  message (`TestAQuietStreamOutlivesTheServersTimeoutsAndItsLastMessage`).
- The procedure ends when `feed.close` runs on shutdown, because `http.Server.Shutdown` waits for
  handlers.
- A new wrapper around `http.ResponseWriter` must pass `Flush` and `Unwrap` through. Otherwise a
  stream cannot send a message at once
  (`TestAStreamSendsEachMessageAtOnceWhileItStaysOpen`).

### The runner protocol

- The runner protocol has one handler for each runner message, `runnerSession.answer`. Both the
  stream and `Exchange` call it, so the long poll cannot drift from the stream.
- Only a runner token reaches the handler (`requireRunner`). It acts only on the runs of that
  runner (`ownedRun`).
- The handler answers at most `maxAnswering` of a runner's messages at once, and reads no more
  meanwhile (`TestAStreamAnswersABoundedNumberOfMessagesAtOnce`).
- A stream hands out runs and Cancels (`runHandout`) apart from reading its runner's messages. The
  search for a run after every change to a job therefore never holds back a runner's events or
  completion (`TestAStreamAnswersItsRunnerWhileItLooksForARun`).
- A change wakes the streams of runners. Of the runners of one kind (`runnerKind`: labels,
  harnesses, isolation and what the runner probed), at most `maxLookers` look for a run at once
  (`lookers`). So a burst of queued runs costs a few looks for each run, not one look for each
  waiting runner.
- The lookers note a stream that they keep from looking. A looker whose runner has no free slot
  wakes one such stream. So a run that stays queued does not wait for the backstop
  (`TestOnlyMaxLookersOfOneKindLookAtOnce`,
  `TestEveryWaitingRunnerGetsARunThoughOnlySomeLookAtOnce`).
- A Ready and the backstop always look. A runner can become able to take a run with no change,
  such as when the backoff of a retry ends.
- `Serve` speaks h2c, because a bidi stream needs HTTP/2.

### Job pages

- A job's page lists the jobs that the job started, and the jobs that they started (`linkedJobs`).
- The page leaves out a job that the caller cannot read, with the jobs that the job started
  (`TestALinkedJobThePersonMayNotReadIsLeftOut`).
- The page asks the forge how the checks of each open pull request stand. It waits at most
  `checksReadTimeout`, and leaves out what it does not hear, so a slow forge never holds the page.
- A gate shows the jobs that the trigger steps after it would start (`gateTriggers`). It reads them
  from the checkpoint that the run paused with.
- A gate's change also comes from that checkpoint (`gate_change.go`). A person comments only on a
  line that the change shows, and only on the change that they read. Held by
  `TestSendBackGateRefusesWhatItCannotPlace`. The quoted code has its secrets masked
  (`TestAQuotedLineHidesItsSecretsAndIsCut`).

### Projects and home repositories

- `config.yaml` sets the cap, the home repository, the auto-merge and the daily budget of the
  projects that it lists. Settings sets them for the other projects.
- `dailyBudgets` gives the engine the daily budgets of a job's project and automation
  (`project_settings_test.go`).
- The engine asks `projectAutoMerge` before each merge. A project that is no longer connected
  therefore merges nothing
  (`TestAProjectsAutoMergeComesFromTheFileThatListsItOrFromSettings`).
- `New` and `Reload` refuse a `config.yaml` that takes away a project that Settings names. They also
  refuse one that gives such a project a home repository (`checkAddedHomes`,
  `TestAReloadAppliesAHomeRepositoryAndRefusesOneThatBreaksSettings`).
- At start and on `Reload`, `homeWarnings` warns about a public project with a private home
  repository. It also warns about a public project with a private project in the same home.
- A forge that gives no answer also gives a warning. Neither warning stops start or `Reload`.

### Forking from the API

- `ForkJob` checks who may write before it reads anything about the job
  (`TestAWriteToAHiddenJobDoesNotTellItsState`).
- `GetJob` lists a job's forks in `compared`, never in `children`, because a fork is not a linked job
  (`TestAForkAndTheJobItWasForkedFromCompareWithEachOther`).

### Merging from the API

- `MergePullRequest` decides nothing about a job. It merges an open pull request with Jidoka's
  token, and only at the head that the job's last merge gate run judged (`judgedHead`).
- `MergePullRequest` refuses an eval job, a pull request that still waits for checks, and a pull
  request with commits pushed since the judged head.
- `MergePullRequest` signals `orchestrator.Merged`. The job's workflow ends the job when it sees
  the merge.
- A request that ends early does not cut off the merge or the `Merged` signal. A merge whose
  answer the forge lost is still a merge from Jidoka
  (`TestAMergeWhoseAnswerIsLostIsStillAMergeFromJidoka`).
- `MergePullRequest` signals `orchestrator.MergeSent` before the merge goes to the forge. A later
  try that finds the pull request merged at that head signals `Merged` for the person who sent it,
  and answers no error (`TestAMergeWhoseReadBackFailsCountsOnceItIsSeen`).

### Telemetry and metrics

- The control plane reads `telemetry.otlp_endpoint` at startup. A reload that changes it therefore
  reports that the change needs a restart (`TestReloadTreatsTheOTLPEndpointAsRestartOnly`). The
  same is true of `telemetry.metrics_listen`.
- `telemetry.metrics_listen` opens a listener of its own in every role. That listener serves only
  `GET /metrics`, from the `internal/metrics/prometheus` registry
  ([ADR 0029](../../docs/adr/0029-metrics-are-scraped-from-a-listener-of-their-own.md)).
- When `telemetry.metrics_listen` is empty, no listener opens, and every module records to
  `metrics.Discard`.
- `/metrics` on the main listener never serves metrics, so the public port shows no figures
  (`TestTheMetricsListenerServesMetricsAndTheMainOneNever`).
- Start warns when it has no `JIDOKA_METRICS_TOKEN`.
- One of the leader's background workers makes the figures about the whole database, the queue,
  the fleet and the outbox's backlog (`metrics.go`). It reads them on a timer, never on a scrape,
  so a scrape costs the database nothing.
- That worker clears the figures when it loses the lease, so only the lease holder reports them
  (`TestOnlyTheLeaseHolderReportsTheQueue`, `TestTheOutboxReportsItsBacklogAndEachAttempt`).
- Each process reports its own work (`api_metrics.go`). `timed` times every unary call of the API
  and the runner protocol, by its procedure and its Connect code.
- `counted` counts each stream as open after the access check lets its caller open it. It never
  times a stream.
- A procedure label comes from the contract after `contractMethod` finds the method. An unknown
  path is therefore a 404 and adds no series
  (`TestAnUnknownRouteOrMethodAddsNoLabelValue`).
- `jidoka_leader` is 1 while `runBackgroundWorkers` runs.
- The process times a batch of a run's events from the moment that the stream takes it to its
  commit. That is the one part of event delivery whose two ends are on the clock of this process.
- [docs/monitoring.md](../../docs/monitoring.md#metrics) lists every metric that a process makes
  (`TestTheMonitoringDocListsEveryMetric`).
- `services.go` builds every forge, tracker and trace collector that the control plane calls, in
  `New` and in `Reload`. It wraps each one there.
- The wrapper times the calls by the forge's kind or the tracker's name, never by a host. It names
  the port's method, never a path.
- The wrappers embed nothing. When someone adds a method to a port, the code therefore fails to
  compile until a wrapper measures it.

### Request addresses and the auth proxy

- The sign-in limit, sessions and the audit log take a request's address from `requestFrom`. That
  is the address that sent the request, unless that address is in `server.trusted_proxies`.
- For a sender in `server.trusted_proxies`, the address is the first entry of `X-Forwarded-For`,
  read from the right, that is not in `server.trusted_proxies`. It is never an entry further left,
  because a client can write those entries
  (`TestARequestCountsAsTheAddressATrustedProxySaw`).
- An audit line records both addresses, as `ip` and `peer`.
- At start, `TrustedProxyWarnings` warns about an entry that holds an address of this machine,
  because every process here can connect from it. It also warns about any other range wider than
  one address (`TestStartWarnsAboutATrustedAddressThisMachineCanConnectFrom`).
- `proxyHeaders` removes `auth.proxy.header` and `Jidoka-Proxy-Secret` from every request before
  anything reads them (`TestTheProxysHeadersNeverReachAHandler`).
- The header counts only with the secret, because an agent's step or a forwarded peer can share
  the proxy's address (`TestAForgedHeaderFromTheProxysOwnAddressSignsInNobody`).
- When `server.trusted_proxies` lists any address, the sender must be in it too. When the list is
  empty, the secret alone proves the proxy
  (`TestTheSecretAloneProvesTheProxyWhenNoAddressIsTrusted`).
- The control plane checks the header on every request and makes no session. A browser that the
  header names is that member or nobody, whatever cookie it holds
  (`TestAPersonTheProxyNamesIsThatMemberOrNobody`).
- Only a token in `Authorization` counts over the header. The audit log records each refusal.

### The web app

- The web app reads with `useQuery` and writes with `useWrite` from `src/query.tsx`. It never uses
  a Connect client in an effect
  ([ADR 0006](../../docs/adr/0006-server-state-in-query-cache.md)).
- `src/live.ts` is the only place that opens a stream. `WatchJobs` and `WatchJob` say which reads
  of jobs went stale, so job screens do not poll.
- A queued job is the one exception. The reason that it waits depends on the runners, and no
  stream announces them. Fleet, automations, setup and a running eval also poll, with
  `refetchInterval`.
- Screens follow [the design system](../../docs/design-system.md). Only state has colour, and a
  state is an icon and a word.
- `src/design-tokens.test.ts` holds the colours to WCAG AA. It also holds every source file to the
  tokens: no colour literal, raw length or inline style.
- Only a build with `-tags webapp` embeds `web/dist` (`webapp.go`), and it fails when `web/dist` has
  no `index.html`. Any other build embeds `web/placeholder`, so Go code builds and passes its tests
  without Node.js.
- Each command that builds a binary for people has the tag (`scripts/test_check_web_app.py`).
  `scripts/verify-release.sh` refuses a release archive without it.
- Git ignores `web/dist`. A change to the web app holds sources only.

## Tests

| Command | What it runs |
| --- | --- |
| `go test ./internal/controlplane` | Contract tests, on SQLite, or on PostgreSQL with `TEST_POSTGRES_URL` set |
| `cd internal/controlplane/web && npm test` | Vitest. Run `npm run build` to type-check. |
| `just e2e` | Screenshots against fixtures, layout checks and sloplint |

- A new test goes in the package `controlplane_test` and starts its control plane with
  [`planetest`](planetest). It sees what a caller sees: an answer of the API, a message of the
  runner protocol, a page or an audit line. So it can judge new code behind the same API.
- `planetest` runs `Serve`, so a job moves on its own. A test waits for a state
  (`Plane.WaitForState`) or for a run (`Runner.Next`). Before `Runner.Look` can show that a runner
  gets no run, `Plane.Queued` must wait until the run is in the queue.
- What a test must control from outside goes in an `Option` of `New` (`options.go`), such as the
  clock. A test does not change a field of the server.
- A test stays in the package `controlplane` only when it tests one private function or type by
  itself, such as the lease of the leader. It uses no private field of the server.
