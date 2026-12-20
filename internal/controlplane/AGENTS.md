# internal/controlplane

The control plane's HTTP server, and the web app it embeds.

## Owns

- `internal/controlplane`: the API under `/api/` (Connect handlers for each service in
  [`api/jidoka/v1`](../../api/jidoka/v1)), `/mcp`, the [runner protocol](../../docs/runner-protocol.md)
  (`runner_protocol.go`, `runner_stream.go`), GitHub OAuth, live reload,
  audit logs and the leader that runs the background loops. It owns no table.
- `internal/controlplane/web`: the React app in TypeScript, its generated client in `src/gen`,
  and the built `dist/`, which Go embeds.

## Invariants

- The API is the contract in `api/jidoka/v1` ([ADR 0003](../../docs/adr/0003-api-contract.md)).
  A change starts in a `.proto` file, then `just generate`. Never edit the generated Go or
  `web/src/gen` by hand; CI fails when they differ from what the script writes.
- Every method sets `(jidoka.v1.forge_permission)`. One that needs `WRITE` refuses a caller whom the forge
  does not let write to the repository, with `PERMISSION_DENIED`, or `UNAVAILABLE` when the forge gives no
  answer, and the audit log gets `forge.write.refused`. One that acts on a job or an automation that
  exists goes through `access_read.go`'s `writableJob` or `checkExisting` before it looks at any state,
  so a caller who may not read it gets `NOT_FOUND`. A new one needs a call in `writeCalls`
  (`TestAWriteNeedsWriteAccessOnTheForge`). `access.go` builds the one `access.Checker` from the team and
  the live config. `MergePullRequest` also asks the forge whether the base branch's rules are met
  (`rulesMet`).
- A method that shows anything of a repository needs `READ`. It goes through `access_read.go`'s
  helpers: `readable` and `readableJobRepos` for a list, whose set goes into the store's query, and
  `readableJob` and `readableRun` for one, which is `NOT_FOUND` when the caller may not read it. A new
  one needs a call in `readCalls` (`TestAReadNeedsReadAccessOnTheForge`), and a stream a case in
  `TestStreamsShowOnlyTheJobsAPersonMayRead`
  ([ADR 0027](../../docs/adr/0027-the-forge-decides-who-may-read-a-repositorys-jobs.md)).
- Every method sets `(jidoka.v1.access)`, which `requireAccess` applies. A method without it is
  refused (`TestEveryMethodInTheContractStatesItsAccess`).
- MCP has no actions of its own: a method with `(jidoka.v1.mcp_tool) = true` is a tool that runs
  that procedure. `docs/mcp.md` lists every tool (`TestMCPDocListsEveryTool`), and each example
  in `docs/run-api.md` parses into its message (`TestRunAPIDocExamples`).
- A failure on the control plane's side is answered as `internal error` and its cause goes to
  the log (`hideInternalErrors`, `Server.internal`), on the API, MCP, the runner protocol and
  GitHub sign-in (`TestAFailureOnTheControlPlanesSideIsLoggedNotAnswered`). Every answer under
  `/api/`, `/mcp` and `/auth/` carries `Cache-Control: no-store` (`TestAPIAnswersAreNeverStored`).
- `commentWriter` is the one place that says whose comments on a pull request count: a member who
  may start jobs, by the ID of their linked account, whom the forge lets write to the repository,
  or a bot that `review_bots` names. Any failure is an error and never a guess
  (`TestWhoseCommentsCount`).
- Request handling keeps no state that changes an answer, so any `api` replica answers a
  request the same ([ADR 0018](../../docs/adr/0018-a-stateless-api-tier.md)). The sign-in limit
  is identity's, in the database. The GitHub lookup cache is per process and lives
  `githubCacheTTL`.
- `Serve` runs one `Role` ([ADR 0016](../../docs/adr/0016-control-plane-roles.md)). `Role.serves`
  says which methods a role answers, and `Role.schedules` whether it runs the leader's work. A
  role other than `RoleAll` needs the changes channel, so it is refused on SQLite, and it answers
  `Reload` with FAILED_PRECONDITION, since each process loaded the factory itself
  (`TestASplitControlPlaneSaysToRestartInsteadOfReloading`).
- Only the leader, which holds the `control-plane` row of `leader_leases`, runs
  `runBackgroundWorkers` (`leader.go`): the job workflows with their supervisor, the lease sweep
  and the outbox worker, the automation schedules, the tracker pollers, sign-in pruning and
  retention.
