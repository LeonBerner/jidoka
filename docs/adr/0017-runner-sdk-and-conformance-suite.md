# 0017: A public Go runner SDK, and one conformance suite every runner passes

*   **Status:** Accepted
*   **Date:** 2026-12-08
*   **Epic:** [#67](https://github.com/LeonBerner/jidoka/issues/67), issue [#95](https://github.com/LeonBerner/jidoka/issues/95)

## Context

[ADR 0015](0015-runner-protocol-over-one-stream.md) made the runner protocol one Connect
service with a spec, [docs/runner-protocol.md](../runner-protocol.md), so a runner can be
written in any language. The runner's side of the protocol lived in `internal/agentrunner`,
which no code outside this module can import. The only tests of the wire were that package's
tests against its own fake control plane. Someone writing a runner had nothing to check it
against, and the spec could drift from what Jidoka's runner did without a test failing.

## Decision

- **A Go SDK in `api/runner/sdk`.** The runner's side of the protocol moved there from
  `internal/agentrunner`: the stream and the long-poll fallback, the slots, the lease, the
  event spool and the retries of a completion. `Run(ctx, Config, Executor)` is the runner's
  whole loop. An `Executor` runs one run and returns its `runnerv1.Completion`, and `EventLog`
  appends a run's events to the spool. The SDK imports only `api/runner/v1`. Jidoka's local,
  Docker and Kubernetes runners run on it, and so does `api/runner/sdk/example`, a runner of
  under 150 lines.
- **One conformance suite in `api/runner/conformance`.** It is a Go package, as
  `testing/fstest` is. `Run(t, Options, start)` serves a fresh control plane for each case,
  over a stream or by `Exchange` only, and calls `start` to launch the runner under test, in
  the test's process or as a process in any language. It checks what the runner sends: the
  hello and one ready for each free slot, events in order and within their limits, the cursor,
  retries, cancels, heartbeats, a broken stream, the fallback, a rejected token and a run with
  an invalid ID. Each check quotes the sentence of the spec it holds the runner to.
- **Every runner passes it.** The example's test and `TestProtocolConformance` in
  `internal/agentrunner` run it, the latter on the local, Docker and Kubernetes runners. A
  behavior of the protocol is tested in the suite. A runner's own tests keep what the spec does
  not say, such as its log lines and how long it retries a completion.
- **The spec, the types and the suite change together.** A rule the suite checks is a sentence
  in the spec.

## Alternatives considered

- **The SDK under `internal/`.** Its exported names would stay ours alone to change, but no
  runner outside this module could use it, and the behavior the spec describes would live in a
  package others can only read.
- **A separate repository or Go module.** A versioned module suits a protocol with outside
  users. Jidoka has none yet, and changes the protocol together with its runners
  ([ADR 0002](0002-no-backward-compatibility.md)), so a second module would need a release for
  every change to the wire. `api/` is already the part of this module that others use, so the
  SDK lives beside the types it speaks.
- **A suite of the wire alone, with no SDK.** It would check other people's runners, but
  Jidoka's runners would keep a private client, and anyone writing a runner in Go would write
  the stream, the fallback and the spool again.

## Consequences

- A runner in Go is an `Executor` and a `main` function. A runner in another language runs the
  suite from a short Go test that starts its process.
- The suite found two places where Jidoka's runner broke the spec. Events the control plane
  refused for good were sent again every second, and a runner whose token was rejected did not
  ask less often within the first eight seconds. Both are fixed.
- The suite takes 20 to 35 seconds for each runner with a heartbeat of 300 ms. Eight of them
  go to watching a runner with a rejected token ask less often.
- The suite checks only the runner's side. The control plane's side of the protocol is tested
  in `internal/controlplane`.
- The SDK's exported names become a promise to runners outside this module once there are
  some. Until then ADR 0002 applies: change them with the protocol and its runners.
