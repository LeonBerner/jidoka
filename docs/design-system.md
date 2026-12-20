# Jidoka design system

Every frontend change in `internal/controlplane/web` builds against this page. The values live in
[`design-system/tokens.css`](design-system/tokens.css). The one-page mock in
[`design-system/index.html`](design-system/index.html) shows them in light and dark. Open it in a browser.
`internal/controlplane/web/src/design-tokens.test.ts` holds every colour pair below to WCAG AA. If you change a
value, that test tells you whether it still passes.

## The idea

Jidoka is the Toyota rule that a machine stops itself when something goes wrong, and a person comes to look. The
andon is the lamp that tells the floor which line has stopped.

So in Jidoka **only state is coloured**. Surfaces, text, borders, buttons, links and the current nav item are ink on
a light ground, or light ink on a dark one. A colour on screen always means a job or step is in a state, so a failed
job is the first thing you see. The layout is dense: an operator scans forty jobs and does not read a page.

The look is called Ledger: white panels on a light ground, hairlines instead of fills, ink buttons, one quiet sans,
and a small square lamp for each of a job's steps. Light is the reference theme, and dark is drawn with the same care.

Three rules follow from that:

1. A hue never decorates. No coloured brand mark, no accent links, no coloured "Admin" or "Default" badge.
2. A state is never colour alone. Each badge is an icon and a word, and the icon differs per state. A step lamp,
   which is colour alone, always carries its state's word for a screen reader.
3. Nothing animates except a running job.

## Colour

### Andon status palette

One token family per state, named by meaning. Each state has three tokens:

- **Solid** `--status-<state>`: icons standing alone on a surface, step lamps, progress bars, chart marks. At least
  3:1 on every ground.
- **Tint** `--status-<state>-tint`: the badge ground. It is the solid at 9 to 22% alpha, so a badge sits on any
  surface, a hovered row included, and takes that surface's tone.
- **Text** `--status-<state>-fg`: the badge word and icon, and status text on any surface. At least 4.5:1 on its tint
  over every ground, and on every ground.

Solid is never under text, and text is never set in the solid colour.

| State | Means | Icon (lucide) | Light solid / tint / text | Dark solid / tint / text |
| --- | --- | --- | --- | --- |
| `stopped` | Failed. The line waits for someone to look. | `octagon-x` | `oklch(0.56 0.19 27)` / `oklch(0.56 0.19 27 / 0.09)` / `oklch(0.48 0.16 27)` | `oklch(0.64 0.19 27)` / `oklch(0.64 0.19 27 / 0.16)` / `oklch(0.8 0.11 27)` |
| `attention` | Waiting on a person: a gate, an approval, a review. | `hand` | `oklch(0.62 0.14 60)` / `oklch(0.8 0.15 85 / 0.22)` / `oklch(0.46 0.1 62)` | `oklch(0.82 0.16 85)` / `oklch(0.82 0.16 85 / 0.14)` / `oklch(0.87 0.13 88)` |
| `running` | A runner holds the job, or it waits for CI. | `loader-circle`, spinning | `oklch(0.58 0.13 240)` / `oklch(0.58 0.13 240 / 0.09)` / `oklch(0.47 0.12 245)` | `oklch(0.7 0.13 235)` / `oklch(0.7 0.13 235 / 0.16)` / `oklch(0.82 0.09 235)` |
| `queued` | Accepted, no runner yet. A step's lamp stays dark. | `clock-3` | `oklch(0.6 0.01 265)` / `oklch(0.6 0.01 265 / 0.1)` / `oklch(0.45 0.015 265)` | `oklch(0.62 0.012 265)` / `oklch(0.62 0.012 265 / 0.16)` / `oklch(0.8 0.012 265)` |
| `done` | Finished. A merged pull request is done too. | `check`; `git-merge` when merged | `oklch(0.58 0.15 150)` / `oklch(0.58 0.15 150 / 0.1)` / `oklch(0.43 0.11 150)` | `oklch(0.7 0.15 150)` / `oklch(0.7 0.15 150 / 0.14)` / `oklch(0.82 0.12 150)` |
| `cancelled` | Stopped on purpose. Nothing to fix. | `ban` | `oklch(0.6 0.006 265)` / `oklch(0.6 0.006 265 / 0.1)` / `oklch(0.48 0.01 265)` | `oklch(0.56 0.01 265)` / `oklch(0.56 0.01 265 / 0.16)` / `oklch(0.72 0.01 265)` |

`queued` and `cancelled` are both grey on purpose: neither needs anyone. Their icon and word tell them apart.

How the UI states in `jobs.js` (`jobState`) and elsewhere map onto the palette (`job/states.js` holds the job and step rows as `jobAndon` and `stepAndon`):

| UI value | Token | Label |
| --- | --- | --- |
| `failed` | `stopped` | Failed |
| `needs_you` | `attention` | Needs you |
| `waiting` (approval gate) | `attention` | Needs approval (Jobs; Job detail still says "Waiting") |
| `running` | `running` | Running |
| `waiting_for_ci` | `running` | Waiting for CI |
| `queued` | `queued` | Queued |
| `done` | `done` | Done, or Merged with `git-merge` when the PR merged |
| `cancelled` | `cancelled` | Cancelled |
| Step `failed`, `timed_out`, `denied` | `stopped` | the step's word (`job/states.js` `stepStatusText`) |
| Step `waiting`, `held` (at a gate) | `attention` | Waiting, Held |
| Step `running` | `running` | the elapsed time |
| Step `pending` | `queued` | Pending; its lamp is dark |
| Step `succeeded`, `approved` | `done` | the duration, Approved |
| Step `skipped`, `cancelled` | `cancelled` | Skipped, Resumed, Cancelled |
| Runner busy / online / not responding | `running` / `done` / `stopped` | Busy (holds a job) / Online / Not responding |
| PR open / merged / closed unmerged | neutral / `done` / `cancelled` | Open / Merged / Closed |
| Merge-gate risk low, medium / high | neutral / `attention` | Low risk, Medium risk / High risk |

Anything that is not a state (a role, "Default", "Overridden", "You", "Required", a pipeline name) is a **neutral
badge**: `--color-background-hover` ground, `--color-text-secondary` text. Never a status hue.

