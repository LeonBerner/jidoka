# internal/controlplane

The control plane's HTTP server, and the web app it embeds.

## Owns

- `internal/controlplane`, which owns no table:
  - the API under `/api/`, with Connect handlers for each service in
    [`api/jidoka/v1`](../../api/jidoka/v1)
  - `/mcp`
  - the [runner protocol](../../docs/runner-protocol.md) (`runner_protocol.go`,
    `runner_stream.go`)
  - GitHub OAuth, live reload and audit logs
  - the leader that runs the background loops
- `internal/controlplane/web`: the React app in TypeScript, its generated client in `src/gen`,
  and the built `dist/`, which Go embeds.

## Invariants

- The API is the contract in `api/jidoka/v1` ([ADR 0003](../../docs/adr/0003-api-contract.md)).
  Start a change in a `.proto` file, then run `just generate`. Never edit the generated Go or
  `web/src/gen` by hand. CI fails when they differ from what the script writes.
- Every method sets `(jidoka.v1.forge_permission)`. A method that needs `WRITE` refuses a caller
  whom the forge does not let write to the repository. It answers `PERMISSION_DENIED`, or
  `UNAVAILABLE` when the forge gives no answer, and the audit log gets `forge.write.refused`.
  A method that acts on an existing job or automation goes through `writableJob` or
  `checkExisting` in `access_read.go` before it looks at any state. So a caller who cannot read
  the job or automation gets `NOT_FOUND`. A new method needs a call in `writeCalls`
  (`TestAWriteNeedsWriteAccessOnTheForge`). `access.go` builds the one `access.Checker` from the
  team and the live config. `MergePullRequest` also asks the forge whether the pull request meets
  the rules of the base branch (`rulesMet`).
- A method that shows anything of a repository needs `READ`. It goes through the helpers in
  `access_read.go`. `readable` and `readableJobRepos` serve a list, and their set goes into the
  store's query. `readableJob` and `readableRun` serve one item, and answer `NOT_FOUND` when the
  caller cannot read it. A new method needs a call in `readCalls`
  (`TestAReadNeedsReadAccessOnTheForge`). A new stream needs a case in
  `TestStreamsShowOnlyTheJobsAPersonMayRead`
  ([ADR 0027](../../docs/adr/0027-the-forge-decides-who-may-read-a-repositorys-jobs.md)).
- Every method sets `(jidoka.v1.access)`, which `requireAccess` applies. `requireAccess` refuses
  a call to a method without it (`TestEveryMethodInTheContractStatesItsAccess`).
- MCP has no actions of its own: a method with `(jidoka.v1.mcp_tool) = true` is a tool that runs
  that procedure. `docs/mcp.md` lists every tool (`TestMCPDocListsEveryTool`), and each example
  in `docs/run-api.md` parses into its message (`TestRunAPIDocExamples`).
- On the API, MCP, the runner protocol and GitHub sign-in, the control plane answers a failure on
  its own side with `internal error`. The cause goes to the log (`hideInternalErrors`,
  `Server.internal`, `TestAFailureOnTheControlPlanesSideIsLoggedNotAnswered`). Every answer under
  `/api/`, `/mcp` and `/auth/` carries `Cache-Control: no-store` (`TestAPIAnswersAreNeverStored`).
- `commentWriter` is the one place that says whose comments on a pull request count. A comment
  counts when its author is a member who can start jobs, found by the ID of their linked account,
  and whom the forge lets write to the repository. A comment from a bot that `review_bots` names
  also counts. Any failure is an error and never a guess (`TestWhoseCommentsCount`).
- The handlers keep no state that changes an answer, so any `api` replica answers a request the
  same way ([ADR 0018](../../docs/adr/0018-a-stateless-api-tier.md)). The sign-in limit belongs
  to identity, in the database. The cache of GitHub lookups is per process and lives for
  `githubCacheTTL`.
- `Serve` runs one `Role` ([ADR 0016](../../docs/adr/0016-control-plane-roles.md)). `Role.serves`
  says which methods a role answers, and `Role.schedules` says whether it runs the leader's work.
  A role other than `RoleAll` needs the changes channel, so the control plane refuses it on
  SQLite. Such a role answers `Reload` with FAILED_PRECONDITION, because each process loaded the
  factory itself (`TestASplitControlPlaneSaysToRestartInsteadOfReloading`).
