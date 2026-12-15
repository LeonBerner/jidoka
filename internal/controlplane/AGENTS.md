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
- Every method sets `(jidoka.v1.access)`, which `requireAccess` applies. A method without it is
  refused (`TestEveryMethodInTheContractStatesItsAccess`).
- A failure on the control plane's side is answered as `internal error` and its cause goes to
  the log (`hideInternalErrors`, `Server.internal`), on the API, MCP, the runner protocol and
  GitHub sign-in (`TestAFailureOnTheControlPlanesSideIsLoggedNotAnswered`). Every answer under
  `/api/`, `/mcp` and `/auth/` carries `Cache-Control: no-store` (`TestAPIAnswersAreNeverStored`).
- MCP has no actions of its own: a method with `(jidoka.v1.mcp_tool) = true` is a tool that runs
  that procedure. `docs/mcp.md` lists every tool (`TestMCPDocListsEveryTool`), and each example
  in `docs/run-api.md` parses into its message (`TestRunAPIDocExamples`).
- `WatchJobs` and `WatchJob` are server streams fed by `feed`
  ([ADR 0008](../../docs/adr/0008-live-updates-over-connect-streams.md)). `New` connects `jobstore.Store.OnChange`
  and `runstore.Store.OnOutput` to `announce`, and the stores call them only after a commit.
  `hear` publishes a change to the feed and, unless it is only output, calls `engine.Wake`, so
  the delivery loop looks at the outbox once a commit has written to it. On PostgreSQL,
  `announce` also sends the change on the changes channel, and `shareChanges` hears the other
  processes' changes there ([ADR 0016](../../docs/adr/0016-control-plane-roles.md)).
- `Serve` runs one `Role`. `Role.serves` says which methods of the contract a role answers, and
  `Role.schedules` whether it runs the leader's work. A role other than `RoleAll` needs the
  changes channel, so it is refused on SQLite. Each process loaded the factory itself, so `Reload`
  answers FAILED_PRECONDITION on any role but `RoleAll`, and `GetFactoryChanges` says to
  restart instead (`TestASplitControlPlaneSaysToRestartInsteadOfReloading`). The feed only wakes a stream. `WatchJob` reads the event log from the database after the last seq it
  sent, and subscribes before it reads, so a reconnect with the last seq has no gap and no
  duplicate. A stream sends at most one batch per `watchBatchInterval` (250 ms), and `publish`
  never blocks. A watch sends each message through its `watchStream`, which sends a heartbeat
  once the watch has sent nothing for `watchKeepalive` (30 s), so a proxy that closes an idle
  response keeps it open. The web app ignores heartbeats
  (`TestAQuietWatchSendsAHeartbeatEvery30SecondsUntilItsClientLeaves`).
- `telemetry.otlp_endpoint` turns traces on (`telemetry.go`): `New` makes the OTLP exporter the engine
  sends spans through and sets `jobstore.Store.SetTracing`, so jobs created from then on are traced
  ([ADR 0011](../../docs/adr/0011-job-traces-from-the-outbox.md)). It is read at startup, so a reload
  that changes it reports it as needing a restart (`TestReloadTreatsTheOTLPEndpointAsRestartOnly`).
- A server-streaming procedure lives past `httpReadTimeout` and `httpWriteTimeout`
  (`outliveTimeouts`), and each message has a write deadline that `send` clears once the message
  is written: on HTTP/2 a deadline that passes resets a quiet stream too
  (`TestAQuietStreamOutlivesTheServersTimeoutsAndItsLastMessage`). It ends when `feed.close`
  runs on shutdown, because `http.Server.Shutdown` waits for handlers. A new wrapper around
  `http.ResponseWriter` must pass `Flush` and `Unwrap` through; `TestAStreamSendsEachMessageAtOnceWhileItStaysOpen`
  catches one that does not.
- The runner protocol has one handler per runner message, `runnerSession.answer`, which both the
  stream and `Exchange` call, so the long poll cannot drift from the stream. Only a runner token
  reaches it (`requireRunner`), and it acts only on runs assigned to that runner (`ownedRun`). The
  runner stream also lives past the server timeouts and ends on `feed.close`. A run it assigned or
  heard a heartbeat for gets a Cancel as soon as its job changes. It answers at most
  `maxAnswering` of the runner's messages at once and reads no more meanwhile
  (`TestAStreamAnswersABoundedNumberOfMessagesAtOnce`). `Serve` speaks h2c, because a bidi
  stream needs HTTP/2.