### Surfaces, ink and hairlines

Neutrals sit at hue 265, a blue-grey that reads as ink rather than steel. Light is the reference theme and applies
under `:root` and `[data-theme="light"]`. Dark applies under `[data-theme="dark"]`. The app follows
`prefers-color-scheme`, and there is no picker.

| Token | Use | Light | Dark |
| --- | --- | --- | --- |
| `--color-background-sunken` | step logs, code wells, the sidebar and the top strip | `oklch(0.962 0.005 265)` | `oklch(0.15 0.008 265)` |
| `--color-background-body` | the ground of a screen without the shell, such as sign-in, and of a key | `oklch(0.975 0.004 265)` | `oklch(0.175 0.009 265)` |
| `--color-background-surface` | tables, panels, cards | `oklch(1 0 0)` | `oklch(0.205 0.01 265)` |
| `--color-background-overlay` | menus, popovers, dialogs | `oklch(1 0 0)` | `oklch(0.235 0.011 265)` |
| `--color-background-hover` | a row or item under the pointer, the current nav item, neutral badges (translucent) | `oklch(0.25 0.025 265 / 0.045)` | `oklch(0.95 0.006 265 / 0.055)` |
| `--color-border-subtle` | the hairline: dividers, table rules, panel edges (translucent) | `oklch(0.25 0.025 265 / 0.09)` | `oklch(0.95 0.006 265 / 0.09)` |
| `--color-border-strong` | scrollbars, separators that must show, a dark step lamp (translucent) | `oklch(0.25 0.025 265 / 0.16)` | `oklch(0.95 0.006 265 / 0.16)` |
| `--color-border-control` | inputs, checkboxes, secondary buttons (opaque, 3:1) | `oklch(0.6 0.02 265)` | `oklch(0.56 0.014 265)` |
| `--color-text-primary` | body text, titles | `oklch(0.25 0.025 265)` | `oklch(0.95 0.006 265)` |
| `--color-text-secondary` | meta, table heads, labels | `oklch(0.46 0.02 265)` | `oklch(0.76 0.012 265)` |
| `--color-text-tertiary` | timestamps, disabled text, placeholders | `oklch(0.52 0.018 265)` | `oklch(0.66 0.014 265)` |
| `--color-accent` | the primary button: the ink itself | `oklch(0.25 0.025 265)` | `oklch(0.95 0.006 265)` |
| `--color-accent-hover` | its hover | `oklch(0.33 0.03 265)` | `oklch(0.86 0.01 265)` |
| `--color-on-accent` | text on the primary button: the ground | `oklch(0.975 0.004 265)` | `oklch(0.175 0.009 265)` |
| `--focus-outline-color` | the focus ring, 2px solid, 2px offset | `oklch(0.25 0.025 265)` | `oklch(0.95 0.006 265)` |

The four surfaces are opaque: sunken, body, surface and overlay. Hover and the two hairlines are the text colour at
low alpha (hover 4.5% in light and 5.5% in dark, `subtle` 9%, `strong` 16%), so a hovered row, a divider or a neutral
badge reads the same on any surface. The control border stays opaque, because an input's edge must reach 3:1 on its
own.

The accent is ink, not a hue. A primary button is the text colour with the ground colour on it, in both themes.

**Elevation.** In light, the page is the ground and panels are white, with a hairline and `--shadow-low`: two soft
layers of ink at 4% (`0 1px 1px`, `0 2px 6px`). Overlays add `--shadow-med` (`0 18px 44px`, ink at 16%). In dark, each
step up is lighter, and `--shadow-low` is a top-lit edge (`inset 0 1px 0`, white at 4%). Overlays add `--shadow-med`
(`0 16px 40px`, black at 45%). Never a card inside a card: a panel inside a panel becomes a section of it with a
divider.

**Contrast.** `design-tokens.test.ts` lays each translucent colour over what it sits on in gamma-encoded sRGB, the way
a browser blends it, and then measures. A ground is one of the four surfaces, or the hover colour over one of them.
Every text token is at least 4.5:1 on every ground. Every status text is at least 4.5:1 on every ground and on its tint
over every ground. Focus, the control border, the accent and each status solid are at least 3:1 on every ground.

## Type

| Role | Face | Why |
| --- | --- | --- |
| UI | **Geist** (400, 500; 600 for rare emphasis) | A quiet grotesque drawn for interfaces: open shapes at 12 to 14px, true tabular figures, and one variable file for every weight. It replaces IBM Plex Sans, whose machined feel suited the old steel look but not Ledger's lighter page. It is still not Inter, which Hallmark bans as a default because every generated app ships it. OFL, on Fontsource (`@fontsource-variable/geist`). |
| Mono | **Geist Mono** (400, 500) | Logs, job IDs, SHAs, PR numbers, durations, step names, model IDs, inline code, step lamp labels. It was drawn with Geist, so the two sit on one baseline at one size without nudging (`@fontsource-variable/geist-mono`). |

Tokens follow Tailwind v4's namespace, which the app's `@theme` block already uses: `--font-sans`, `--font-mono`,
`--text-<step>` and `--text-<step>--line-height`. Weights are `--weight-normal` (400), `--weight-medium` (500) and
`--weight-semibold` (600). They are not named `--font-weight-*`, because sloplint counts every `--font-*` token as
a family and fails the build at five. Use Tailwind's `font-medium` and `font-semibold` utilities, or `var(--weight-*)`.

Five sizes, against a 16px root:

| Token | Size / line height | Use |
| --- | --- | --- |
| `--text-xs` | 12 / 16 | table heads, badges, meta, timestamps, step lamp labels |
| `--text-sm` | 13 / 20 | table cells, logs, secondary text |
| `--text-base` | 14 / 20 | body, controls, nav |
| `--text-md` | 16 / 24 | section heads (`h2`), dialog titles |
| `--text-lg` | 24 / 32 | page titles (`h1`), the job title on Job detail, a figure's number |

Headings are 500, one colour (`--color-text-primary`), sentence case, `text-wrap: balance`. Size carries the
hierarchy, not weight. Body is 400; emphasis in a row (the job title) is 500. 600 is for rare emphasis only: the
wordmark, a banner's title, a `strong` inside a sentence. Numbers that line up (durations, counts, costs, times) use
`font-variant-numeric: tabular-nums`. No letter-spacing on text under 16px, and no uppercase transforms.