- Only the leader, which holds the `control-plane` row of `leader_leases`, runs
  `runBackgroundWorkers` (`leader.go`). These workers are the job workflows with their
  supervisor, the lease sweep and the outbox worker, the automation schedules, the tracker
  pollers, the pruning of sign-ins and retention.
- `WatchJobs` and `WatchJob` are server streams that `feed` drives
  ([ADR 0008](../../docs/adr/0008-live-updates-over-connect-streams.md)). `feed` hears the
  stores' `OnChange` and `OnOutput` only after a commit. On PostgreSQL it also hears the changes
  of the other processes over the changes channel. The feed only wakes a stream. `WatchJob` reads
  the event log from the database after the last seq that it sent. It subscribes before it reads,
  so a reconnect has no gap and no duplicate. `publish` never blocks.
- A watch sends a heartbeat when it has sent nothing for `watchKeepalive`. So a proxy that closes
  an idle response keeps it open
  (`TestAQuietWatchSendsAHeartbeatEvery30SecondsUntilItsClientLeaves`).
- A server-streaming procedure lives past `httpReadTimeout` and `httpWriteTimeout`
  (`outliveTimeouts`). Each message has a write deadline, which `send` clears after it writes the
  message (`TestAQuietStreamOutlivesTheServersTimeoutsAndItsLastMessage`). The procedure ends when
  `feed.close` runs on shutdown, because `http.Server.Shutdown` waits for handlers. A new wrapper
  around `http.ResponseWriter` must pass `Flush` and `Unwrap` through
  (`TestAStreamSendsEachMessageAtOnceWhileItStaysOpen`).
- The runner protocol has one handler per runner message, `runnerSession.answer`. Both the stream
  and `Exchange` call it, so the long poll cannot drift from the stream. Only a runner token
  reaches it (`requireRunner`), and it acts only on the runs of that runner (`ownedRun`). It
  answers at most `maxAnswering` of a runner's messages at once, and reads no more meanwhile
  (`TestAStreamAnswersABoundedNumberOfMessagesAtOnce`). A stream hands out runs and Cancels
  (`runHandout`) apart from reading its runner's messages. So the search for a run after every
  change to a job never holds back a runner's events or completion
  (`TestAStreamAnswersItsRunnerWhileItLooksForARun`). `Serve` speaks h2c, because a bidi
  stream needs HTTP/2.
- A job's page lists the jobs that the job started and the jobs that they started. It leaves out
  a job that the caller cannot read, with the jobs that job started (`linkedJobs`,
  `TestALinkedJobThePersonMayNotReadIsLeftOut`). The page asks the forge how the checks of each
  open pull request stand, for at most `checksReadTimeout`, and leaves out what it does not hear.
  A gate shows the jobs that the trigger steps after it would start from the checkpoint that the
  run paused with (`gateTriggers`).
- At start and on `Reload`, the control plane warns about a public project with a private home
  repository, or with a private project in the same home (`homeWarnings`). A forge that gives no
  answer also gives a warning. Neither warning stops start or `Reload`.
- `config.yaml` sets the cap, the home repository, the auto-merge and the daily budget of the
  projects that it lists. Settings sets them for the other projects. `dailyBudgets` gives the
  engine the daily budgets of a job's project and automation (`daily_budget_test.go`). The engine
  asks `projectAutoMerge` before each merge, so a project that is no longer connected merges
  nothing (`TestAProjectsAutoMergeComesFromTheFileThatListsItOrFromSettings`). `New` and `Reload`
  refuse a `config.yaml` that takes away a project that Settings names, or that gives such a
  project a home repository (`checkAddedHomes`,
  `TestAReloadAppliesAHomeRepositoryAndRefusesOneThatBreaksSettings`).
- The control plane reads `telemetry.otlp_endpoint` at startup. So a reload that changes it
  reports that the change needs a restart (`TestReloadTreatsTheOTLPEndpointAsRestartOnly`). The
  same is true of `telemetry.metrics_listen`.
- `telemetry.metrics_listen` opens a listener of its own in every role. That listener serves only
  `GET /metrics` from the `internal/metrics/prometheus` registry. When the setting is empty, no
  listener opens, and every module records to `metrics.Discard`. `/metrics` on the main listener
  never serves metrics (`TestTheMetricsListenerServesMetricsAndTheMainOneNever`). Start warns
  when it has no `JIDOKA_METRICS_TOKEN`
  ([ADR 0029](../../docs/adr/0029-metrics-are-scraped-from-a-listener-of-their-own.md)).