- Request handling keeps no state that changes an answer, so any `api` replica answers a
  request the same ([ADR 0018](../../docs/adr/0018-a-stateless-api-tier.md)). `allowSignIn`
  asks identity, which keeps the sign-in limit in the database. The GitHub lookup cache is per
  process and lives `githubCacheTTL`.
- The sign-in limit, sessions and the audit log take a request's address from `requestFrom`:
  the address that sent it, unless that is in `server.trusted_proxies`. Then it is the first
  entry of `X-Forwarded-For`, read from the right, that is not in `server.trusted_proxies`, and
  never one further left (`TestARequestCountsAsTheAddressATrustedProxySaw`). It reads the header in
  place (`TestReadingXForwardedForAllocatesNothing`). An audit line records both, as `ip` and
  `peer`. `TrustedProxyWarnings` warns at start about an entry that holds an address of this
  machine, loopback included, since every process here can connect from it, and about any other
  range wider than one address (`TestStartWarnsAboutATrustedAddressThisMachineCanConnectFrom`).
- `proxyHeaders` removes `auth.proxy.header` and `Jidoka-Proxy-Secret` from every request
  before anything reads them (`TestTheProxysHeadersNeverReachAHandler`). The header counts only
  with the secret, since an agent's step or a forwarded peer can share the proxy's address
  (`TestAForgedHeaderFromTheProxysOwnAddressSignsInNobody`). When `server.trusted_proxies` lists
  any address the sender must be in it too; when it is empty the secret alone proves the proxy,
  so a proxy on this machine never needs loopback trusted
  (`TestTheSecretAloneProvesTheProxyWhenNoAddressIsTrusted`). It is checked on every request and
  makes no session. A browser it names is that member or nobody, whatever cookie it holds; only a
  token in `Authorization` counts over it (`TestAPersonTheProxyNamesIsThatMemberOrNobody`). Each
  refusal is audited, and `GetAuthStatus` says why in `proxy_refusal`.
- The web app reads with `useQuery` and writes with `useWrite` from `src/query.tsx`, never with a
  Connect client in an effect ([ADR 0006](../../docs/adr/0006-server-state-in-query-cache.md)).
  The one exception is `src/live.ts`, the only place that opens a stream: `WatchJobs` and
  `WatchJob` say which reads of jobs went stale and the cache asks for them again, so job
  screens do not poll, but for the one queued job a page or the Jobs preview shows: why it waits
  turns on the runners, which no stream announces, so `useJob` reads it again every 2 s while it is
  queued. Fleet, automations and setup still poll with `refetchInterval`, and Evals every 10 s while
  an eval runs.
- `GetJob` lists a job's `deliveries`: outbox rows not yet delivered or ended with an error
  ([ADR 0010](../../docs/adr/0010-transactional-outbox.md)). The job page shows those that failed
  or were given up on. A delivery that fails, is retried or is given up on reports its job
  through `OnChange`, so `WatchJobs` names the job and the open page reads it again at once.
- Screens follow [the design system](../../docs/design-system.md): only state has colour, and a
  state is an icon and a word. `src/design-tokens.test.ts` holds the colours to WCAG AA, and
  every source file to the tokens: no colour literal, raw length or inline style.
- `web/dist` is committed. After a web change run `npm run build` and commit it; CI fails when it
  is stale.
- The leader holds the `control-plane` row of `leader_leases` for 45 s and renews it every 15 s
  (`leader.go`). Only it runs `runBackgroundWorkers`: the job workflows with their supervisor,
  the lease sweep and the outbox worker, the automation schedules, the tracker pollers, sign-in
  pruning and retention.
- `MergePullRequest` decides nothing about a job. It merges an open pull request with Jidoka's
  token, only at the head the job's last merge gate run judged (`judgedHead`). It refuses an eval
  job, a pull request still waiting for checks, and one with commits pushed since. It audits
  `job.merged` and signals `orchestrator.Merged`, and the job's workflow ends the job when it
  sees the merge.

## Tests

- `go test ./internal/controlplane` (contract, on SQLite; set `TEST_POSTGRES_URL` for PostgreSQL)
- `cd internal/controlplane/web && npm test` (Vitest), and `npm run build` to type-check
- `just e2e` (screenshots against fixtures, layout checks and sloplint)