## Space, shape and density

**Spacing** is a 4px grid: `--spacing-1` 4px, `-2` 8px, `-3` 12px, `-4` 16px, `-5` 20px, `-6` 24px, `-8` 32px,
`-10` 40px, `-12` 48px. Nothing between steps: no 7px, 9px or 13px.

- Page padding: `--spacing-6` top, `--spacing-8` sides on desktop, `--spacing-4` under 48rem.
- Between blocks on a page: `--spacing-6`. Inside a panel: `--spacing-4` padding, `--spacing-3` between rows of fields.
- Table cells: `--spacing-3` horizontal, no vertical padding (the row height sets it).

**Radius** is soft on controls, softer on panels, and square on the small marks:

| Token | Value | Use |
| --- | --- | --- |
| `--radius-none` | 0 | table rows, anything flush inside a container |
| `--radius-inner` | 2px | badges, `kbd`, inline code, the step lamp |
| `--radius-element` | 6px | buttons, inputs, menu items, pipeline nodes |
| `--radius-container` | 12px | panels, tables, dialogs, popovers |

No pill radius. A status badge is a 2px tag, not a capsule.

**Density** is the design. Heights are fixed so rows line up:

| Token | Height | Use |
| --- | --- | --- |
| `--size-row-compact` | 28px | step rows and log lines inside a job |
| `--size-row-default` | 44px | job rows, settings rows |
| `--size-row-touch` | 48px | any list under 48rem wide |
| `--size-element-sm` | 28px | buttons and inputs inside a row or toolbar |
| `--size-element-md` | 32px | the default button and input |
| `--size-element-lg` | 36px | the one primary action on a form page |
| `--size-hit-target` | 44px | the minimum touch target; extend with padding or a pseudo-element, not a bigger box |

Table heads are 32px. Under 40rem, a job row keeps only state, title and updated; the rest moves to Job detail.
Tables beat cards: a list of things with the same fields is a table.

### Width

Lists, tables and logs run the full width of the page, so a long job title or log line has room. A page read top to
bottom is capped at `--size-page` (1280px) and centred, never pinned to one side: its root is
`mx-auto w-full max-w-(--size-page)`. Today that is Home, Insights, Pipelines, Agents, Evals and
Settings. Jobs, Runners, Automations and a job's page hold lists, tables and logs, so they keep the full width. Inside
either, a form keeps `--size-form` and prose keeps `--size-prose`. `e2e/layout.spec.js` holds the rule at 1920px.

## Step lamp

The step lamp is Ledger's one signature detail. `StepLamp` in `components/ui/step-lamp.tsx` is an 8px square with
2px corners (`--radius-inner`):

- **Lit** in the solid of the step's state (`--status-<state>`).
- **Dark** while the step is `queued`, planned but not yet run: no fill, a hairline outline in `--color-border-strong`.
- **Labelled**, optionally: a step's name beside it in 12px Geist Mono, gap 8px. The label takes the state's text
  colour for `stopped`, `attention` and `running`, `--color-text-secondary` for `done`, and `--color-text-tertiary`
  for `queued` and `cancelled`.

A lamp is colour alone, so it always carries its state's word (`andon` in `status.ts`) for a screen reader, after the
label when there is one. It never blinks or pulses.

Use it wherever a job's steps appear as a row of states. Today that is each linked job under a job's runs, each job
on Home's line, labelled, and each live job in the Jobs list. A step on a run's timeline keeps its state icon, because
that is where a person reads what each step did, and the icon's shape tells the states apart without colour.

A pipeline's step has no state until a job runs it, so Pipelines draws each as an `UnlitLamp`: dark, its name beside
it, and a gate's outline in the `--status-attention` solid, because a gate will stop the job for a person. It says
only “gate” to a screen reader, never a state's word.

## Motion

Motion shows a change of state and nothing else.

| Token | Value | Use |
| --- | --- | --- |
| `--duration-fast` | 80ms | hover, press, colour changes |
| `--duration-medium` | 160ms | disclosure, popover, menu, toast in |
| `--duration-slow` | 240ms | dialog, drawer |
| `--duration-spin` | 1200ms | one turn of the running icon |
| `--ease-standard` | `cubic-bezier(0.4, 0, 0.2, 1)` | colour and state changes |
| `--ease-entrance` | `cubic-bezier(0.2, 0, 0, 1)` | things that appear |

- Animate only `color`, `background-color`, `border-color`, `opacity` and `transform`. Never `transition: all`, never width, height, top or left.
- The running icon is the only motion that loops. A stopped job never blinks or pulses: the colour and the icon are enough, and flashing is an accessibility hazard.
- New log lines and new rows appear without animation.
- No reveal-on-scroll and no load choreography.
- `prefers-reduced-motion: reduce`: every transition and animation drops to 0.01ms, the running icon stands still (the word still says Running), and scrolling is instant.

## Information architecture

Jidoka promises two things: you can see what is running, and you can see what is waiting on a person. Both are
one click or one keystroke from any page.

### Navigation

The primary nav has three groups and Settings apart:

| Group | Pages, in order | Why there |
| --- | --- | --- |
| Work, with no heading | Home, Jobs | What waits on you, then every job. You come here to act. |
| Factory | Pipelines, Agents, Automations, Evals | How work is done, what starts it, and how a change to it is tried on past jobs before you reload it. You change these, you don’t watch them. |
| Operate | Runners, Insights | What runs the jobs, and how the line has run over days and weeks. |
| Settings | Settings, at the foot | Five pages, four admin only. It is visited, not watched, so it leaves the main list. |

`navigation` in `src/routes.ts` is the one list. The sidebar, the phone bar, the command palette and the breadcrumbs
all read it, and `groupHeadings` names the groups that have a heading, in sentence case. The current item is
`--color-background-hover` and weight 500, never a hue.

### Shell