- One of the leader's background workers makes the figures about the whole database, the queue,
  the fleet and the outbox's backlog (`metrics.go`). It reads them on a timer, never on a scrape.
  It clears them when it loses the lease, so only the lease holder reports them
  (`TestOnlyTheLeaseHolderReportsTheQueue`, `TestTheOutboxReportsItsBacklogAndEachAttempt`).
- Each process reports its own work (`api_metrics.go`). `timed` times every unary call of the API
  and the runner protocol by its procedure and Connect code. `counted` counts each stream as open
  after the access check lets its caller open it, and never times it. A procedure label comes
  from the contract after `contractMethod` finds it. So an unknown path is a 404 and adds no
  series (`TestAnUnknownRouteOrMethodAddsNoLabelValue`). `jidoka_leader` is 1 while
  `runBackgroundWorkers` runs. The process times a batch of a run's events from the moment the
  stream takes it to its commit. That is the one part of event delivery whose two ends are on the
  clock of this process. `docs/configuration.md` lists every metric that a process makes
  (`TestTheConfigurationDocListsEveryMetric`).
- `services.go` builds every forge, tracker and trace collector that the control plane calls, in
  `New` and in `Reload`, and wraps each one there. The wrapper times the calls by the forge's kind
  or the tracker's name, never a host, and by the port's method, never a path. The wrappers embed
  nothing. So when someone adds a method to a port, the code fails to compile until a wrapper
  measures it.
- The sign-in limit, sessions and the audit log take a request's address from `requestFrom`.
  That is the address that sent the request, unless that address is in
  `server.trusted_proxies`. Then it is the first entry of `X-Forwarded-For`, read from the right,
  that is not in `server.trusted_proxies`. It is never an entry further left
  (`TestARequestCountsAsTheAddressATrustedProxySaw`). An audit line records both addresses, as
  `ip` and `peer`. At start, `TrustedProxyWarnings` warns about an entry that holds an address of
  this machine, because every process here can connect from it. It also warns about any other
  range wider than one address
  (`TestStartWarnsAboutATrustedAddressThisMachineCanConnectFrom`).
- `proxyHeaders` removes `auth.proxy.header` and `Jidoka-Proxy-Secret` from every request
  before anything reads them (`TestTheProxysHeadersNeverReachAHandler`). The header counts only
  with the secret, because an agent's step or a forwarded peer can share the proxy's address
  (`TestAForgedHeaderFromTheProxysOwnAddressSignsInNobody`). When `server.trusted_proxies` lists
  any address, the sender must be in it too. When the list is empty, the secret alone proves the
  proxy (`TestTheSecretAloneProvesTheProxyWhenNoAddressIsTrusted`). The control plane checks the
  header on every request and makes no session. A browser that the header names is that member
  or nobody, whatever cookie it holds. Only a token in `Authorization` counts over the header
  (`TestAPersonTheProxyNamesIsThatMemberOrNobody`). The audit log records each refusal.
- `MergePullRequest` decides nothing about a job. It merges an open pull request with Jidoka's
  token, and only at the head that the job's last merge gate run judged (`judgedHead`). It
  refuses an eval job, a pull request that still waits for checks, and a pull request with
  commits pushed since. It signals `orchestrator.Merged`, and the job's workflow ends the job when
  it sees the merge.
- The web app reads with `useQuery` and writes with `useWrite` from `src/query.tsx`, never with a
  Connect client in an effect ([ADR 0006](../../docs/adr/0006-server-state-in-query-cache.md)).
  `src/live.ts` is the only place that opens a stream. `WatchJobs` and `WatchJob` say which reads
  of jobs went stale, so job screens do not poll. The one exception is a queued job. The reason
  that it waits depends on the runners, and no stream announces them. Fleet, automations, setup
  and a running eval poll with `refetchInterval`.
- Screens follow [the design system](../../docs/design-system.md): only state has colour, and a
  state is an icon and a word. `src/design-tokens.test.ts` holds the colours to WCAG AA. It also
  holds every source file to the tokens: no colour literal, raw length or inline style.
- The repository holds the built `web/dist`. After a web change, run `npm run build` and commit
  the output. CI fails when `web/dist` is stale.

## Tests

- `go test ./internal/controlplane` (contract, on SQLite, or on PostgreSQL with `TEST_POSTGRES_URL` set)
- `cd internal/controlplane/web && npm test` (Vitest), and `npm run build` to type-check
- `just e2e` (screenshots against fixtures, layout checks and sloplint)
