# Web app

Read this page before you change `web/`. The web app is React and TypeScript, and Jidoka's binary
serves it. [The design system](../design-system.md) has the rules for how a screen looks and what it
says. This page has the rules for its code and its checks.

## Where code goes

The root of `web/src` has only the entry, the routes and the styles. Put a test beside the code that it
tests.

| Folder | What it holds |
| --- | --- |
| `features/<name>/` | One screen, or a few that belong together, with its state and its tests |
| `components/` | The parts that more than one feature shows. `components/ui/` has the primitives, which know nothing of Jidoka. |
| `shared/` | What at least two features need and that draws nothing, such as the states of a job, a budget or the words for a wait. It has one file for each subject, and makes no request. |
| `api/` | The client, the query cache, the live updates and the reads and writes that more than one feature makes |
| `shell/` | The frame around each screen, with the command palette, and the tests of the whole app |
| `testing/` | What the tests share |
| `gen/` | The generated client |

A feature never imports another feature. Code that two features need moves to `components/`, `shared/` or
`api/`. A file stays in `shared/` only while two features, or `components/` or `shell/`, use it. What one
feature uses belongs in that feature.

`shared/` imports only `shared/` and `gen/`, `api/` can also import `shared/`, and `components/` can
import both. A primitive in `components/ui/` imports only other primitives and the helpers that know
nothing of Jidoka. Only `main.tsx` puts the features together. `imports.test.ts` in `testing/` checks all
of this.

## Rules

- **Read and write through the query cache.** Read with `useQuery`, and write with `useWrite` from
  `src/api/query.tsx`. Never call a Connect client in an effect
  ([ADR 0006](../adr/0006-server-state-in-query-cache.md)). `useWrite` asks again for every read of the
  service that it changed.
- **Open a stream only in `src/api/live.ts`.** `WatchJobs` and `WatchJob` say which reads of jobs went
  stale ([ADR 0008](../adr/0008-live-updates-over-connect-streams.md)). So job screens do not poll. If
  a change of a job makes another read stale, add that read there.
- **Poll only what no stream announces.** Runners, automations, setup and a running eval poll with
  `refetchInterval`. A queued job also polls, because the reason that it waits depends on the runners.