The sidebar and a slim top strip share the sunken ground, with no rule between them. The page sits on one raised
panel (`--color-background-surface`, a hairline, `--radius-container` and `--shadow-low`), inset 8px from the strip,
the right edge and the bottom. On a desk the shell holds still and the page scrolls inside its panel, which goes
back to its top when the address changes. Each screen’s own panels still sit on that panel until its redesign
(#278 to #284) makes them sections of it.

The sidebar holds, top to bottom: the workspace, the mark and “Jidoka”, which opens Home; **New job** with its `N`
key (not for a viewer) beside Search with ⌘K; the groups; then at its foot Settings, the person signed in (avatar,
handle and role, which opens My account) and Sign out. `[` hides the sidebar and shows it again, outside a text field
and with no dialog open, and the panel then takes the room, 8px from the left.

The top strip holds the sidebar’s toggle, whose tooltip names `[`, then the breadcrumbs (`breadcrumbs` in
`src/routes.ts`): the group’s heading, the nav item, and the page under it, such as Factory › Pipelines,
Jobs › `j_1a2b` or Settings › Integrations › GitHub. Only the steps that are pages link.

### Landing page

**Home is the landing page.** `#/`, and any address the app does not know, opens it. Home is where both promises
meet: what waits on you, and what is on the line now. Insights, which was the Dashboard, says how the line has run
over weeks, which no one needs first. A new install opens on Home too, and its Needs you lists what setup is missing.

### Home

Home (`src/home/`) heads its page with the date and both promises in numbers: “3 jobs need you, 4 are on the line”,
or “2 jobs and 1 setup problem need you” when setup has one.
`homeJobs` and `homeSections` in `src/home/home.ts` work out every row, and the components only render them. Down
the page:

1. **The composer.** A prompt with the repository, pipeline, harness and model beside it. **Start job** (⌘↵, or
   Ctrl+Enter) sends `CreateJob` and opens the job; it is the page’s only primary button. **Save as automation**
   sends the same fields with `CreateAutomation`, under a name it suggests from the prompt. It shares its draft with
   New job (`new-job/use-job-draft.ts`). A viewer has no composer.
2. **Needs you**, the inbox (`src/inbox.ts`):
   1. For an admin, every setup check that found a problem (`setupProblems` in `src/setup.ts`): a required step that
      fails, or a warning such as a pipeline no online runner can run. An optional feature that is off is not one.
      Each says what the check found and what to do, with a link to the page that holds more about it (`checkLink` in
      `src/settings.ts`) and the guide that fixes it.
   2. Every job paused at a gate, if their role may decide gates (admin, member, operator; not viewer). The one that
      has waited longest is on top. Each has its question, an optional reason, and Approve and Deny, which send the
      same request as the job page.
   3. Every pull request held for a person to merge, for the same roles: a job whose pull request is ready and does
      not wait for its checks. Each has the merge gate’s risk and reason, and a link to the pull request. One the
      merge gate judged also has **Merge**, which opens the job page’s merge dialog. The one that has waited longest
      is on top.
   4. Every job they started that failed in the last 7 days, newest first, with the step it stopped at and why. A
      job’s `created_by` is matched against the GitHub login, or the token name for a token. After a week a failure
      leaves the inbox. The Jobs list’s Failed filter still has it.
3. **On the line.** Jobs a runner holds, then those waiting for CI, then those waiting for a runner, the oldest first
   in each. A row says what its job is doing now and shows its steps as labelled step lamps, read from its latest
   run and lit up to the step its runner reports.
4. **Shipped today.** Jobs that ended well on today’s date, merged or done, the newest first, with their pull
   request, run time and spend.

On the line and Shipped today list ten jobs each, and link to Jobs for the rest. A side column, under the rest on a
narrow screen, holds numbers only: the runners that hold a job out of all of them and any not responding, the last 7
days (merged without a person, success rate, median time to merge, spend), and the three automations a schedule
starts next.

The shell loads the inbox and the setup, so the nav count, Needs you and the palette never disagree. The count is in the
attention colours beside the word Home, and the link’s name says it: “Home, 2 waiting on you”.

### Insights

Insights (`src/insights/`) says how the line has run over 7, 30 or 90 days, for every project or one, and opens on
30. `insightsView` in `src/insights/insights.ts` works out every number from `GetStats`, and the components only draw
them. Down the page:

1. **Four figures:** jobs finished, success rate, merged without a person and spend. Each says how it moved on the
   days before the range, then what it is made of. A count or a spend moves by a share of itself (“+18%”), a share by
   points (“+3 points”). The days before are a second read of twice the range, less the range. `GetStats` looks back
   90 days at most, so 90 days have nothing to compare with, and the line under the title says so.
2. **Runs per day:** a column a day, 320px tall and as wide as its panel. Failures sit at the foot in the `stopped`
   solid. Runs that succeeded are ink, today’s darker, and the dates are mono, with today named. The plot is one tab
   stop, and the arrow keys read each day.
3. **Merge gate:** a row for each project with jobs in the range. Its agreement is a Meter over “10 of 12
   verdicts”, then come how often the gate was too loose and too strict, in that order, because too loose says
   whether auto-merge is safe. An admin also sees whether the project auto-merges, as a link to Settings → Projects,
   which shows the last 30 days’ agreement beside each switch. With no answered verdict in the range, the panel says
   so in one line.
4. **Harness and model:** how often each harness and model’s steps passed, as a Meter, then the median a run spent
   on it and the median time a step on it ran.

### Command palette

⌘K on a Mac, Ctrl+K elsewhere, or the Search button in the sidebar or the phone’s top bar. It lists, in this order:
gates waiting on you (Enter opens the job at its gate panel), actions (Start a new job, with its `N` shortcut shown
beside it), every page, and every Settings page the role may see. Typing also searches the 100 most recently changed
jobs by title, ID or repository; a job ID it has not loaded, such as `j_1a2b`, still offers to open that job.

The palette only goes places. It never decides a gate: a keystroke that lands on the wrong row must not approve
anything, so a gate is approved or denied on the job page or on Home, where its question and details show.

It is an ARIA combobox over a listbox: ↑ and ↓ move, Enter runs, Escape closes and gives focus back to whatever had
it. A polite live region says how many results there are.

### Phone

Five items along the bottom, never more: Home, Jobs, Pipelines, Runners, Insights. The phone’s top bar holds
what the bar has no room for: Search, Settings and Sign out. A phone has no inset panel, because 8px on each side is
room a phone cannot spare: the page runs edge to edge on the surface between the two bars, and the document scrolls,
so the browser can fold its own bars away as you read.

### Job detail

A job reads as runs, then steps, then what the picked step did. Under the title and its facts, the runs column lists
every run, newest first: the latest and the one whose step is shown are open, with their steps as a timeline (state
icon, name, agent, time), and each other run is one line that says how it ended. A merge gate run is named as one,
and linked jobs sit under the runs: each job the page's job started and the jobs those started, indented under the
job that started them, with its repository when it is another, its pull request, how the pull request's checks stand
as a state icon and words (a failed check first), and the jobs it starts later with what they wait for, or why they
will not start. A count such as “2 of 4 merged” sits beside the heading once any of them has a pull request. Beside them, the step panel shows the picked step: **Log**, what it printed;
**Transcript**, on a step an agent ran, the same log read as the agent's messages, its tool calls (the verb, then what
it acted on in mono, and why a call failed under it), a call it kept repeating with the same result, and how it ended; **Changes**, the patch its run kept when it
could not push; and **Route**, on an agent step of a run whose agent left a `route.json`, the playbook it followed and
why, the principles that changed a decision and the checks it ran, as facts ruled off from each other. The route is
the run's, so it says so and every agent step of the run shows the same one; on any other step the tab is turned
off. A tab the picked step does not have shows its log. Until a person picks a step, the panel shows the one
running, waiting on a person or that stopped the latest run. A decision comes before both, a gate to approve or a
pull request held for a person, and a gate before a trigger step that reads a file lists every job that approving
starts, each with its repository, title, inputs and its whole prompt in a scrolling well, before Approve, so on a phone it leads the page, and picking a step brings the panel into view. A
held pull request the merge gate judged has **Merge**, the panel’s primary button. It opens a dialog that says why
the pull request waits, in Jidoka’s words, beside the merge gate’s verdict, and its **Merge pull request** stays off
until that reason is read. A merge the forge refuses keeps the dialog open with the forge’s reason. A
queued job has **Why it waits** there instead: one row for each thing that holds it back (no runner online, what the
closest runner lacks, its project cap, busy runners, a retry's backoff, a harness's usage limit), with the attention lamp when a person has
to fix it and the queued lamp when it clears by itself, then **See runners** and when the job fails if no runner
takes it. The Jobs preview shows the same reasons, smaller.
`src/job/runs.ts` holds the pick and the order of the runs.

