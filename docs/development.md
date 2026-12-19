# Development

## Requirements

- Go, Node.js with npm, `just`, the GitHub CLI and Git, at the versions in
  [`.tool-versions`](../.tool-versions). The [dev container](#dev-container) has all of them.
- Java 11 or newer for the TLA+ checks under [Formal checks](#formal-checks)

### Dev container

[`.devcontainer/`](../.devcontainer) builds the toolchain in `.tool-versions` on Debian bookworm,
with Python 3, so `just build` and `just check` behave as they do in CI. It builds Git from source,
because the runner's tests plant hooks set in config, which bookworm's Git is too old to run. It
works with VS Code's Dev Containers extension, GitHub Codespaces and the `devcontainer` CLI:

```sh
npx @devcontainers/cli up --workspace-folder .
npx @devcontainers/cli exec --workspace-folder . just check
```

You work as `dev`, a user with your UID, so the files you write to the checkout stay yours. The Go
module and build caches and the web app's `node_modules` live on volumes, so a rebuilt container
does not download them again. Creating the container runs `go mod download` and `npm ci`. Port
7331 is forwarded for `just local`. Open it on a clone, not a git worktree: a worktree's `.git`
names a folder on the host that the container does not mount, so git fails inside it.

Two things are left out on purpose:

- **The agent CLIs.** Run jobs from a runner on the host, where your agent logins are.
- **Playwright's browsers.** The screenshot baselines are rendered in the pinned Playwright image,
  and a browser in this container would render fonts differently. Run `just e2e` on the host, as
  [Web screenshots and sloplint](#web-screenshots-and-sloplint) describes.

### Bump a tool

Change its version in `.tool-versions`, then run `python3 -m unittest scripts/test_toolchain.py`. It
lists every other place that still pins the old one: `go.mod`, the Dockerfiles under `deploy/` and
the dev container. CI reads Go from `go.mod` and Node.js from `.tool-versions`. Dependabot bumps
the base images. Its pull request for a new Go or Node.js version fails the test until you bump
`.tool-versions` and `go.mod` on the same branch.

## Build

Build the React application, embed it, and compile Jidoka:

```sh
just build
```

The binary is written to `bin/jidoka`.

For backend-only changes that do not touch the frontend, the tracked production
assets allow a direct Go build:

```sh
go build ./...
```

## Change the API

The public API is defined in `api/jidoka/v1/*.proto` ([ADR 0003](adr/0003-api-contract.md)). The Go
messages, the Connect handler interfaces and the TypeScript client in
`internal/controlplane/web/src/gen` are generated from it and committed. After you change a
`.proto` file, regenerate them and commit the result:

```sh
just generate
```

This runs `npm ci` in the web package, which supplies `buf` and `protoc-gen-es`, then
`scripts/generate.sh`, which lints the protos and runs `buf generate`. The Go plugins are `tool`
directives in `go.mod`, so there is nothing else to install. CI runs the same script and fails when
`api/` or `src/gen/` differ from what is committed. The script also regenerates the typed queries
(see "Change a query").

The web app's source is TypeScript. `tsconfig.app.json` turns `strict` on and `allowJs` off, so
`tsc --noEmit` checks every source file under `src/`, and the generated client with them. It has
no Node types, so app code that reaches for `process` or `Buffer` fails the build instead of
throwing in the browser. Components
take typed props, and data from the API has its generated message type.

The unit tests run on Vitest in the jsdom environment (`npm test`), share `vite.config.ts` and the
`@/` alias with the app, and are TypeScript too. `tsconfig.test.json` extends the app config, adds
the Node types and checks them. `tsconfig.json` only references the two, so editors find the right
one for each file. `src/test-fixtures.ts` builds their messages from the generated types, so renaming a field in a
`.proto` file fails the build in a test that sets it. Only `e2e/`, the browser gate that runs as
plain Node, stays JavaScript.

The web app reads and writes the control plane through TanStack Query and Connect-Query
([ADR 0006](adr/0006-server-state-in-query-cache.md)). A screen reads with `useQuery` and writes with `useWrite` from `src/query.tsx`, which asks again
for every read of the service it changed. Job reads do not poll: `src/live.ts` follows the
`WatchJobs` and `WatchJob` streams and asks again for the reads a change makes stale
([ADR 0008](adr/0008-live-updates-over-connect-streams.md)). Runners, automations, setup and a running eval poll
with `refetchInterval`. Tests render into a fresh cache and answer the calls with `mockApi`, so
a screen that is left and shown again in one test finds what it loaded.

Every method needs an `option (jidoka.v1.access) = ...;` naming the access it requires, and a Go
test fails without one. Renaming a field in a `.proto` file makes `npm run build` fail where the web
app or a test reads it, because `tsc --noEmit` runs before `vite build`.

## Change a query

A module that has moved to sqlc writes its queries in `internal/<module>/queries/`
([ADR 0005](adr/0005-typed-queries-with-sqlc.md)). `shared.sql` holds the queries that read the
same on SQLite and PostgreSQL. `sqlite.sql` and `postgres.sql` hold the few that must differ, under
the same names. sqlc checks them against the goose migrations in `internal/database/migrations`.
After you change a query or a migration, regenerate and commit
`internal/<module>/internal/sqlitedb` and `internal/<module>/internal/postgresdb`:

```sh
just generate
```

The script runs sqlc, then `internal/tools/sqlcshare`, which makes the PostgreSQL package share its
types with the SQLite one and fails when the two engines' queries return different shapes. CI runs
the script and fails when the generated directories differ from what is committed.

## Run locally

```sh
mkdir -p ../jidoka-dev && ./bin/jidoka init ../jidoka-dev
```

Set `github.handle` and `github.repositories` in `../jidoka-dev/config.yaml`. Use a
repository you control and a token for a bot account. Never point experiments at live state.
`just local` starts the control plane and a runner from that directory:

```sh
just local
```

## Verify

Run the complete project check before opening a pull request:

```sh
just check
```

This installs the locked frontend dependencies, regenerates the code from the API contract and the SQL queries, runs
frontend tests, type-checks and rebuilds the embedded assets, checks, vets and runs staticcheck on the Go code, runs Go tests with the race detector, and builds all
Go packages.

Focused commands are also available:

```sh
just test
python3 -m unittest discover -s deploy/kubernetes -p 'test_*.py'
(cd internal/controlplane/web && npm test)
(cd internal/controlplane/web && npm run e2e)
go test ./internal/runner
```

CI requires `check`, `Linux checks`, `Linux tests`, `macOS checks`, `PostgreSQL 16 tests`, `Web UI checks` and `Formal checks` on
the current PR revision. A pull request that changes only docs (the root Markdown files, `docs/` except
`docs/design-system/`, and module guides; [scripts/ci_changes.py](../scripts/ci_changes.py) decides) skips those and
runs `Docs checks`: the packages in [scripts/docs-tests.txt](../scripts/docs-tests.txt), whose tests read the docs.
`check` fails unless the checks the change needs passed. Run frontend builds before Go checks, not concurrently: Go embeds
`web/dist`, so replacing that directory during a build can race file discovery.
For infrastructure changes, distinguish fake-client tests from live cluster proof.
Never put runtime archives or authentication files in build contexts.

## Tests

Every Go package with tests is in one of three tiers. [`scripts/test-tiers.txt`](../scripts/test-tiers.txt)
lists each package's tier, and `go test ./internal/archtest` fails when a package with tests is not in it.

| Tier | Recipe | What its tests may do |
| --- | --- | --- |
| unit | `just test-unit` | Run pure Go: no database, no subprocess, no server. The whole tier runs in under 5 seconds once built. |
| contract | `just test-contract` | Check code against what it depends on or promises: the stores on SQLite (and PostgreSQL with `TEST_POSTGRES_URL`), forges against their fakes, the API, runner conformance, the architecture rules. |
| e2e | `just test-e2e` | Run the whole system: the built `jidoka` binary, and the control plane with a real local runner. |

Put a new package in the cheapest tier its tests fit. A test that needs a database, `git` or a
server makes its package a contract package. Move pure logic out of such a package to test it as a unit.

`just test` runs every tier with the race detector, as CI's Linux tests do; CI runs them on macOS without it. A package whose tests change the
process's environment, and so cannot call `t.Parallel`, runs them in several processes of its test
binary through [`internal/splittest`](../internal/splittest/AGENTS.md); `JIDOKA_TEST_PROCESSES` caps
how many run at once on the machine, and `1` turns it off. The bounded search of `jobs.Decide` is
pure code on one goroutine, so it skips itself under `-race`: `just test-unit` and the formal
checks run it. Each module's `AGENTS.md` lists the
commands for its own packages. `just` and CI set `GORACE=atexit_sleep_ms=0`. Without it, every
race-built process sleeps a second before it exits, and the tests start their own binary as a fake
`kubectl`, `docker` or sandbox many times. Set it when you run `go test -race` yourself. On a machine that signs commits, run the tests that create git commits
with `GIT_CONFIG_GLOBAL=/dev/null`.

New tests use fake `claude` and `gh` commands. `internal/fakegh` is the fake `gh`, and
`internal/fakeforgejo` is a fake Forgejo API server whose repositories can be backed by a local
Git remote.
`internal/e2e` runs the real control plane and a real local runner, with the shipped
pipelines. `internal/agentrunner/conformance_test.go` runs one
suite on local, Docker, Kubernetes, and E2B runners. On Kubernetes only `kubectl` is fake. It reads the real Job manifest
and starts the real sandbox code. On E2B only E2B's API is fake: `internal/fakee2b` runs the real inside half as the
sandbox's process. `TestProtocolConformance` runs the runner conformance suite,
[`api/runner/conformance`](../api/runner/conformance), on the same four, and the example runner's
test runs it too ([runner protocol](runner-protocol.md#conformance)).
`TestLoad` in `internal/e2e` puts a thousand runs on three API replicas and checks the
[service level objectives](slo.md). It runs only with `JIDOKA_LOAD=1` and PostgreSQL, and CI runs it
every day.

## Formal checks

Jidoka's own core is formally checked. Each check is a skill in `.jidoka/verify/<name>/SKILL.md`. Its
front matter names the code it covers, the commit it last described and the command that runs it, and
its body says what each property means in the code's terms and what breaks without it.
[`jidoka verify`](factory.md#formal-checks) runs the checks a change touches, and reports one that
passes as drifted until the change updates it.

A check in Go calls the real code, so a change that breaks a property fails it. A TLA+ model only
describes the code, so it lists where it departs from it, and a reviewer knows what to compare when
its `sync_commit` moves. `scripts/tlc.sh`
downloads the pinned `tla2tools.jar` once into `~/.cache/jidoka`, checks its SHA-256, and fails a spec
whose coverage shows an action that never ran. Set `JAVA_HOME` when the `java` on your `PATH` is older
than Java 11.

Each check must fail on a deliberately broken version of what it checks. Every patch in its
`mutants/` folder breaks one property. `just verify-mutants [name...]` runs each check on a copy of the
tracked files, then applies each patch in turn and expects the check to fail with the text the patch
names. Stage a new file before you run it, because the copy holds only what git tracks. The `Formal
checks` CI job runs it for every check, and `go test ./internal/archtest` checks that every check reads
as `jidoka verify` reads it and covers files that exist.

## Web screenshots and sloplint

`npm run e2e` (or `just e2e`) is the browser gate for the web app. It builds `dist/`, serves it with
every `/api/*` call answered from fixtures, and:

- opens every screen in Playwright at desktop (1440×900) and phone (390×844) and compares a
  full-page screenshot with the committed baseline in `internal/controlplane/web/e2e/screenshots/`.
  A screen is shot in dark until its redesign moves it onto the design tokens; then it lists
  `themes` in `e2e/screens.spec.js` and is shot in light too. The primitives gallery at `#/gallery`
  is shot in both;
- asserts layout promises on the rendered page (`e2e/layout.spec.js`): one heading per page, five
  items in the phone navigation, the Jobs list beside its preview, skeletons while loading, and so on;
- runs Hallmark's `sloplint --scope app --render`, pinned to a commit in `package.json`, over
  `src/` and the served screens. A Floor failure fails the gate unless
  `e2e/sloplint-baseline.json` lists it. The baseline holds the failures the UI had when the gate
  arrived, so it may only shrink; fix one and the gate asks you to drop it.

Baselines are Linux Chromium renders, because fonts render differently on each platform. On macOS
and Windows the gate runs itself in the pinned Playwright Docker image
(`mcr.microsoft.com/playwright:v<version>-noble`), so you need Docker running. On Linux it runs
directly; run `npx playwright install --with-deps chromium` once. The comparison allows a
per-pixel colour distance of 0.01, a level or two, so that Arm and x86 renders of the same page
match; a changed token still fails it.

### Add a fixture

Fixtures live in `internal/controlplane/web/e2e/fixtures/`, one scenario per file:

| Scenario | What it is |
| --- | --- |
| `factory` | an admin on a working install: jobs in every state, runners, automations, settings |
| `viewer` | `factory`, seen by a viewer |
| `empty` | a new install with no jobs, runners, automations or repositories |
| `error` | `factory` with the data endpoints failing |
| `push-held` | `factory`, with a job whose push the push guard held |
| `linked-work` | `factory`, with a plan in a home repository at its gate and after it started linked jobs in other repositories |
| `signed-out` | nobody signed in |

A scenario maps `"<METHOD> <path>[?<query>]"` to `{ "status": 200, "body": ... }`. A key with a
query matches only requests with those parameter values, and the most specific key wins.
`"extends": "factory"` starts from another scenario and replaces the responses you list, and a
response of `{ "from": "empty" }` takes every response that scenario has for its path. Write
bodies in the shape the Go handler returns (for an API procedure such as
`GET /api/jidoka.v1.RunnerService/ListRunners`, its response as protobuf JSON: camelCase names and
RFC 3339 timestamps, and `{"code": "...", "message": "..."}` for a failure), and timestamps before `2026-06-01T12:00:00Z`: the
browser clock is held there (`now` in `e2e/fixtures.js`), so relative times never change. A
request with no fixture gets a 404 naming the missing key.

To show a new state, add the responses to a scenario, add a row to `screens` in
`e2e/screens.spec.js`, and run `npm run e2e:update`. A new route needs a row too.

`node e2e/server.js` serves the build with the `factory` fixtures on port 4173
(`E2E_SCENARIO=empty` picks another), to look at a scenario by hand.

### Update baselines

After a change that should move pixels, run `npm run e2e:update` (or `just e2e-update`). It
rewrites every baseline, copies the README screenshots into `docs/screenshots/readonly-ui/`, and
drops fixed entries from the sloplint baseline. It never adds a sloplint entry; waiving a new
failure is a hand edit a reviewer sees. Look at every changed PNG in the diff before you commit.
`docs/screenshots/readonly-ui/` is generated: do not edit it by hand.

### Read a failed diff

A failed screenshot leaves three images per test in `e2e/results/<test>/`: `-expected.png` (the
baseline), `-actual.png` (this run) and `-diff.png` (changed pixels in red). The HTML report puts
them side by side with a slider:

```sh
npx playwright show-report e2e/report
```

In CI, `Web UI checks` requires the layout checks and sloplint (`npm run e2e -- --no-screenshots`)
but only warns about screenshots: a changed screen adds a "Screenshots changed" warning to the
run and does not fail it. Both folders are uploaded as the `web-e2e-results` artifact when either
fails. Download it and open `report/index.html`. If the change is intended, update the baselines;
if not, the red pixels show where to look.

## Pull requests

Changes reach `main` only through a pull request, titled as a Conventional Commit
([Releasing](releasing.md#commit-titles)). Include tests for changed behavior, update
`ARCHITECTURE.md` when a boundary or contract changes, and say what you verified, including browser
checks for UI work.

Dependabot checks Go and npm dependencies each week and GitHub Actions each month. Read the upstream
release notes, and keep each manifest and lockfile in sync. Workflow actions use a full commit SHA
followed by a version comment, such as
`owner/action@0123456789abcdef0123456789abcdef01234567 # v1.2.3`. Never replace a pinned SHA with a
mutable tag.

## Project layout

See [Architecture](../ARCHITECTURE.md#packages).

The frontend source lives in `internal/controlplane/web/src`. Its production
bundle lives in `internal/controlplane/web/dist` because Go embeds those files at
compile time.
