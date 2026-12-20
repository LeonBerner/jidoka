# 0018: The API tier keeps no state of its own, and the e2e suite runs behind a load balancer

*   **Status:** Accepted
*   **Date:** 2026-12-08
*   **Epic:** [#67](https://github.com/LeonBerner/jidoka/issues/67), issue [#97](https://github.com/LeonBerner/jidoka/issues/97)

## Context

[ADR 0016](0016-control-plane-roles.md) lets the `api` role run as many replicas behind a load
balancer, and shares each commit between the processes over `LISTEN`/`NOTIFY`. A request can
reach any replica, so a replica must not answer differently because of something it holds in
memory.

Two parts of request handling held state in memory:

- The limit on attempts to sign in was a token bucket per address in each process. With three
  replicas, an address got three buckets, so the limit tripled.
- Each process caches the GitHub lookups behind `GetSetup` and the GitHub settings for 30
  seconds. `AddProject` and `RemoveProject` clear the entries of their repository, only in
  the process that served them.

The rest of the state in memory does not change an answer. Sign-in, OAuth, sessions, invites
and the fleet are in the database. A runner session lives as long as its stream, on the one
process that serves the stream. The GitHub App and Linear access tokens are credentials that
each process can get for itself.

## Decision

- Identity keeps the sign-in limit in the `sign_in_limits` table. The limit is still a token
  bucket per address: 10 attempts at once, then one more every 3 seconds. The bucket is one
  time, `paid_off_at`: the time when the address earns back every attempt. One `UPDATE`
  takes an attempt and records whether it was within the limit, so two replicas never both
  spend the last attempt. A full bucket is the same as no row, and the auth prune deletes it.
- The GitHub lookup cache stays in each process. Every answer in it is at most 30 seconds old
  on every replica, as it already was for a change made on GitHub. Each request reads from the
  database the projects that the cache answers for. When `AddProject` clears the cache, only the
  next answer of the same replica becomes fresh at once.
- `JIDOKA_E2E_API_REPLICAS=3` runs every e2e test that `startWith` builds on a fresh PostgreSQL
  database, as one `scheduler` and three `api` processes. A proxy in front of them sends each
  request to the next replica in turn. It speaks HTTP/2 without TLS, so the runner's stream goes
  through it. CI runs the whole suite in this mode in the PostgreSQL job.

## Consequences

- An address gets the same 10 attempts no matter how many replicas serve it.
- Each attempt to sign in costs two statements: one creates the bucket if it is missing, and
  one takes the attempt. sqlc cannot bind a named argument in an `ON CONFLICT` clause on
  SQLite, so the two cannot be one `INSERT`.
- `TestEveryAPIProcessStreamsEveryEventOfAJob` watches a job on each replica directly, and
  every replica hears `run.ended` in under a second, whichever process wrote it.
  `TestTheSignInLimitHoldsAcrossTheAPIProcesses` spreads sign-in attempts across the replicas.
  Both fail when someone reverts the fix that they prove.
- A new piece of state in memory on the request path needs the same test: does a request to
  another replica answer the same? If it does not, the state belongs in the database.