### Factory

Everything that decides how work is done sits under Factory, with how well each part works beside it, from the last
30 days of `GetStats`. `pipelineRows` and `agentRows` in `src/factory/factory.ts` build every row from the RPCs, and
the pages only render them.

- **Pipelines** is a table: each pipeline's name, its steps as unlit lamps, and its jobs, success rate (done over done
  and failed) and cost per job. Shipped factory files out of date are a Notice above it, with the command that fixes
  them. A pipeline's name opens its page.
- **A pipeline's page** names its file, its figures, its steps (kind, and the agent it runs or its command) and what
  else its file says. A step opens a dialog with its script, agents and prompts. **Start a job with it** opens New
  job on that pipeline; a viewer has no such button.
- **Agents** is a table: harness, model, the steps that run each agent and in which pipelines, and how those steps
  went (`model_steps`, matched on step, harness and model).
- **Automations** lists what an automation runs, when, its last job and Run.
- **Evals** opens on the eval that runs, or else the newest (`src/evals/`): its state, how many of its jobs it has
  replayed, then a table of the live factory beside the candidate (jobs that succeeded and that the merge gate would
  allow, each out of the replays that ended, the median run time and the spend per job) with the change in neutral ink,
  since a better or worse figure is not a state. Each job sits beside its replay, both linking to their pages, and
  the evals before it follow as Past evals. It asks again every 10 s while an eval runs. `comparisonRows` and `pairs`
  in `src/evals/evals.ts` work out every row.

While the factory directory differs from the live factory, Pipelines, Agents, Automations and Evals open on it, and a
pipeline's page does while the changes touch that pipeline (`FactoryChanges` in `src/factory/factory-changes.tsx`). It
is drawn as a draft: the surface with a dashed hairline and no hue, because nothing in it runs yet. It names the
changed files, then **View diff**, a dialog with each file's diff from the live factory in mono, and for an admin
**Run eval** and **Reload**. Run eval opens a dialog that names the pipelines the changes touch, asks how many of their
newest finished jobs to replay (20 unless changed, at most 100) and says each replay opens a real pull request,
which Jidoka closes once the replay ends.
Files that do not load turn both off and say why, as a Problem, and changes that touch no pipeline turn Run eval off;
a control plane split into roles says to restart it instead. A reload's outcome takes the changes' place as a Notice: what it applied, done, or attention when a
setting waits for a restart.

Settings has no factory page.

### Settings

Settings holds what is set rarely, in five pages: **Projects**, **Integrations**, **Team**, **Tokens** and **My
account**. `settingsPages` in `src/settings.ts` lists them and says which only an admin sees: all but My account. An
admin opens Settings on Projects, the one page whose settings change in the app rather than in `config.yaml`, and
anyone else on My account. What setup still needs is not a page of Settings: it waits on Home, in Needs you.

**Integrations** is a card per integration: GitHub, Forgejo, Linear, MCP and OpenTelemetry. Each says what it is
and does, and how it stands: Connected, Needs you, or Not set up, a neutral badge since nothing is wrong. Then
**Manage**, or **Turn on** when it is not set up. `integrations` in `src/settings/integrations.ts` works out every
card from the setup checks and the tokens, and the page only renders them:

| Integration | How it stands | Manage or Turn on opens |
| --- | --- | --- |
| GitHub | the `GitHub` check | its page, `#/settings/integrations/github` |
| Forgejo | the checks named for a forge's host, not set up with none | the guide to `forges` in `config.yaml` |
| Linear | the `Linear` check | its page, `#/settings/integrations/linear`, which says how to turn it on |
| MCP | connected once an active token is scoped to run or read jobs | Tokens, where a bot gets a token of its own |
| OpenTelemetry | the `OpenTelemetry` check, on with `telemetry.otlp_endpoint` | the guide to job traces |

