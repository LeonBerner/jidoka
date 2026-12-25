# 0006: The web app holds server state in a TanStack Query cache, through Connect-Query

*   **Status:** Accepted
*   **Date:** 2026-12-06
*   **Epic:** [#67](https://github.com/LeonBerner/jidoka/issues/67), issue [#113](https://github.com/LeonBerner/jidoka/issues/113)

## Context

Every screen loaded its data its own way. One used a `useEffect` with a `setTimeout` poll loop.
Others used a status loader, a hand-written cache for Settings, or a cursor poller for run events.
Each one handled cancellation, out-of-order replies, refetching after a change and the signed-out
state by itself, and the app cached nothing between screens. Coder and Argo CD put server state in
TanStack Query, and `@connectrpc/connect-query` turns each RPC of a service schema into typed hooks
and query keys.

## Decision

- **One `QueryClient` and the Connect `TransportProvider`** wrap the app (`src/api/query.tsx`).
  Reads are `useQuery`, writes are `useMutation` (`useWrite`), and nothing calls a Connect
  client from an effect.
- **Nothing is fresh, and the cache keeps unused answers for five minutes.** A screen shows the
  cached answer at once and asks again behind it. Five minutes covers a move between screens,
  and it is short enough that a screen opened after a long absence starts from a skeleton.
  As before, the app does not retry a read. The screen says so and offers Retry, and a poll
  asks again.
- **Polling is `refetchInterval` on the query.** The intervals are the ones the loops had. The
  fleet, the job, run events and automations poll every 2 s. The inbox and the setup poll every
  10 s, and the dashboard every 15 s. #81 can drop polling with a change to one option per
  query.
- **Polling stops in a hidden tab.** Polling pauses while the tab is hidden
  (`refetchIntervalInBackground` stays false). Every read asks again when the tab becomes
  visible or the window regains focus, through the custom `focusManager` listener in
  `query.tsx`. The loops that this replaces kept running in hidden tabs.
- **A write invalidates by key.** `useWrite` invalidates every read of the method's service
  (`createConnectQueryKey({ schema, cardinality: "finite" })`, always with the cardinality,
  [connect-query-es#449](https://github.com/connectrpc/connect-query-es/pull/449)), and waits
  for the reads on screen to answer. A write whose answer is the new state stores it
  instead (`useSeed`).
- **A run's events are one query that appends.** `ListRunEvents` is a cursor over an
  append-only log. `useInfiniteQuery` would ask again for every page on each poll. The
  query function reads the cached events instead, and asks only for what follows its cursor.
- **The cache routes a sign-out, once.** `SignedOutError` from any query or mutation reaches
  the `QueryCache` and `MutationCache` handlers. They end the session: the session read says
  nobody is signed in, and the cache drops every other answer. Screens show no
  error for it. A call that answers with it by design, such as a token that is no good,
  sets `meta: answersSignedOut`.

## Consequences

- The bundle grows by about 34 kB (13 kB gzipped).
- Tests get a fresh client per render (`src/testing/dom.ts`) and keep asserting through
  `mockApi`. A page that is left and shown again in one test finds its answers cached.
- A screen opened again shows its last answer for a moment, then the new one. Screens whose
  data a write changed while they were away show the old answer until the refetch on mount
  finishes.