- **Never edit `src/gen/`.** Change the `.proto` file and run `just generate`
  ([Set up and contribute](setup.md#change-the-api)).
- **Never decide access in the browser only.** The app hides what a person cannot do, and the control
  plane refuses it. [Security in the code](security.md#who-can-read-and-write) has the rules.
- **Load each page from a file of its own.** Name a new page with `lazyPage` in `src/main.tsx`. A deploy
  removes the files of the version before it. So the app also loads the other pages, one after the
  other, when the first page has its data and the browser is idle. A tab from before the deploy then
  still works. If a page did not load, `PageBoundary` says so and offers a reload.
- **Take each value from a token.** `src/design-tokens.test.ts` fails on a colour literal, a raw length
  or an inline style. It also measures the contrast of each colour pair.
- **Commit sources only.** Git ignores `web/dist`.

## Text that two sides share

The compiler cannot see these pairs. Change both sides together:

| The Go side | The web side |
| --- | --- |
| The lines of the step log that `internal/harness` writes: the start line, `ActionPrefix`, `failed`, `RepeatLine` and the summary | `features/job/transcript-entries.ts` and `shared/step-log.ts`, which the Transcript tab uses to parse them |
| The names of the harnesses in `internal/step/contract/harness.go` | The logos in `components/harness-mark.tsx`. Without one, the harness shows a generic icon. `ListRunners` gives everything else about a harness. |
| The `Name()` of a tracker, which is the source of its jobs | `sourceLabels` in `shared/jobs.ts` and the icon in `components/source-mark.tsx`. Without them, the tracker shows a generic icon. |

## Types

`tsconfig.app.json` turns `strict` on and `allowJs` off, so `tsc --noEmit` checks every file under
`src/`, the generated client included. It has no Node types. App code that uses `process` or `Buffer`
therefore fails the build, and does not throw in the browser. Components take typed props, and data
from the API has its generated message type. `npm run build` runs `tsc --noEmit` before `vite build`.

`tsconfig.test.json` extends the app config with the Node types, and checks the tests.
`tsconfig.json` only references the two, so an editor finds the right one for each file. Only `e2e/`,
which runs as plain Node, stays JavaScript.

## Unit tests

`npm test` runs the unit tests on Vitest, in the jsdom environment. They share `vite.config.ts` and
the `@/` alias with the app.

- `src/testing/fixtures.ts` builds messages from the generated types. If you rename a field in a `.proto`
  file, the build fails in each test that sets it.
- A test renders into a fresh cache and answers the calls with `mockApi`. When it leaves a screen and
  shows it again, the screen finds what it loaded.

## Check the screens

`npm run e2e`, or `just e2e`, is the browser gate. It compares each screen with the screenshot of
`main`, checks the layout and runs sloplint.

1. Download the baselines of `main`, if you want to compare screenshots:

   ```sh
   just e2e-baselines
   ```

   The command needs a GitHub CLI that is signed in. Without baselines, the gate still checks the
   layout and runs sloplint.
2. On macOS or Windows, start Docker. The gate runs itself in it.
3. Run the gate:

   ```sh
   cd web && npm run e2e
   ```

4. If a screenshot fails, open the report:

   ```sh
   npx playwright show-report e2e/report
   ```

   It shows the baseline and this run side by side, with a slider.
5. If you did not mean the change, look at the red pixels to find it. If you meant it, show the screen
   before and after in the pull request.

### Add a fixture

1. Add the responses for the new state to a [scenario](#fixture-scenarios) in `e2e/fixtures/`.
2. Add a row for the state to `screens` in `e2e/screens.spec.js`. A new route needs a row too.
3. Run `npm run e2e`.

To look at a scenario by hand, run `node e2e/server.js`. It serves the build with the `factory`
fixtures on port 4173. `E2E_SCENARIO=empty` picks another scenario.

### Update the README picture and the sloplint baseline

1. If you change the Jobs page, run `npm run e2e:update` (or `just e2e-update`). It writes
   `jobs-light.png` and `jobs-dark.png` in `.github/assets/`, which `README.md` shows. Do not edit them by
   hand.
2. If a new sloplint failure must stay, edit `e2e/sloplint-baseline.json` by hand, so that a reviewer
   sees it. `npm run e2e:update` never adds a sloplint entry.
3. Look at every changed PNG in the diff before you commit.

`npm run e2e:update` also writes your own baselines to `e2e/screenshots/`. To see only what your next
edit moves, run it before that edit.

### Read a failed diff in CI

1. Download the `web-e2e-results` artifact of the failed run.
2. Open `report/index.html`.

## Web gate

The gate builds `dist/`, and serves it with fixtures that answer every `/api/*` call. Then it checks
three things:

- **Screenshots.** It opens every screen in Playwright at desktop (1440×900) and phone (390×844) sizes.
  It compares a full-page screenshot with the baseline in `e2e/screenshots/`, which Git ignores. The
  gate shoots a screen in dark, and also in light if `themes` in `e2e/screens.spec.js` lists it. It
  shoots the gallery of primitives, at `#/gallery`, in both.
- **Layout.** It asserts promises about the rendered page (`e2e/layout.spec.js`). Examples are one
  heading for each page, five items in the phone navigation, and skeletons while a page loads.
- **Sloplint.** It runs Hallmark's `sloplint --scope app --render` over `src/` and the served screens.
  `package.json` pins it to a commit. A Floor failure fails the gate unless
  `e2e/sloplint-baseline.json` lists it.

The sloplint baseline can only shrink. If you fix a failure, the gate asks you to drop its entry, and
`npm run e2e:update` drops it.

### Where the baselines come from

The daily CI run on `main` takes the screenshots, and keeps them for 30 days as the `web-screenshots`
artifact. A pull request compares with the run of its base commit, or with the newest run on `main`.
So the baselines can be a day old.

The baselines are Linux Chromium renders, because fonts render differently on each platform. On macOS
and Windows the gate therefore runs in the pinned Playwright Docker image. The comparison allows a
colour distance of 0.01 for each pixel, so that Arm and x86 renders of the same page match. A changed
token still fails it.

A failed screenshot leaves three images in `e2e/results/<test>/`:

| File | Shows |
| --- | --- |
| `-expected.png` | The baseline |
| `-actual.png` | This run |
| `-diff.png` | The changed pixels, in red |

### In CI

`Web UI checks` requires the layout checks and sloplint, and only warns about screenshots
(`npm run e2e -- --warn`). A changed screen adds a "Screenshots changed" warning to the run, and the log
names the screen. If no run on `main` kept its baselines, CI compares nothing and says so. When a check
fails, CI uploads the report and the images as the `web-e2e-results` artifact.

## Fixture scenarios

`e2e/fixtures/` has one scenario in each file. These are the main ones:

| Scenario | What it is |
| --- | --- |
| `factory` | An admin on a working install: jobs in every state, runners, automations, settings |
| `viewer` | `factory`, seen by a viewer |
| `empty` | A new install with no jobs, runners, automations or repositories |
| `error` | `factory` with the data endpoints failing |
| `push-held` | `factory`, with a job whose push the push guard held |
| `pipelines-detail` | `factory`, with pipelines that use every kind of step and setting |
| `factory-outdated` | `factory`, with only the default pipeline and two factory files out of date |
| `linked-work` | `factory`, with a plan in a home repository at its gate, and after it started linked jobs in other repositories |
| `signed-out` | Nobody signed in |

- A scenario maps `"<METHOD> <path>[?<query>]"` to `{ "status": 200, "body": ... }`. A key with a query
  matches only requests with those values, and the most specific key wins.
- `"extends": "factory"` starts from another scenario, and replaces the responses that you list.
- `{ "from": "empty" }` takes every response that the other scenario has for that path.
- A request with no fixture gets a 404 that names the missing key.

Write a body in the shape that the Go handler returns. For a procedure such as
`GET /api/jidoka.v1.RunnerService/ListRunners`, that is its response as protobuf JSON. It has camelCase
names and RFC 3339 timestamps. A failure is `{"code": "...", "message": "..."}`.

Write timestamps before `2026-06-01T12:00:00Z`. The gate holds the browser clock there (`now` in
`e2e/fixtures.js`), so relative times never change.

## How the binary gets the web app

With the build tag `webapp`, Go embeds `web/dist` at compile time, and the build fails when it is
missing. Without the tag, Go embeds `web/placeholder`, so Go code builds and passes its tests without
Node.js.

- Each command that builds a binary for people must have the tag. `just build`, the release and the
  images have it.
- `scripts/test_check_web_app.py` reads those commands. A command for something else goes in its
  `not_for_people` set.
- If you build with the tag yourself, run the frontend build first, not at the same time.
- CI starts the binaries to check that they serve the web app, and `scripts/verify-release.sh` refuses
  a release archive that does not.