A page under Integrations keeps Integrations current in the side nav, and its trail runs through it.

### Addresses

Each page has one address: `#/home`, `#/jobs`, `#/jobs/<id>`, `#/new` (`#/new?from=<id>` fills it from that job,
`#/new?pipeline=<name>` opens it on a pipeline), `#/pipelines`, `#/pipelines/<name>`, `#/agents`,
`#/automations`, `#/evals`, `#/evals/<name>`, `#/runners`, `#/insights`, `#/settings/<page>` and `#/settings/integrations/<name>`. An
address the app does not know opens Home in place, and so do `#/inbox`, `#/dashboard` and `#/setup`, which Home and
Insights replaced: nothing redirects them. `redirectFor` in `src/routes.ts` replaces an address in place, so Back does
not return to it: `#/settings` with no page, or a Settings page a role may not open, goes to the first one it may, and
`#/new` for a viewer goes to `#/jobs`. `routes.test.ts` holds each.

## Primitives

The shared components live in `internal/controlplane/web/src/components/ui/`, each built from these tokens and
nothing else: Button, IconButton, Input, Textarea, Select, Checkbox, Switch, Field, Badge, StatusBadge, Panel,
Table, TableRowHead, DescriptionList, Dialog, ConfirmInline, Tabs, SegmentedControl, Toolbar, Tooltip, Skeleton,
EmptyState, Figure, ErrorBanner, Notice, Banner, Problem, Stat, StatGrid, Meter, Disclosure, Code, CodeBlock, CopyButton,
TextLink, Progress, StatusIcon, StepLamp, UnlitLamp, PipelineStrip and Avatar. Banner is a notice about the whole screen on the tint of a state, a title then what
to do: the line has stopped and a person must act, as when runs are queued and no runner is online. ConfirmInline takes
the focus to its way back when it opens, and Escape cancels it. TextLink is a link inside text: ink and underlined,
never a hue, with the external icon and “(opens in a new tab)” for a screen reader when it leaves Jidoka. Progress is a
few steps as segments, done ones in the `--status-done` solid; IconButton with an `href` is a link drawn the same.
StatusIcon is a state's icon alone in its solid, beside a word that says the state (a step row, a gate's head). StepLamp is a step's state as a lamp; see [Step lamp](#step-lamp). PipelineStrip is a pipeline's steps left to right in a labelled region that scrolls sideways, and PipelineNode is one step in it: a glyph in a 16px box, a name, a line of meta and a footer slot, with edge, dashed and selected borders. It is a button when it opens something and a plain tile when it does not.
Notice is news that does not stop the page (“No runners are online”, a job no runner can take), in the tint and icon of
the state it is about, read out politely; a load or an action that failed is an ErrorBanner. Disclosure is a summary
that opens: with a `title` it is a section of the page, such as the revoked tokens on Tokens; without one its
summary is the whole line, such as a job's prompt. DescriptionList's `inline` layout sets each term over its value in a
wrapping row: the facts under a job's title. Its `rows` layout rules each fact off from the next, a term beside its value (over it on a phone): a Settings page of facts, each with its hint. Problem is one thing set up wrong, said where it shows: what is wrong in the text colour and icon of its state (`attention` for a branch no check guards, `stopped` for a repository Jidoka cannot read), then a TextLink to the guide that fixes it. CopyButton says "Copied" in a polite live region as well as its label.
Avatar is a person's picture beside their name, square on `--radius-element` like every control, or their initials on the
neutral ground when they have none; it is hidden from a screen reader, since the name beside it says who.
Field adds its hint or error to the control’s own `aria-describedby`, so a select can also point at what it chooses.
Its `action` sits at the far end of the label's line, such as the "Edited for this run" badge and a reset beside a prompt.
Open `#/gallery` in the running app to see every one in every variant; nothing links there.
Beyond the tables above, the tokens add `--color-scrim` behind a dialog, and `--size-dialog`,
`--size-tooltip`, `--size-prose` and `--size-form` (the column a form page sits in) for widths.

## Icons

