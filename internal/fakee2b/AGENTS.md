# internal/fakee2b

A fake E2B for tests.

## Owns

- `internal/fakee2b`: `Server`, two `httptest` servers: E2B's control API at `APIURL` and the
  sandbox proxy with each sandbox's envd at `SandboxURL`. A sandbox's files live below
  `Root/<sandbox id>`, and its processes run on this machine through the test's `StartFunc`.

## Invariants

- It answers as E2B does, from the OpenAPI specs and envd's process service, for the calls
  `internal/e2brunner` makes. A new call there needs an answer here that matches E2B's, or the
  runner's tests prove nothing. It refuses a field it does not know in a create or a process call.
- A control call must carry the API key. A call to envd must not, and must name a running sandbox,
  port `49983` and the sandbox's access token, with the user `user`.
- A process runs with only its Start request's `envs` and what the test's command adds, in its own
  process group. Killing the sandbox stops that group and breaks off its streams.
- Output that no stream follows is lost, as with envd. `Connect` streams events from the moment it
  subscribes, starting with the process's start.
- A snapshot is a copy of its sandbox's files, and a sandbox created from one gets a copy of that.
  It refuses a snapshot that would hold the memory.
- Change its behavior with `SetPageSize`, `SetChunkSize`, `LoseNextCreate`, `RefuseSnapshots` and
  `DropStreams`, and read what it recorded with `Sandboxes` and `Snapshots`, while requests may be running.

## Tests

It has no tests of its own. These use it:

- `go test ./internal/e2brunner` (contract)
- `go test ./internal/agentrunner` (contract)
