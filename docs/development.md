# Development

Jidoka is one Go binary with an embedded React web app. You build it with `just`, and you regenerate
the code that comes from the API and the queries. Run `just check` before a pull request.
[Architecture](../ARCHITECTURE.md#packages) shows where the code lives.

## Set up a machine

1. Install Go, Node.js with npm, `just`, the GitHub CLI and Git, at the versions in
   [`.tool-versions`](../.tool-versions).
2. If you run the TLA+ [formal checks](#formal-checks), install Java 11 or newer.
3. If you change the web app, run `npx playwright install --with-deps chromium` once on Linux. On
   macOS and Windows, start Docker instead.

The [dev container](#use-the-dev-container) has all of the tools of step 1.

## Use the dev container

1. Open a clone of the repository, not a git worktree. A worktree's `.git` names a folder on the
   host that the container does not mount, so git fails inside it.
2. Start the container with VS Code's Dev Containers extension, GitHub Codespaces or the
   `devcontainer` CLI. With the CLI, these commands start it and run `just check` in it:

   ```sh
   npx @devcontainers/cli up --workspace-folder .
   npx @devcontainers/cli exec --workspace-folder . just check
   ```

   When the container starts for the first time, it runs `go mod download` and `npm ci`.
3. Run jobs from a runner on the host, where your agent logins are. The container has no agent CLIs.
4. Run `just e2e` on the host, as [Check the web app's screens](#check-the-web-apps-screens)
   describes. The container has no browsers for Playwright.

## Build Jidoka

1. Build the React application, embed it and compile Jidoka:

   ```sh
   just build
   ```

   `just build` writes the binary to `bin/jidoka`.

If you do not need the web app, build Go directly. This needs no Node.js:

```sh
go build ./cmd/jidoka
```

Such a binary serves a page that says how to build the web app. Everything else works.

## Run Jidoka locally

Never point experiments at live state.

1. Make a config directory beside the checkout:

   ```sh
   mkdir -p ../jidoka-dev && ./bin/jidoka init ../jidoka-dev
   ```

2. Set `github.handle` and `github.repositories` in `../jidoka-dev/config.yaml`. Use a repository
   that you control and a token for a bot account.
3. Start the control plane and a runner from that directory:

   ```sh
   just local
   ```

   The dev container forwards port 7331 for `just local`.

## Change the API

`api/jidoka/v1/*.proto` defines the public API ([ADR 0003](adr/0003-api-contract.md)).

1. Change the `.proto` file.
2. Give every new method an `option (jidoka.v1.access) = ...;` that names the access it requires. A
   Go test fails without one.
3. Regenerate the code:

   ```sh
   just generate
   ```

4. Fix each place where `npm run build` fails. If you rename a field, the build fails where the web
   app or a test reads it.
5. Commit the generated code with your change.

## Change a query

A module that moved to sqlc writes its queries in `internal/<module>/queries/`
([ADR 0005](adr/0005-typed-queries-with-sqlc.md)).

1. Put a query that reads the same on SQLite and PostgreSQL in `shared.sql`.
2. If a query must differ between the two engines, put one copy in `sqlite.sql`. Put the other in
   `postgres.sql`, under the same name.
3. If the query needs a new column or table, add a goose migration in
   `internal/database/migrations`.
4. Regenerate the code:

   ```sh
   just generate
   ```

5. Commit `internal/<module>/internal/sqlitedb` and `internal/<module>/internal/postgresdb`.

## Bump a tool

1. Change the tool's version in `.tool-versions`.
2. Run `python3 -m unittest scripts/test_toolchain.py`. It lists every other place that still pins
   the old version: `go.mod`, the Dockerfiles under `deploy/` and the dev container.
3. Change the version in each place that the test lists.

CI reads Go from `go.mod` and Node.js from `.tool-versions`. Dependabot bumps the base images. Its
pull request for a new Go or Node.js version fails the test until you bump `.tool-versions` and
`go.mod` on the same branch.

## Verify a change

1. Run the complete project check before you open a pull request:

   ```sh
   just check
   ```

   It runs most of what CI runs. [What `just check` does](#what-just-check-does) lists its parts.

To run a part of the checks, use one of these commands:

```sh
just test
python3 -m unittest discover -s deploy/kubernetes -p 'test_*.py'
(cd internal/controlplane/web && npm test)
(cd internal/controlplane/web && npm run e2e)
go test ./internal/runner
```

Only a build with `-tags webapp` embeds the web app, from `web/dist`. If you build Go with that tag
yourself, run the frontend build first, not at the same time.

- Never put runtime archives or authentication files in build contexts.
- For infrastructure changes, keep the tests with fake clients apart from proof on a live cluster.

## Check the web app's screens

`npm run e2e` (or `just e2e`) is the browser gate for the web app. It compares every screen with the
screenshot of `main`, checks the layout and runs sloplint. The [web gate](#web-gate) section
describes what it checks.

1. Download the baselines of `main`, if you want to compare screenshots:

   ```sh
   just e2e-baselines
   ```

   The command needs a GitHub CLI that is signed in. Without baselines, the gate still checks the
   layout and runs sloplint.
2. Run the gate:

   ```sh
   cd internal/controlplane/web && npm run e2e
   ```

   On macOS and Windows the gate runs itself in Docker, so Docker must run.
3. If a screenshot fails, open the report:

   ```sh
   npx playwright show-report e2e/report
   ```

   The report shows the baseline and this run side by side, with a slider.
4. If you did not mean the change, the red pixels show where to look. If you meant it, show the screen
   before and after in the pull request.

### Add a fixture

Fixtures live in `internal/controlplane/web/e2e/fixtures/`, one scenario in each file.
[Fixture scenarios](#fixture-scenarios) lists them and their format.

1. Add the responses for the new state to a scenario.
2. Add a row for the state to `screens` in `e2e/screens.spec.js`. A new route needs a row too.
3. Run `npm run e2e`.

To look at a scenario by hand, run `node e2e/server.js`. It serves the build with the `factory`
fixtures on port 4173. `E2E_SCENARIO=empty` picks another scenario.

### Update the pictures and the sloplint baseline

1. If you change a screen that the public site shows, run `npm run e2e:update` (or `just e2e-update`).
   It writes `site/src/assets/screenshots/`. Do not edit that folder by hand.
2. If a new sloplint failure must stay, edit `e2e/sloplint-baseline.json` by hand, so that a
   reviewer sees it. `npm run e2e:update` never adds a sloplint entry.
3. Look at every changed PNG in the diff before you commit.

`npm run e2e:update` also writes your own baselines to `e2e/screenshots/`. To see only what your next
edit moves, run it before that edit.

### Read a failed diff in CI

1. Download the `web-e2e-results` artifact of the failed run.
2. Open `report/index.html`.

## Run the formal checks

1. If the `java` on your `PATH` is older than Java 11, set `JAVA_HOME`.
2. Run the checks that your change touches with [`jidoka verify`](checks.md#formal-checks).
3. Stage each new file. `just verify-mutants` runs on a copy that holds only what git tracks.
4. Run `just verify-mutants [name...]`. Each check must fail on each of its mutants.

## Open a pull request

Changes reach `main` only through a pull request.

1. Title the pull request as a Conventional Commit ([Releasing](releasing.md#commit-titles)).
2. Include tests for the behavior that you changed.
3. If a boundary or a contract changes, update `ARCHITECTURE.md`.
4. Say in the description what you verified. For UI work, include the browser checks.

## Update a dependency

Dependabot looks for new versions each month, and for security fixes at once.

1. Read the upstream release notes.
2. Keep each manifest and its lockfile in sync.
3. Pin a workflow action to a full commit SHA and then a version comment, such as
   `owner/action@0123456789abcdef0123456789abcdef01234567 # v1.2.3`.

Never replace a pinned SHA with a mutable tag.

## Tests

Every Go package with tests is in one of three tiers.
[`scripts/test-tiers.txt`](../scripts/test-tiers.txt) lists the tier of each package.
`go test ./internal/archtest` fails when a package with tests is not in the list.

| Tier | Recipe | What its tests may do |
| --- | --- | --- |
| unit | `just test-unit` | Run pure Go: no database, no subprocess, no server. The whole tier runs in under 5 seconds once built. It leaves out the bounded search, which the formal checks run. |
| contract | `just test-contract` | Check code against what it depends on or promises: the stores on SQLite (and PostgreSQL with `TEST_POSTGRES_URL`), forges against their fakes, the API, runner conformance, the architecture rules. |
| e2e | `just test-e2e` | Run the whole system: the built `jidoka` binary, and the control plane with a real local runner. |

Put a new package in the cheapest tier that its tests fit. A test that needs a database, `git` or a
server makes its package a contract package. To test pure logic as a unit, move it out of such a
package. Each module's `AGENTS.md` lists the commands for its own packages.

### Test environment

| Variable | Use |
| --- | --- |
| `GORACE=atexit_sleep_ms=0` | `just` and CI set it. Without it, every race-built process sleeps a second before it exits, and the tests start their own binary as a fake `kubectl`, `docker` or sandbox many times. Set it when you run `go test -race` yourself. |
| `JIDOKA_TEST_PROCESSES` | Caps how many test processes of one package run at once on the machine. `1` turns the split off. |
| `GIT_CONFIG_GLOBAL=/dev/null` | Set it on a machine that signs commits, when you run the tests that create git commits. |
| `GOFLAGS` | `just` and CI set it for the race detector. See [the race detector and SQLite](#the-race-detector-and-sqlite). |
| `TEST_POSTGRES_URL` | Runs the store tests on PostgreSQL as well as SQLite. |
| `JIDOKA_TEST_ONLY_POSTGRES=1` | Skips each test that opens only a SQLite database. The PostgreSQL job of CI sets it, because the Linux tests run those tests. |
| `JIDOKA_LOAD=1` | Runs `TestLoad`, with PostgreSQL. See [service level objectives](slo.md). |

### The race detector and SQLite

`modernc.org/sqlite/lib` is the C code of SQLite, translated to Go. In a test that uses a database,
the race detector spends most of its time inside that package. So `just` and CI build the package
without the race detector, and build all `modernc.org` packages without the pointer checks that
`-race` turns on. The race detector still checks Jidoka's own code and every other library.

A race inside SQLite's own code does not fail a test. To look for one, run `go test -race` without
these flags.

### Fakes and shared suites

- New tests use fake `claude` and `gh` commands. `internal/fakegh` is the fake `gh`.
- `internal/fakeforgejo` is a fake Forgejo API server. A local Git remote can back its repositories.
- `internal/e2e` runs the real control plane and a real local runner, with the shipped pipelines.
- `internal/agentrunner/conformance_test.go` runs one suite on local, Docker and Kubernetes runners.
  On Kubernetes only `kubectl` is fake. The suite reads the real Job manifest and starts the real
  sandbox code.
- `TestProtocolConformance` runs the runner conformance suite,
  [`api/runner/conformance`](../api/runner/conformance), on the same three runners. The example
  runner's test runs it too ([runner protocol](runner-protocol.md#conformance)).
- `TestLoad` in `internal/e2e` puts a thousand runs on three API replicas and checks the
  [service level objectives](slo.md). It runs only with `JIDOKA_LOAD=1` and PostgreSQL, and CI runs
  it every day.

### What `just check` does

It runs these parts in order:

- It installs the locked frontend dependencies.
- It regenerates the code from the API contract and the SQL queries.
- It runs the frontend tests, type-checks the frontend and builds the web app.
- It tests the checks of the public site, then builds the site and checks it.
- It checks the format of the Go code, and prints the [writing](writing.md#the-check) warnings.
- It checks and vets the Go code, and runs staticcheck on it.
- It runs the Go tests, without the race detector.
- It builds all Go packages.

Go reuses the result of each package that did not change. So after a full run, a second `just check`
runs only the tests that your change reaches. A package with a failed test runs again each time.
`internal/archtest` always runs again, because Go cannot see that it reads the imports of a new file.

The Linux tests of CI run the same tests with the race detector. If you change code that starts
goroutines, run `just test` too.

### CI checks

A pull request runs only the checks that its files need, and a new push cancels the run before it.
[scripts/ci_changes.py](../scripts/ci_changes.py) decides:

| Check | Runs for a change of |
| --- | --- |
| `Linux checks`, `Linux tests` | Any code |
| `Image builds` | A Dockerfile of a deployment, or how the web app is built and embedded |
| `macOS checks` | `cmd/jidoka`, the runner, the sandbox, the updater or a file for macOS |
| `PostgreSQL 16 tests` | A package that the job tests, a store or SQL |
| `Web UI checks` | The web app or `docs/design-system/` |
| `Formal checks` | A file that a formal check covers |
| `Site checks` | `site/`, or a file that the [site](public-site.md) reads, such as a guide |
| `Docs checks` | Only docs or the site. It runs [scripts/docs-tests.txt](../scripts/docs-tests.txt). |

A change of `go.mod`, `.tool-versions` or the CI workflow runs them all. So does a pull request that
deletes or moves a file in `internal/` or `api/`, because a path rule can miss the new place. The
required check `check` fails unless each check that the change needs passed.

`Writing` warns about text that breaks the [writing rules](writing.md#the-check), in the files that
a pull request changes. It never blocks a merge.

A draft pull request skips `macOS checks`, because GitHub has few Macs and other pull requests wait for
them. When you mark the pull request as ready, a new run starts with all the checks that it needs.

For a pull request, `macOS checks` tests only the runner side: the packages that `ci_changes.py` lists.
A run with all the checks tests every package there. `PostgreSQL 16 tests` runs as two jobs side by
side: the packages, and the end-to-end suite.

All checks also run each day on `main` and before a release, but not after a merge. So a fault on
macOS or PostgreSQL can reach `main`, but not a release. Start the `CI` workflow by hand to run them
all on a branch.

A pull request reads the compiled Go code that the last run on `main` saved, and saves none itself
([.github/actions/go](../.github/actions/go/action.yml)). It never reuses the result of a test. Go
cannot see each file that a test reads through another program, such as `go list`.

In a stack, each pull request runs the checks for its own files, on top of the pull requests below
it. So you can merge the whole stack at once.

## Formal checks

Formal checks cover Jidoka's own core. Each check is a skill in `.jidoka/verify/<name>/SKILL.md`.
Its front matter names the code it covers, the commit it last described and the command that runs
it. Its body says what each property means in the terms of the code, and what breaks without it.

| Command | What it does |
| --- | --- |
| `jidoka verify` | Runs the checks that a change touches. It reports a check that passes as drifted until the change updates it. |
| `just verify-mutants [name...]` | Runs each check on a copy of the tracked files, then applies each patch in its `mutants/` folder in turn. It expects the check to fail with the text that the patch names. |
| `scripts/tlc.sh` | Runs a TLA+ spec. It downloads the pinned `tla2tools.jar` once into `~/.cache/jidoka` and checks its SHA-256. |

## How it works

### The dev container

[`.devcontainer/`](../.devcontainer) builds the toolchain in `.tool-versions` on Debian bookworm,
with Python 3, so `just build` and `just check` behave as they do in CI. It builds Git from source,
because the Git of bookworm is too old to run the hooks that the runner's tests set in config.

You work as `dev`, a user with your UID, so the files that you write to the checkout stay yours. The
Go module and build caches and the web app's `node_modules` live on volumes. A rebuilt container
does not download them again.

The container leaves out the agent CLIs and Playwright's browsers on purpose. The pinned Playwright
image renders the screenshot baselines, and a browser in the container would render fonts
differently.

### Generated code

The Go messages, the Connect handler interfaces and the TypeScript client in
`internal/controlplane/web/src/gen` come from the `.proto` files, and the repository commits them.
`just generate` runs `npm ci` in the web package, which supplies `buf` and `protoc-gen-es`. Then it
runs `scripts/generate.sh`, which lints the protos and runs `buf generate`. The Go plugins are
`tool` directives in `go.mod`, so you install nothing else.

The same script regenerates the typed queries. sqlc checks the queries against the goose migrations
in `internal/database/migrations`. The script runs sqlc, then `internal/tools/sqlcshare`.
`sqlcshare` makes the PostgreSQL package share its types with the SQLite one. It fails when the
queries of the two engines return different shapes.

CI runs the same script. It fails when `api/`, `src/gen/` or the generated query directories differ
from the committed files.

### The web app's types

The web app's source is TypeScript. `tsconfig.app.json` turns `strict` on and `allowJs` off, so
`tsc --noEmit` checks every source file under `src/`, and the generated client with them. It has no
Node types. App code that reaches for `process` or `Buffer` therefore fails the build, and does not
throw in the browser. Components take typed props, and data from the API has its generated message
type. `npm run build` runs `tsc --noEmit` before `vite build`.

The unit tests run on Vitest in the jsdom environment (`npm test`). They share `vite.config.ts` and
the `@/` alias with the app, and they are TypeScript too. `tsconfig.test.json` extends the app
config, adds the Node types and checks them. `tsconfig.json` only references the two, so editors
find the right one for each file. Only `e2e/`, the browser gate that runs as plain Node, stays
JavaScript.

`src/test-fixtures.ts` builds the messages of the tests from the generated types. If you rename a
field in a `.proto` file, the build fails in a test that sets it.

### The web app's data

The web app reads and writes the control plane through TanStack Query and Connect-Query
([ADR 0006](adr/0006-server-state-in-query-cache.md)). A screen reads with `useQuery` and writes
with `useWrite` from `src/query.tsx`. `useWrite` asks again for every read of the service that it
changed.

Job reads do not poll. `src/live.ts` follows the `WatchJobs` and `WatchJob` streams, and asks again
for the reads that a change makes stale ([ADR 0008](adr/0008-live-updates-over-connect-streams.md)).
Runners, automations, setup and a running eval poll with `refetchInterval`.

Tests render into a fresh cache and answer the calls with `mockApi`. When a test leaves a screen and
shows it again, the screen finds what it loaded.

### Splitting tests into processes

Some packages have tests that change the environment of the process, so they cannot call
`t.Parallel`. Such a package runs its tests in several processes of its test binary through
[`internal/splittest`](../internal/splittest/AGENTS.md).

`just test` runs every tier with the race detector, as the Linux tests of CI do. CI runs them on
macOS without the race detector. The bounded search of `jobs.Decide` is pure code on one goroutine,
so it skips itself under `-race`. It also skips itself under `-short`, which `just test-unit` sets.
The formal checks run it.

### How a formal check holds

A check in Go calls the real code, so a change that breaks a property fails it. A TLA+ model only
describes the code, so it lists where it departs from the code. A reviewer then knows what to
compare when its `sync_commit` moves. `scripts/tlc.sh` fails a spec whose coverage shows an action
that never ran.

Each check must fail on a broken version of what it checks. Every patch in its `mutants/` folder
breaks one property. The `Formal checks` CI job runs `just verify-mutants`.
`go test ./internal/archtest` checks that `jidoka verify` can read every check, and that every check
covers files that exist.

### Web gate

`npm run e2e` builds `dist/`, and serves it with fixtures that answer every `/api/*` call. Then it
checks three things:

- **Screenshots.** It opens every screen in Playwright at desktop (1440×900) and phone (390×844)
  sizes. It compares a full-page screenshot with the baseline in
  `internal/controlplane/web/e2e/screenshots/`, which Git ignores. The gate shoots a screen in dark
  until its redesign moves it onto the design tokens. Then the screen lists `themes` in
  `e2e/screens.spec.js`, and the gate shoots it in light too. The gate shoots the primitives gallery
  at `#/gallery` in both.
- **Layout.** It asserts layout promises on the rendered page (`e2e/layout.spec.js`). Examples are
  one heading for each page, five items in the phone navigation, the Jobs list beside its preview,
  and skeletons while loading.
- **Sloplint.** It runs Hallmark's `sloplint --scope app --render`, pinned to a commit in
  `package.json`, over `src/` and the served screens. A Floor failure fails the gate unless
  `e2e/sloplint-baseline.json` lists it.

The sloplint baseline holds the failures that the UI had when the gate arrived, so the baseline can
only shrink. If you fix a failure, the gate asks you to drop it. `npm run e2e:update` drops
fixed entries from it. It also writes the
[pictures of the site](public-site.md#update-the-pictures-of-the-site).

The screenshot baselines are not in Git. The daily CI run on `main` takes them, and keeps them for
30 days as the `web-screenshots` artifact. A pull request compares with the run of its base commit,
or with the newest run on `main`, so the baselines can be a day old. `npm run e2e:baselines` downloads the newest ones.

The baselines are Linux Chromium renders, because fonts render differently on each platform. On
macOS and Windows the gate runs itself in the pinned Playwright Docker image
(`mcr.microsoft.com/playwright:v<version>-noble`). On Linux the gate runs directly. The comparison
allows a colour distance of 0.01 for each pixel, a level or two. Arm and x86 renders of the same
page then match. A changed token still fails it.

A failed screenshot leaves three images for each test in `e2e/results/<test>/`:

| File | Shows |
| --- | --- |
| `-expected.png` | The baseline |
| `-actual.png` | This run |
| `-diff.png` | The changed pixels, in red |

In CI, `Web UI checks` requires the layout checks and sloplint (`npm run e2e -- --warn`).
It only warns about screenshots. A changed screen adds a "Screenshots changed" warning to the run,
and does not fail it. The log of the gate names each changed screen. If no run on `main` kept its baselines, CI compares nothing and says so. When
either check fails, CI uploads both folders as the `web-e2e-results` artifact.

### Fixture scenarios

| Scenario | What it is |
| --- | --- |
| `factory` | an admin on a working install: jobs in every state, runners, automations, settings |
| `viewer` | `factory`, seen by a viewer |
| `empty` | a new install with no jobs, runners, automations or repositories |
| `error` | `factory` with the data endpoints failing |
| `push-held` | `factory`, with a job whose push the push guard held |
| `pipelines-detail` | `factory`, with pipelines that use every kind of step and setting |
| `factory-outdated` | `factory`, with only the default pipeline and two factory files out of date |
| `linked-work` | `factory`, with a plan in a home repository at its gate and after it started linked jobs in other repositories |
| `signed-out` | nobody signed in |

A scenario maps `"<METHOD> <path>[?<query>]"` to `{ "status": 200, "body": ... }`. A key with a
query matches only requests with those parameter values, and the most specific key wins.
`"extends": "factory"` starts from another scenario and replaces the responses that you list. A
response of `{ "from": "empty" }` takes every response that scenario has for its path. A request
with no fixture gets a 404 that names the missing key.

Write bodies in the shape that the Go handler returns. For an API procedure such as
`GET /api/jidoka.v1.RunnerService/ListRunners`, that is its response as protobuf JSON. It has
camelCase names and RFC 3339 timestamps, and `{"code": "...", "message": "..."}` for a failure.

Write timestamps before `2026-06-01T12:00:00Z`. The gate holds the browser clock there (`now` in
`e2e/fixtures.js`), so relative times never change.

## Project layout

See [Architecture](../ARCHITECTURE.md#packages).

The frontend source lives in `internal/controlplane/web/src`. Its production bundle lives in
`internal/controlplane/web/dist`. With the build tag `webapp`, Go embeds those files at compile time,
and the build fails when they are missing. Without the tag, Go embeds
`internal/controlplane/web/placeholder`. `just build`, the release and the images use the tag, and CI
starts their binaries to check that they serve the web app.