- `WatchJobs` and `WatchJob` are server streams fed by `feed`
  ([ADR 0008](../../docs/adr/0008-live-updates-over-connect-streams.md)), which hears the
  stores' `OnChange` and `OnOutput` only after a commit, and on PostgreSQL the other processes'
  changes over the changes channel. The feed only wakes a stream: `WatchJob` reads the event log
  from the database after the last seq it sent, and subscribes before it reads, so a reconnect
  has no gap and no duplicate. `publish` never blocks.
- A watch sends a heartbeat once it has sent nothing for `watchKeepalive`, so a proxy that
  closes an idle response keeps it open
  (`TestAQuietWatchSendsAHeartbeatEvery30SecondsUntilItsClientLeaves`).
- A server-streaming procedure lives past `httpReadTimeout` and `httpWriteTimeout`
  (`outliveTimeouts`), and each message has a write deadline that `send` clears once the message
  is written (`TestAQuietStreamOutlivesTheServersTimeoutsAndItsLastMessage`). It ends when
  `feed.close` runs on shutdown, because `http.Server.Shutdown` waits for handlers. A new wrapper
  around `http.ResponseWriter` must pass `Flush` and `Unwrap` through
  (`TestAStreamSendsEachMessageAtOnceWhileItStaysOpen`).
- The runner protocol has one handler per runner message, `runnerSession.answer`, which both the
  stream and `Exchange` call, so the long poll cannot drift from the stream. Only a runner token
  reaches it (`requireRunner`), and it acts only on runs assigned to that runner (`ownedRun`). It
  answers at most `maxAnswering` of a runner's messages at once and reads no more meanwhile
  (`TestAStreamAnswersABoundedNumberOfMessagesAtOnce`). A stream hands out runs and Cancels
  (`runHandout`) apart from reading its runner's messages, so looking for a run after every
  change to a job never holds back a runner's events or completion
  (`TestAStreamAnswersItsRunnerWhileItLooksForARun`). `Serve` speaks h2c, because a bidi
  stream needs HTTP/2.
- At most `maxLookers` streams of runners of one kind (`runnerKind`: labels, harnesses, isolation,
  probed) look for a run at once because a change woke them (`lookers`). A burst of queued runs then
  costs a few looks a run, not one a waiting runner. A stream kept from looking is noted, and a
  looker whose runner has no free slot left nudges one, so a run left in the queue is not left for
  the backstop (`TestOnlyMaxLookersOfOneKindLookAtOnce`,
  `TestEveryWaitingRunnerGetsARunThoughOnlySomeLookAtOnce`). A Ready and the backstop always look,
  since a run can become one a runner may take with no change, as a retry's backoff ends.
- A job's page lists the jobs it started and the jobs they started, leaving out one the caller may
  not read with the jobs it started (`linkedJobs`, `TestALinkedJobThePersonMayNotReadIsLeftOut`).
  It asks the forge how each open pull request's checks stand, for at most `checksReadTimeout`, and
  leaves out what it does not hear. A gate shows the jobs the trigger steps after it would start
  from the checkpoint the run paused with (`gateTriggers`).
- A public project with a private home repository, or with a private project in the same home, is
  warned about at start and by `Reload` (`homeWarnings`). A forge that gives no answer is a warning too, and never stops either.
- `config.yaml` sets the cap, the home repository, the auto-merge and the daily budget of the
  projects it lists, and Settings those of the others. `dailyBudgets` gives the engine a job's
  project's and automation's daily budgets (`daily_budget_test.go`). The engine asks
  `projectAutoMerge` before each merge, so a project that is no longer connected merges nothing
  (`TestAProjectsAutoMergeComesFromTheFileThatListsItOrFromSettings`). `New` and `Reload` refuse a `config.yaml` that takes away, or gives a home repository
  to, one that Settings names (`checkAddedHomes`,
  `TestAReloadAppliesAHomeRepositoryAndRefusesOneThatBreaksSettings`).
- `telemetry.otlp_endpoint` is read at startup, so a reload that changes it reports it as
  needing a restart (`TestReloadTreatsTheOTLPEndpointAsRestartOnly`). So is
  `telemetry.metrics_listen`.
- `telemetry.metrics_listen` opens a listener of its own in every role, which serves only
  `GET /metrics` from the `internal/metrics/prometheus` registry; with it empty, none opens and
  every module records to `metrics.Discard`. `/metrics` on the main listener never serves metrics
  (`TestTheMetricsListenerServesMetricsAndTheMainOneNever`). Start warns when it has no
  `JIDOKA_METRICS_TOKEN` ([ADR 0029](../../docs/adr/0029-metrics-are-scraped-from-a-listener-of-their-own.md)).