[lucide](https://lucide.dev), already a dependency (`lucide-react`).

- Stroke width **1.75** (`--icon-stroke-width`), set once on the provider, so icons sit lighter beside Geist at 13 to 14px than lucide's default of 2.
- Sizes: `--size-icon-sm` 14px in badges and table rows; `--size-icon-md` 16px in buttons, nav and inputs; `--size-icon-lg` 20px in empty states and page heads.
- An icon beside a word is `aria-hidden`. An icon-only button has an `aria-label` and a tooltip with the same words.
- One icon per meaning across the app. The state icons in the palette table are reserved for those states.
- Never an emoji as an icon, and never a decorative dot for status.

## Mark

The mark is an andon cord hanging from its rail: the cord any worker may pull to stop the line, drawn as a J.
[`design-system/mark.html`](design-system/mark.html) shows its construction, sizes and lockup in both themes.

- It is ink (`currentColor`, so `--color-text-primary`), never a hue, never on a tile, never outlined. This is rule 1.
- One source: `BrandMark` in `internal/controlplane/web/src/components/ui/brand.tsx`. The same paths are in
  `public/favicon.svg`, which follows `prefers-color-scheme` because a browser tab has no theme of ours, and in
  `.github/assets/jidoka-mark-light.svg` and `jidoka-mark-dark.svg`, which the README picks between by theme.
  `src/brand-mark.test.ts` fails when a copy draws a different mark.
- The lockup is the mark at 20px beside "Jidoka" in Geist semibold, gap 8px. Smallest size 16px.
- The favicon is the one place the mark shows state: its handle may take the andon colour of the worst job on the
  line (stopped, then attention, then running). Wiring that is #18.

## Hairline figures

[Hairline](https://www.npmjs.com/package/@lucasmarkes/hairline) figures are allowed in two places only: **empty
states** (a list with nothing in it yet) and **sign-in**. Never in a list that shows data, never on a list a filter or
a view has narrowed to nothing (it is not empty, so it says how to widen it instead), never two on one screen, never as
decoration in a panel. Home's Needs you is the one empty state on a screen that may show data elsewhere: nothing
waiting on you is the news Home exists to give. Use a figure from `@lucasmarkes/hairline` first; draw a new one with
`/hairline-create` only when no library figure fits, and say why in the PR. The mock for this page has no figure,
because none of what it shows is an empty state.

| Moment | Figure | Why |
| --- | --- | --- |
| Nothing waits on you (Home's Needs you) | Andon, Jidoka's own | A signal tower with every lamp dark. The lamp under the pointer lifts, and the read-out counts what waits on it: nothing. |
| No jobs yet | Line, Jidoka's own | A bare conveyor. Under the pointer the belt runs, and slows over a slot so the read-out can name it and what it holds: nothing. |
| No runners connected | Rack, Jidoka's own | An empty rack. The rails near the pointer slide out, and every slot they offer is bare. |
| No evals yet | Balance, Jidoka's own | Two empty pans, live and staged. The beam tips toward the pointer's side, and that pan lights. |
| No automations yet | Relay | A hub passing a signal down its branches, hop by hop: work that starts itself. |
| No repositories connected | Branches | A commit graph: the repository a job works on. |
| No projects yet | Drawer | A filing cabinet whose drawer holds nothing yet. |
| Sign-in | Padlock | The lock you open by signing in. |

- A page never imports Hairline. It passes `figure="<moment>"` to `EmptyState`; sign-in renders `Figure` itself.
  Both live in `components/ui/`, and `figure.tsx` holds the table above.
- An empty state with a figure stacks it over its words, centred: the figure 240px wide, its read-out in mono under
  it (`rest`, or what is under the pointer, such as `slot 3 · 0`), then the heading, the text and at most one action.
  Without a figure an empty state is set left. Sign-in's figure has no read-out.
- Jidoka's own four live in `components/hairline/`. They were drawn for the redesign, because no library figure
  says an andon, a line, a rack or an eval, and they run on the library's own drawing kernel. The package does not
  export that kernel, so `kernel.js` is a copy of it, unchanged: its first line is the sha256 of the lines from the
  second to `/* /hairline kernel */`, and the one line after that exports it. `LICENSE` is the library's MIT notice. `index.js` mounts a figure the way the package does, and `index.d.ts`
  types it.
- Every figure has a `label`, its accessible name, and an `intensity` of 0.2; Jidoka's own map it onto their range
  the way the package does. None is given `play`, and none plays on its own, so a figure moves only under the
  pointer, and under `prefers-reduced-motion` not even then. The line's belt stands still until the pointer comes.
- A figure's code is loaded the first time it shows: Jidoka's own four in one chunk, the library's in another.
  Until it arrives the figure holds its 5:4 box, and if it fails the empty state keeps its words.
- `styles.css` maps `--hairline-plate` to `--color-background-surface`, `--hairline-hi` to `--color-text-secondary`,
  `--hairline-edge` to `--color-border-control`, `--hairline-mid` to `--color-border-strong` and `--hairline-lo` to
  `--color-border-subtle`, so a figure follows dark and light. The plate must be the colour the figure sits on:
  an empty state's figure sits on a surface, the default; sign-in's sits on the page, so it passes `ground="body"`.

## Voice

- **Sentence case everywhere**: page titles, buttons, table heads, nav, badges. "Pull request", not "Pull Request" or "PULL REQUEST".
- **Buttons are a verb and its object**: "Start job", "Retry step", "Cancel job", "Approve". Never "Submit", "OK", "Yes". A destructive button says what it destroys: "Revoke token".
- **States are words, not verbs**: "Failed", "Needs you", "Running". Not “Failing…” or “Is running”.
- **Errors** say what broke and what to do: "Couldn’t reach the runner. It last checked in 4m ago. Check the runner’s logs, then retry."
- **Empty states** follow one pattern: what belongs here, then the one action that fills it. "No jobs yet. Start one from an issue, or with New job." plus a single button. No "Nothing to see here", no exclamation marks.
- Typographic quotes and apostrophes (’ “ ”). No em or en dashes in copy: use a comma, a colon, a full stop or parentheses. No middle-dot-joined meta strings: give each fact its own column or line.
- Labels, buttons, badges, table heads and one-sentence captions end without a full stop. Only text of two or more sentences keeps its full stops.
- Numbers as digits. Relative times as "9m ago", "2h ago", "just now"; the full timestamp goes in a `title` or tooltip.

## Hallmark rules

Hallmark's Floor binds every screen, as applied by `--scope app`. App scope skips the page-only Floor rules (a
hero above the fold, about 80 words a screen, a capped container). Everything else holds: every colour and font
through a token, no `transition: all`, `overflow-x: clip` on `html` and `body`, `:focus-visible` on every control,
a `prefers-reduced-motion` fallback, no invented figures, no tracked-caps or uppercase labels, no
middle-dot strings or decorative status dots, no card in a card, no emoji icons.

The exact check #17 and every screen issue must run, from the repo root, with the dev server running:

```sh
node <hallmark-skill-dir>/scripts/sloplint.mjs internal/controlplane/web/src \
  --genre modern-minimal --scope app --render --url http://localhost:<port>/<route>
```

`--render` needs `puppeteer-core` and Chrome. If puppeteer-core is not installed, put it in a scratch directory
(`PUPPETEER_SKIP_DOWNLOAD=1 npm i puppeteer-core`) and point `HALLMARK_PUPPETEER` at that directory. The linter
writes screenshots to `.hallmark/`, which git ignores. Fix every `FAIL`. Fix or waive every `REFLEX`, waivers in
the stylesheet's stamp, in the form `/* Hallmark · waive <gate> · <evidence> · <reason> */`. The stamp is the first
comment in `styles.css`.

Reflex rules and Hallmark defaults Jidoka overrules, on the record:

| Rule | What Hallmark says | What Jidoka does, and why |
| --- | --- | --- |
| Body size (`craft.md` § 1) | body text 16px or more | Body is 14px (`--text-base`) and table cells 13px. An operator console shows forty rows at once; at 16px the jobs list loses a third of its rows above the fold. Line heights stay at 20px so the text stays legible. |
| 64, mono label voice | labels never in mono | Step names (`checkout`, `implement`), model IDs and pipeline IDs stay in mono. They are identifiers typed in config and matched in logs, not labels. Real labels ("Repository", "Started by") are in Geist. Waive per selector with this reason. |
| Familiar face (`fonts.md`) | a custom run picks a display face no theme uses | One family, Geist, at every size. In app scope a familiar sans is allowed; a display face on data would fight the density. |
| F24, hairline under a soft shadow | pick one, edge or shadow | In light, panels and overlays keep both: a white panel on a light ground needs the hairline for its edge and the soft shadow to sit above the page. In dark, a panel has the hairline and a top-lit edge, and an overlay adds a shadow. |

## Astryx mapping

[Astryx](https://astryx.atmeta.com/) is the reference for token structure, component coverage and density. Jidoka
borrows its structure, not its look, and does not depend on it. Where Tailwind v4 already has a namespace that the
app uses, Tailwind's name wins.

| Astryx | Jidoka | Note |
| --- | --- | --- |
| `--color-background-*`, `--color-text-*`, `--color-border-control` | adopted | `body`, `surface`, `overlay`, plus `sunken` and `hover`; text `primary`, `secondary`, `tertiary` |
| `--color-accent`, `--color-on-accent` | adopted | the accent is the ink, not a hue |
| `--color-<status>`, `--color-<status>-muted`, `--color-text-<status>` (info, success, warning, error) | renamed to `--status-<state>`, `-tint`, `-fg` | six job states named by meaning, not four generic tones; one prefix so a state is one search |
| named hues, syntax colours, data-viz ramps | skipped | no hue outside the andon; logs are plain mono; a chart series takes a `--status-*` solid only when it is a state (a run that failed), and otherwise a neutral step of ink |
| `--spacing-*` (4px base) | adopted | integer steps only, no `0-5` or `1-5` |
| `--size-element-sm/md/lg` (28/32/36) | adopted | plus `--size-row-*` and `--size-hit-target`, which Astryx does not have |
| `--radius-none/inner/element/container` | adopted, smaller | 0, 2, 6, 12px instead of 0, 8, 12, 16 |
| `--radius-page`, `--radius-chat`, `--radius-full` | skipped | no pills, no chat |
| `--shadow-low/med` | adopted | `--shadow-high` and the inset state rings skipped |
| `--focus-outline-*` | adopted (`--focus-outline-color`) | width 2px, offset 2px, fixed in CSS |
| `--duration-*`, `--ease-*` | renamed steps, adopted easing names | `fast`, `medium`, `slow` are 80, 160, 240ms, shorter than Astryx's 175 to 975; `spin` added |
| `--font-family-*`, `--font-size-*`, `--font-weight-*` | renamed to Tailwind's `--font-sans/mono`, `--text-*`, and `--weight-*` | the app's `@theme` uses Tailwind names; weights avoid `--font-` for sloplint |
| Components: Button, Icon Button, Dropdown Menu, Segmented Control, Toolbar | adopt | Segmented Control for the jobs filters |
| Badge, Banner, Skeleton, Spinner, Empty State, Toast, Tooltip | adopt | Badge is the andon badge; Spinner only inside a running badge |
| Table, List, Metadata List, Tab List, Breadcrumbs, Side Nav, Top Nav | adopt | Metadata List for the facts under a job title |
| Text Input, Text Area, Selector, Checkbox Input, Switch, Field | adopt | |
| Code, Code Block, Kbd, Timestamp, Timer | adopt | Timer for a running job's elapsed time |
| Dialog, Alert Dialog, Popover, Command Palette, Drawer | adopt, sparingly | a dialog is the last answer, after inline editing |
| Status Dot | skip | Hallmark Floor 10: status is an icon and a word |
| Chat components, Carousel, Lightbox, Bottom Sheet, Rich Text Editor, Calendar | skip | nothing in Jidoka needs them |

## Do and don't

Drawn from the Hallmark audit of `internal/controlplane/web` (21 Floor failures, 253 Reflex findings, 21 warnings
before this change). Line numbers are as of commit `7341e5c`.

**Keep.** The status pill already pairs an icon with a word (`display.jsx:6`). Times use tabular figures
(`styles.css:74`). Every data region has a skeleton (`styles.css:958`). The left-aligned page frame works.

| Don't | Do |
| --- | --- |
| Uppercase, tracked labels and table heads (`.label`, `.jobs th`, `.data-table th`: `styles.css:134`, `:166`, `:928`) | `--text-xs`, Geist 500, `--color-text-secondary`, sentence case |
| Raw `rgb()` in rules (`styles.css:85`, `:92`, `:217`, `:888`) and `rgba` in a Tailwind class (`components/ui/button.jsx:10`) | a token from `tokens.css`, every time |
| An indigo primary and a blue active-nav icon (`styles.css:46`, `:96`) that mean nothing | the ink accent; the current nav item is `--color-background-hover` and weight 500 |
| "Admin", "Default", "Overridden" in `pill-info` blue (`team-pages.jsx:14`, `settings-pages.jsx:610`, `:759`), which reads as Running | a neutral badge |
| A risk dot and a live dot (`.risk-badge-dot`, `.live-dot`: `styles.css:195`, `:460`) carrying status | the state's icon and word |
| Disabled by opacity alone (`styles.css:94`, `:425`) | fill, ink and cursor change, plus the `disabled` attribute |
| Focus shown by border colour (`.field-control:focus`, `styles.css:142`) | `:focus-visible` outline with `--focus-outline-color` |
| 13.5px body, 7px, 9px and 13px gaps (248 off-scale findings) | the type steps and the 4px grid |
| `border-radius: 999px` on badges and chips | `--radius-inner` |
| A radial glow behind the page (`.app-main`, `styles.css:82`) | a flat `--color-background-body` |
| A blurred glass scrim behind dialogs (`styles.css:888`) | a solid scrim from a token |
| A coloured side stripe on the prompt summary (`styles.css:371`) | a hairline all round, or nothing |
| Counts at 3.73:1 (`.filter-chip-count`, `.board-count`: `styles.css:207`, `:224`) | `--color-text-tertiary` or stronger (4.5:1) |
| Em and en dashes in copy (`automations-view.jsx:60`, `jobs-page.jsx:50`, `team-pages.jsx:321`) | a comma, a colon or parentheses |
| No `:active` state anywhere | a 1px press (`transform: translateY(1px)`) on buttons |
