# internal/controlplane

The control plane's HTTP server, and the web app it embeds.

## Owns

- `internal/controlplane`: the API under `/api/` (Connect handlers for each service in
  [`api/jidoka/v1`](../../api/jidoka/v1)), `/mcp`, the runner routes, GitHub OAuth, live reload,
  audit logs and the leader that runs the background loops. It owns no table.
- `internal/controlplane/web`: the React app in TypeScript, its generated client in `src/gen`,
  and the built `dist/`, which Go embeds.

## Invariants

- The API is the contract in `api/jidoka/v1` ([ADR 0003](../../docs/adr/0003-api-contract.md)).
  A change starts in a `.proto` file, then `just generate`. Never edit the generated Go or
  `web/src/gen` by hand; CI fails when they differ from what the script writes.
- Every method sets `(jidoka.v1.access)`, which `requireAccess` applies. A method without it is
  refused (`TestEveryMethodInTheContractStatesItsAccess`).
- MCP has no actions of its own: a method with `(jidoka.v1.mcp_tool) = true` is a tool that runs
  that procedure. `docs/mcp.md` lists every tool (`TestMCPDocListsEveryTool`), and each example
  in `docs/run-api.md` parses into its message (`TestRunAPIDocExamples`).
- The web app reads with `useQuery` and writes with `useWrite` from `src/query.tsx`, never with a
  Connect client in an effect ([ADR 0006](../../docs/adr/0006-server-state-in-query-cache.md)).
  The one exception is `src/live.ts`, the only place that opens a stream: `WatchJobs` and
  `WatchJob` say which reads of jobs went stale and the cache asks for them again, so job
  screens do not poll. Fleet, automations and setup still poll with `refetchInterval`.
- Screens follow [the design system](../../docs/design-system.md): only state has colour, and a
  state is an icon and a word. `src/design-tokens.test.ts` holds the colours to WCAG AA.
- `web/dist` is committed. After a web change run `npm run build` and commit it; CI fails when it
  is stale.

## Tests

- `go test ./internal/controlplane` (contract, on SQLite; set `TEST_POSTGRES_URL` for PostgreSQL)
- `cd internal/controlplane/web && npm test` (Vitest), and `npm run build` to type-check
- `just e2e` (screenshots against fixtures, layout checks and sloplint)
