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

If a backend change does not touch the frontend, build Go directly. The repository tracks the
production assets, so this works:

```sh
go build ./...
```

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

## Change the public site

[`site/`](../site) holds the public site, which is static files
([ADR 0030](adr/0030-the-public-site-is-static-files.md)). Its [guide](../site/AGENTS.md) lists what
a page must keep.

1. Serve the site, and open the address that Astro prints:

   ```sh
   just site
   ```

2. Change a page in `site/src/`, or a guide in `docs/`. The browser shows the change.
3. Build the site and check it:

   ```sh
   just site-build
   ```

   The build fails on a broken link and on a broken rule for a static site. For a broken link in a
   guide, it names the file and the line.
4. Run sloplint over the built pages. It needs Chrome. Set `CHROME_PATH` if Chrome is not in its
   usual place:

   ```sh
   just site-sloplint
   ```

   [Public site](design-system.md#sloplint-on-the-site) in the design system says what fails.
5. Check the Lighthouse scores of the landing page. This also needs Chrome:

   ```sh
   just site-lighthouse
   ```

   Each score must be at least 95, and the first load must be under 500 KB.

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

If you run frontend builds and Go checks yourself, run the frontend build first, not at the same
time. Go embeds `web/dist`, so a build that replaces that directory can race file discovery.

- Never put runtime archives or authentication files in build contexts.
- For infrastructure changes, keep the tests with fake clients apart from proof on a live cluster.

## Check the web app's screens

`npm run e2e` (or `just e2e`) is the browser gate for the web app. It compares every screen with a
committed screenshot, checks the layout and runs sloplint. The [web gate](#web-gate) section
describes what it checks.

1. Run the gate:

   ```sh
   cd internal/controlplane/web && npm run e2e
   ```

   On macOS and Windows the gate runs itself in Docker, so Docker must run.
2. If a screenshot fails, open the report:

   ```sh
   npx playwright show-report e2e/report
   ```

   The report shows the baseline and this run side by side, with a slider.
3. If you meant the change, [update the baselines](#update-the-baselines). If you did not, the red
   pixels show where to look.

### Add a fixture

Fixtures live in `internal/controlplane/web/e2e/fixtures/`, one scenario in each file.
[Fixture scenarios](#fixture-scenarios) lists them and their format.

1. Add the responses for the new state to a scenario.
2. Add a row for the state to `screens` in `e2e/screens.spec.js`. A new route needs a row too.
3. Run `npm run e2e:update`.

To look at a scenario by hand, run `node e2e/server.js`. It serves the build with the `factory`
fixtures on port 4173. `E2E_SCENARIO=empty` picks another scenario.

### Update the baselines

1. After a change that is meant to move pixels, run `npm run e2e:update` (or `just e2e-update`).
2. If a new sloplint failure must stay, edit `e2e/sloplint-baseline.json` by hand, so that a
   reviewer sees it. `npm run e2e:update` never adds a sloplint entry.
3. Look at every changed PNG in the diff before you commit.

Do not edit `docs/screenshots/readonly-ui/` or `site/src/assets/screenshots/` by hand.
`npm run e2e:update` writes both.

### Update the pictures of the site

The public site shows parts of the web app at a device scale of 2, in light and dark. The pictures
are in `site/src/assets/screenshots/`.

1. To add a picture or change a crop, edit `sitePictures` in `e2e/screens.spec.js`.
2. Run `npm run e2e:update` (or `just e2e-update`). It writes the pictures with the baselines.
3. Look at each picture at 640 pixels wide. If you cannot read its text, crop it to a smaller part.

CI takes the pictures too, but it does not compare them with the committed files. The baselines
already find a changed screen.

### Record the video of the site

The landing page has a video of one job, in light and dark. It shows the real web app with sample
data, and its clock runs fast so that the waits are short. The files are in `site/src/assets/video/`.

1. Install `ffmpeg` with `libx264`. If it is not on your `PATH`, set `FFMPEG` to its path.
2. In `internal/controlplane/web`, run `npm ci`, then `npx playwright install chromium`.
3. To change what happens to the job, edit `e2e/video/story.js`. To change the order or the length of
   the scenes, edit `play` in `e2e/video/record.js`.
4. To change a caption, edit `site/src/assets/video/captions.json`. The page shows the same text.
5. Run `npm run e2e:video`. It writes both videos and their poster pictures.
6. Watch both videos to the end. Each must be 30 seconds or less, and under 5 MB.

CI does not record the video. Record it again after a change to the Jobs page or the job page that a
visitor would see.

### Read a failed diff in CI

1. Download the `web-e2e-results` artifact of the failed run.
2. Open `report/index.html`.

## Run the formal checks

1. If the `java` on your `PATH` is older than Java 11, set `JAVA_HOME`.
2. Run the checks that your change touches with [`jidoka verify`](merging.md#formal-checks).
3. Stage each new file. `just verify-mutants` runs on a copy that holds only what git tracks.
4. Run `just verify-mutants [name...]`. Each check must fail on each of its mutants.

## Open a pull request

Changes reach `main` only through a pull request.

1. Title the pull request as a Conventional Commit ([Releasing](releasing.md#commit-titles)).
2. Include tests for the behavior that you changed.
3. If a boundary or a contract changes, update `ARCHITECTURE.md`.
4. Say in the description what you verified. For UI work, include the browser checks.

## Update a dependency

Dependabot checks Go and npm dependencies each week and GitHub Actions each month.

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
| unit | `just test-unit` | Run pure Go: no database, no subprocess, no server. The whole tier runs in under 5 seconds once built. |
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
| `TEST_POSTGRES_URL` | Runs the store tests on PostgreSQL as well as SQLite. |
| `JIDOKA_LOAD=1` | Runs `TestLoad`, with PostgreSQL. See [service level objectives](slo.md). |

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
- It runs the frontend tests, type-checks the frontend and rebuilds the embedded assets.
- It tests the checks of the public site, then builds the site and checks it.
- It checks and vets the Go code, and runs staticcheck on it.
- It runs the Go tests with the race detector.
- It builds all Go packages.

### CI checks

CI requires these checks on the current revision of the pull request: `check`, `Linux checks`,
`Linux tests`, `macOS checks`, `PostgreSQL 16 tests`, `Web UI checks` and `Formal checks`.

Some pull requests change only docs or the public site. The favicon of the site is an exception,
because a test of the web app reads it. Docs are the root Markdown files, `docs/` except
`docs/design-system/`, and module guides. Such a pull request skips those checks and runs
`Docs checks`. `Docs checks` runs the packages in [scripts/docs-tests.txt](../scripts/docs-tests.txt),
whose tests read the docs.

`Site checks` builds the [public site](#change-the-public-site) and checks it. It then runs sloplint
over the pages, and Lighthouse over the landing page. It runs when a pull request changes `site/`, a
guide or another file that the site reads, such as `docs/design-system/tokens.css`.

[scripts/ci_changes.py](../scripts/ci_changes.py) decides which checks a pull request needs. `check`
fails unless those checks passed.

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
so it skips itself under `-race`. `just test-unit` and the formal checks run it.

### How a formal check holds

A check in Go calls the real code, so a change that breaks a property fails it. A TLA+ model only
describes the code, so it lists where it departs from the code. A reviewer then knows what to
compare when its `sync_commit` moves. `scripts/tlc.sh` fails a spec whose coverage shows an action
that never ran.

Each check must fail on a broken version of what it checks. Every patch in its `mutants/` folder
breaks one property. The `Formal checks` CI job runs `just verify-mutants` for every check.
`go test ./internal/archtest` checks that `jidoka verify` can read every check, and that every check
covers files that exist.

### Web gate

`npm run e2e` builds `dist/`, and serves it with fixtures that answer every `/api/*` call. Then it
checks three things:

- **Screenshots.** It opens every screen in Playwright at desktop (1440×900) and phone (390×844)
  sizes. It compares a full-page screenshot with the committed baseline in
  `internal/controlplane/web/e2e/screenshots/`. The gate shoots a screen in dark until its redesign
  moves it onto the design tokens. Then the screen lists `themes` in `e2e/screens.spec.js`, and the
  gate shoots it in light too. The gate shoots the primitives gallery at `#/gallery` in both.
- **Layout.** It asserts layout promises on the rendered page (`e2e/layout.spec.js`). Examples are
  one heading for each page, five items in the phone navigation, the Jobs list beside its preview,
  and skeletons while loading.
- **Sloplint.** It runs Hallmark's `sloplint --scope app --render`, pinned to a commit in
  `package.json`, over `src/` and the served screens. A Floor failure fails the gate unless
  `e2e/sloplint-baseline.json` lists it.

The sloplint baseline holds the failures that the UI had when the gate arrived, so the baseline can
only shrink. If you fix a failure, the gate asks you to drop it. `npm run e2e:update` rewrites every
screenshot baseline and copies the README screenshots into `docs/screenshots/readonly-ui/`. It writes
the [pictures of the site](#update-the-pictures-of-the-site), and drops fixed entries from the
sloplint baseline.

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

In CI, `Web UI checks` requires the layout checks and sloplint (`npm run e2e -- --no-screenshots`).
It only warns about screenshots. A changed screen adds a "Screenshots changed" warning to the run,
and does not fail it. When either check fails, CI uploads both folders as the `web-e2e-results`
artifact.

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
`internal/controlplane/web/dist`, because Go embeds those files at compile time.