- The figures about the whole database, the queue, the fleet and the outbox's backlog
  (`metrics.go`), are one of the leader's background workers: it reads them on a timer, never on a
  scrape, and clears them when it loses the lease, so only the lease holder reports them
  (`TestOnlyTheLeaseHolderReportsTheQueue`, `TestTheOutboxReportsItsBacklogAndEachAttempt`).
- Each process reports its own work (`api_metrics.go`): `timed` times every unary call of the API
  and the runner protocol by its procedure and Connect code, and `counted` counts each stream as
  open once its caller may open it, never timing it. A procedure label comes from the contract
  after `contractMethod` finds it, so an unknown path is a 404 and adds no series
  (`TestAnUnknownRouteOrMethodAddsNoLabelValue`). `jidoka_leader` is 1 while
  `runBackgroundWorkers` runs. A batch of a run's events is timed from the stream taking it to its
  commit, the one part of event delivery whose two ends are on this process's clock.
  `docs/configuration.md` lists every metric a process makes
  (`TestTheConfigurationDocListsEveryMetric`).
- Every forge, tracker and trace collector the control plane calls is wrapped in `services.go`,
  where it is built, in `New` and in `Reload`: its calls are timed by the forge's kind or the
  tracker's name, never a host, and by the port's method, never a path. The wrappers embed
  nothing, so a method added to a port fails to compile until it is measured.
- The sign-in limit, sessions and the audit log take a request's address from `requestFrom`:
  the address that sent it, unless that is in `server.trusted_proxies`. Then it is the first
  entry of `X-Forwarded-For`, read from the right, that is not in `server.trusted_proxies`, and
  never one further left (`TestARequestCountsAsTheAddressATrustedProxySaw`). An audit line
  records both, as `ip` and `peer`. `TrustedProxyWarnings` warns at start about an entry that
  holds an address of this machine, since every process here can connect from it, and about any
  other range wider than one address
  (`TestStartWarnsAboutATrustedAddressThisMachineCanConnectFrom`).
- `proxyHeaders` removes `auth.proxy.header` and `Jidoka-Proxy-Secret` from every request
  before anything reads them (`TestTheProxysHeadersNeverReachAHandler`). The header counts only
  with the secret, since an agent's step or a forwarded peer can share the proxy's address
  (`TestAForgedHeaderFromTheProxysOwnAddressSignsInNobody`). When `server.trusted_proxies` lists
  any address the sender must be in it too; when it is empty the secret alone proves the proxy
  (`TestTheSecretAloneProvesTheProxyWhenNoAddressIsTrusted`). It is checked on every request and
  makes no session. A browser it names is that member or nobody, whatever cookie it holds; only a
  token in `Authorization` counts over it (`TestAPersonTheProxyNamesIsThatMemberOrNobody`). Each
  refusal is audited.
- `MergePullRequest` decides nothing about a job. It merges an open pull request with Jidoka's
  token, only at the head the job's last merge gate run judged (`judgedHead`). It refuses an eval
  job, a pull request still waiting for checks, and one with commits pushed since. It signals
  `orchestrator.Merged`, and the job's workflow ends the job when it sees the merge.
- The web app reads with `useQuery` and writes with `useWrite` from `src/query.tsx`, never with a
  Connect client in an effect ([ADR 0006](../../docs/adr/0006-server-state-in-query-cache.md)).
  `src/live.ts` is the only place that opens a stream: `WatchJobs` and `WatchJob` say which reads
  of jobs went stale, so job screens do not poll. The one exception is a queued job, since why it
  waits turns on the runners, which no stream announces. Fleet, automations, setup and a running
  eval poll with `refetchInterval`.
- Screens follow [the design system](../../docs/design-system.md): only state has colour, and a
  state is an icon and a word. `src/design-tokens.test.ts` holds the colours to WCAG AA, and
  every source file to the tokens: no colour literal, raw length or inline style.
- `web/dist` is committed. After a web change run `npm run build` and commit it; CI fails when it
  is stale.

## Tests

- `go test ./internal/controlplane` (contract, on SQLite; set `TEST_POSTGRES_URL` for PostgreSQL)
- `cd internal/controlplane/web && npm test` (Vitest), and `npm run build` to type-check
- `just e2e` (screenshots against fixtures, layout checks and sloplint)
