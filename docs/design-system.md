# Jidoka design system

Every frontend change in `internal/controlplane/web` builds against this page. The values live in
[`design-system/tokens.css`](design-system/tokens.css). The one-page mock in
[`design-system/index.html`](design-system/index.html) shows them in light and dark. Open it in a browser.
`internal/controlplane/web/src/design-tokens.test.ts` holds every colour pair below to WCAG AA. If you change a
value, that test tells you whether it still passes.

## The idea

Jidoka is the Toyota rule that a machine stops itself when something goes wrong, and a person comes to look. The
andon is the lamp that tells the floor which line has stopped.

So in Jidoka only state has colour. Surfaces, text, borders, buttons, links and the current nav item are ink on a
light ground, or light ink on a dark one. A colour on screen always means that a job or step is in a state, so a
failed job is the first thing you see. The layout is dense: an operator scans forty jobs and does not read a page.

We call the look Ledger. It has white panels on a light ground, hairlines instead of fills, ink buttons, one quiet
sans, and a small square lamp for each of a job's steps. Light is the reference theme, and we draw dark with the same
care.

Three rules follow from that:

1. A hue never decorates. No coloured brand mark, no accent links, no coloured "Admin" or "Default" badge.
2. A state is never colour alone. Each badge is an icon and a word, and the icon differs per state. A step lamp,
   which is colour alone, always carries its state's word for a screen reader.
3. Nothing animates except a running job.

## Colour

### Andon status palette

Each state has one family of tokens, named by its meaning. The family has three tokens:

- **Solid** `--status-<state>`: icons that stand alone on a surface, step lamps, progress bars, chart marks. At least
  3:1 on every ground.
- **Tint** `--status-<state>-tint`: the badge ground. It is the solid at 9 to 22% alpha, so a badge sits on any
  surface, a hovered row included, and takes that surface's tone.
- **Text** `--status-<state>-fg`: the badge word and icon, and status text on any surface. At least 4.5:1 on its tint
  over every ground, and on every ground.

Solid is never under text, and text never takes the solid colour.

| State | Means | Icon (lucide) | Light solid / tint / text | Dark solid / tint / text |
| --- | --- | --- | --- | --- |
| `stopped` | Failed. The line waits for someone to look. | `octagon-x` | `oklch(0.56 0.19 27)` / `oklch(0.56 0.19 27 / 0.09)` / `oklch(0.48 0.16 27)` | `oklch(0.64 0.19 27)` / `oklch(0.64 0.19 27 / 0.16)` / `oklch(0.8 0.11 27)` |
| `attention` | Waiting on a person: a gate, an approval, a review. | `hand` | `oklch(0.62 0.14 60)` / `oklch(0.8 0.15 85 / 0.22)` / `oklch(0.46 0.1 62)` | `oklch(0.82 0.16 85)` / `oklch(0.82 0.16 85 / 0.14)` / `oklch(0.87 0.13 88)` |
| `running` | A runner holds the job, or it waits for CI. | `loader-circle`, spinning | `oklch(0.58 0.13 240)` / `oklch(0.58 0.13 240 / 0.09)` / `oklch(0.47 0.12 245)` | `oklch(0.7 0.13 235)` / `oklch(0.7 0.13 235 / 0.16)` / `oklch(0.82 0.09 235)` |
| `queued` | Accepted, no runner yet. A step's lamp stays dark. | `clock-3` | `oklch(0.6 0.01 265)` / `oklch(0.6 0.01 265 / 0.1)` / `oklch(0.45 0.015 265)` | `oklch(0.62 0.012 265)` / `oklch(0.62 0.012 265 / 0.16)` / `oklch(0.8 0.012 265)` |
| `done` | Finished. A merged pull request is done too. | `check`, or `git-merge` when merged | `oklch(0.58 0.15 150)` / `oklch(0.58 0.15 150 / 0.1)` / `oklch(0.43 0.11 150)` | `oklch(0.7 0.15 150)` / `oklch(0.7 0.15 150 / 0.14)` / `oklch(0.82 0.12 150)` |
| `cancelled` | Stopped on purpose. Nothing to fix. | `ban` | `oklch(0.6 0.006 265)` / `oklch(0.6 0.006 265 / 0.1)` / `oklch(0.48 0.01 265)` | `oklch(0.56 0.01 265)` / `oklch(0.56 0.01 265 / 0.16)` / `oklch(0.72 0.01 265)` |

`queued` and `cancelled` are both grey on purpose: neither needs anyone. Their icon and word tell them apart.

The UI states in `jobs.js` (`jobState`) and elsewhere map onto the palette as below. `job/states.js` holds the job
and step rows as `jobAndon` and `stepAndon`.

| UI value | Token | Label |
| --- | --- | --- |
| `failed` | `stopped` | Failed |
| `needs_you` | `attention` | Needs you |
| `waiting` (approval gate) | `attention` | Needs approval (Jobs). Job detail still says "Waiting" |
| `running` | `running` | Running |
| `waiting_for_ci` | `running` | Waiting for CI |
| `queued` | `queued` | Queued |
| `done` | `done` | Done, or Merged with `git-merge` when the PR merged |
| `cancelled` | `cancelled` | Cancelled |
| Step `failed`, `timed_out`, `denied` | `stopped` | the step's word (`job/states.js` `stepStatusText`) |
| Step `waiting`, `held` (at a gate) | `attention` | Waiting, Held |
| Step `running` | `running` | the elapsed time |
| Step `pending` | `queued` | Pending, and its lamp is dark |
| Step `succeeded`, `approved` | `done` | the duration, Approved |
| Step `skipped`, `cancelled` | `cancelled` | Skipped, Resumed, Cancelled |
| Runner busy / online / not responding | `running` / `done` / `stopped` | Busy (holds a job) / Online / Not responding |
| PR open / merged / closed unmerged | neutral / `done` / `cancelled` | Open / Merged / Closed |
| Merge-gate risk low, medium / high | neutral / `attention` | Low risk, Medium risk / High risk |

Anything that is not a state (a role, "Default", "Overridden", "You", "Required", a pipeline name) is a **neutral
badge**: `--color-background-hover` ground, `--color-text-secondary` text. It never takes a status hue.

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
low alpha: hover is 4.5% in light and 5.5% in dark, `subtle` is 9% and `strong` is 16%. So a hovered row, a divider
or a neutral badge reads the same on any surface. The control border stays opaque, because an input's edge must reach
3:1 on its own.

The accent is ink, not a hue. A primary button is the text colour with the ground colour on it, in both themes.

**Elevation.** In light, the page is the ground and panels are white, with a hairline and `--shadow-low`: two soft
layers of ink at 4% (`0 1px 1px`, `0 2px 6px`). Overlays add `--shadow-med` (`0 18px 44px`, ink at 16%). In dark, each
step up is lighter, and `--shadow-low` is a top-lit edge (`inset 0 1px 0`, white at 4%). Overlays add `--shadow-med`
(`0 16px 40px`, black at 45%). Never put a card inside a card. A panel inside a panel becomes a section of it, with a
divider.

**Contrast.** `design-tokens.test.ts` lays each translucent colour over what it sits on in gamma-encoded sRGB, the way
a browser blends it, and then measures. A ground is one of the four surfaces, or the hover colour over one of them.
Every text token is at least 4.5:1 on every ground. Every status text is at least 4.5:1 on every ground and on its tint
over every ground. Focus, the control border, the accent and each status solid are at least 3:1 on every ground.

## Type

| Role | Face | Why |
| --- | --- | --- |
| UI | **Geist** (400 and 500, and 600 for rare emphasis) | A quiet grotesque drawn for interfaces: open shapes at 12 to 14px, true tabular figures, and one variable file for every weight. It replaces IBM Plex Sans, whose machined feel suited the old steel look but not Ledger's lighter page. It is still not Inter, which Hallmark bans as a default because every generated app ships it. OFL, on Fontsource (`@fontsource-variable/geist`). |
| Mono | **Geist Mono** (400, 500) | Logs, job IDs, SHAs, PR numbers, durations, step names, model IDs, inline code, step lamp labels. It was drawn with Geist, so the two sit on one baseline at one size without nudging (`@fontsource-variable/geist-mono`). |

Tokens follow Tailwind v4's namespace, which the app's `@theme` block already uses: `--font-sans`, `--font-mono`,
`--text-<step>` and `--text-<step>--line-height`. Weights are `--weight-normal` (400), `--weight-medium` (500) and
`--weight-semibold` (600). Their names do not start with `--font-weight-`, because sloplint counts every `--font-*`
token as a family and fails the build at five. Use Tailwind's `font-medium` and `font-semibold` utilities, or
`var(--weight-*)`.

The scale has five sizes, against a 16px root:

| Token | Size / line height | Use |
| --- | --- | --- |
| `--text-xs` | 12 / 16 | table heads, badges, meta, timestamps, step lamp labels |
| `--text-sm` | 13 / 20 | table cells, logs, secondary text |
| `--text-base` | 14 / 20 | body, controls, nav |
| `--text-md` | 16 / 24 | section heads (`h2`), dialog titles |
| `--text-lg` | 24 / 32 | page titles (`h1`), the job title on Job detail, a figure's number |

Headings are 500, one colour (`--color-text-primary`), sentence case, `text-wrap: balance`. Size carries the
hierarchy, not weight. Body is 400, and emphasis in a row (the job title) is 500. 600 is for rare emphasis only: the
wordmark, a banner's title, a `strong` inside a sentence. Numbers that line up (durations, counts, costs, times) use
`font-variant-numeric: tabular-nums`. Do not add letter-spacing to text under 16px, and do not transform text to
uppercase.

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

Do not use a pill radius. A status badge is a 2px tag, not a capsule.

**Density** is the design. The heights are fixed, so that rows line up:

| Token | Height | Use |
| --- | --- | --- |
| `--size-row-compact` | 28px | step rows and log lines inside a job |
| `--size-row-default` | 44px | job rows, settings rows |
| `--size-row-touch` | 48px | any list under 48rem wide |
| `--size-element-sm` | 28px | buttons and inputs inside a row or toolbar |
| `--size-element-md` | 32px | the default button and input |
| `--size-element-lg` | 36px | the one primary action on a form page |
| `--size-hit-target` | 44px | the minimum touch target. Extend it with padding or a pseudo-element, not a bigger box |

Table heads are 32px. Under 40rem, a job row keeps only state, title and updated. The rest moves to Job detail.
Tables beat cards: a list of things with the same fields is a table.

### Width

Lists, tables and logs run the full width of the page, so a long job title or log line has room. A page that a person
reads from top to bottom has a cap of `--size-page` (1280px). It sits in the centre, never pinned to one side. Its
root is `mx-auto w-full max-w-(--size-page)`. Today that is Home, Insights, Pipelines, Agents, Evals and
Settings. Jobs, Runners, Automations and a job's page hold lists, tables and logs, so they keep the full width. Inside
either, a form keeps `--size-form` and prose keeps `--size-prose`. `e2e/layout.spec.js` holds the rule at 1920px.

## Step lamp

The step lamp is Ledger's one signature detail. `StepLamp` in `components/ui/step-lamp.tsx` is an 8px square with
2px corners (`--radius-inner`):

- **Lit** in the solid of the step's state (`--status-<state>`).
- **Dark** while the step is `queued`, planned but not run yet: no fill, a hairline outline in `--color-border-strong`.
- **Labelled**, optionally: a step's name beside it in 12px Geist Mono, gap 8px. The label takes the state's text
  colour for `stopped`, `attention` and `running`, `--color-text-secondary` for `done`, and `--color-text-tertiary`
  for `queued` and `cancelled`.

A lamp is colour alone, so it always carries its state's word (`andon` in `status.ts`) for a screen reader, after the
label when there is one. It never blinks or pulses.

Use it wherever a job's steps appear as a row of states. Today that is each linked job under a job's runs, each job
on Home's line, labelled, and each live job in the Jobs list. A step on a run's timeline keeps its state icon. That is
where a person reads what each step did, and the icon's shape tells the states apart without colour.

A pipeline's step has no state until a job runs it. So Pipelines draws each step as an `UnlitLamp`: dark, with its
name beside it. A gate's outline is in the `--status-attention` solid, because a gate will stop the job for a person.
To a screen reader, an unlit lamp says only “gate”, and never a state's word.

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
| Factory | Pipelines, Agents, Automations, Evals | How the work runs, what starts it, and how you try a change to it on past jobs before you reload it. You change these, you do not watch them. |
| Operate | Runners, Insights | What runs the jobs, and how the line has run over days and weeks. |
| Settings | Settings, at the foot | Five pages, four of them for admins only. People visit it and do not watch it, so it leaves the main list. |

`navigation` in `src/routes.ts` is the one list. The sidebar, the phone bar, the command palette and the breadcrumbs
all read it, and `groupHeadings` names the groups that have a heading, in sentence case. The current item is
`--color-background-hover` and weight 500, never a hue.

### Shell

The sidebar and a slim top strip share the sunken ground, with no rule between them. The page sits on one raised
panel (`--color-background-surface`, a hairline, `--radius-container` and `--shadow-low`), inset 8px from the strip,
the right edge and the bottom. On a desk the shell holds still, and the page scrolls inside its panel. The panel goes
back to its top when the address changes. Each screen’s own panels still sit on that panel until its redesign
(#278 to #284) makes them sections of it.

The sidebar holds these items, from top to bottom:

- the workspace
- the mark and “Jidoka”, which opens Home
- **New job** with its `N` key (not for a viewer), beside Search with ⌘K
- the groups
- at its foot: Settings, the person signed in (avatar, handle and role, which opens My account) and Sign out

Outside a text field and with no dialog open, `[` hides the sidebar and shows it again. The panel then takes the
room, 8px from the left.

The top strip holds the sidebar’s toggle, whose tooltip names `[`. Then come the breadcrumbs (`breadcrumbs` in
`src/routes.ts`): the group’s heading, the nav item, and the page under it. Examples are Factory › Pipelines,
Jobs › `j_1a2b` and Settings › Integrations › GitHub. Only the steps that are pages link.

### Landing page

Home is the landing page. `#/`, and any address that the app does not know, opens it. Home is where both promises
meet: what waits on you, and what is on the line now. Insights, which was the Dashboard, says how the line has run
over weeks, which no one needs first. A new install opens on Home too, and its Needs you lists what setup lacks.

### Home

Home (`src/home/`) heads its page with the date and both promises in numbers. An example is “3 jobs need you, 4 are
on the line”, or “2 jobs and 1 setup problem need you” when setup has a problem.
`homeJobs` and `homeSections` in `src/home/home.ts` work out every row, and the components only render them. From
the top of the page down:

1. **The composer.** A prompt with the repository, pipeline, harness and model beside it. **Start job** (⌘↵, or
   Ctrl+Enter) sends `CreateJob` and opens the job. It is the page’s only primary button. **Save as automation**
   sends the same fields with `CreateAutomation`, under a name that it suggests from the prompt. The composer shares
   its draft with New job (`new-job/use-job-draft.ts`). A viewer has no composer.
2. **Needs you**, the inbox (`src/inbox.ts`):
   1. For an admin, every setup check that found a problem (`setupProblems` in `src/setup.ts`). That is a required
      step that fails, or a warning such as a pipeline that no online runner can run. An optional feature that is off
      is not a problem. Each item says what the check found and what to do. It links to the page that holds more
      about it (`checkLink` in `src/settings.ts`), and to the guide that fixes it.
   2. Every job paused at a gate, if the person's role can decide gates (admin, member, operator, but not viewer).
      The one that has waited longest is on top. Each has its question, an optional reason, and Approve and Deny.
      These send the same request as the job page.
   3. Every pull request held for a person to merge, for the same roles. That is a job whose pull request is ready
      and does not wait for its checks. Each has the merge gate’s risk and reason, and a link to the pull request. A
      pull request that the merge gate judged also has **Merge**, which opens the merge dialog of the job page. The
      one that has waited longest is on top.
   4. Every job that the person started that failed in the last 7 days, newest first, with the step it stopped at
      and why. Home matches a job’s `created_by` against the GitHub login, or against the token name for a token.
      After a week a failure leaves the inbox. The Failed filter of the Jobs list still has it.
3. **On the line.** Jobs that a runner holds, then those that wait for CI, then those that wait for a runner, the
   oldest first in each. A row says what its job does now. It shows the job's steps as labelled step lamps. These
   come from the job's latest run, and are lit up to the step that its runner reports.
4. **Shipped today.** Jobs that ended well on today’s date, merged or done, the newest first. Each has its pull
   request, run time and spend.

On the line and Shipped today list ten jobs each, and link to Jobs for the rest. A side column holds numbers only.
On a narrow screen it goes under the rest. It shows:

- the runners that hold a job, out of all of them, and any that do not respond
- the last 7 days: merged without a person, success rate, median time to merge, spend
- the three automations that a schedule starts next

The shell loads the inbox and the setup, so the nav count, Needs you and the palette never disagree. The count is in the
attention colours beside the word Home, and the link’s name says it: “Home, 2 waiting on you”.

### Insights

Insights (`src/insights/`) says how the line has run over 7, 30 or 90 days, for every project or for one. It opens
on 30. `insightsView` in `src/insights/insights.ts` works out every number from `GetStats`, and the components only
draw them. From the top of the page down:

1. **Four figures:** jobs finished, success rate, merged without a person and spend. Each says how it moved against
   the days before the range, then what it is made of. A count or a spend moves by a share of itself (“+18%”). A
   share moves by points (“+3 points”). The days before are a second read of twice the range, less the range.
   `GetStats` looks back 90 days at most. So 90 days have nothing to compare with, and the line under the title says
   so.
2. **Runs per day:** a column for each day, 320px tall and as wide as its panel. Failures sit at the foot in the
   `stopped` solid. Runs that succeeded are ink, and today’s are darker. The dates are mono, with today named. The
   plot is one tab stop, and the arrow keys read each day.
3. **Merge gate:** a row for each project with jobs in the range. Its agreement is a Meter over “10 of 12
   verdicts”. Then come how often the gate was too loose and how often it was too strict, in that order. Too loose
   comes first because it says whether auto-merge is safe. An admin also sees whether the project auto-merges, as a
   link to Settings → Projects. That page shows the agreement of the last 30 days beside each switch. When the range
   has no answered verdict, the panel says so in one line.
4. **Harness and model:** how often the steps of each harness and model passed, as a Meter. Then the median that a
   run spent on it, and the median time that a step on it ran.

### Command palette

Open the palette with ⌘K on a Mac, Ctrl+K elsewhere, or the Search button in the sidebar or the phone’s top bar. It
lists these, in this order:

1. gates that wait on you (Enter opens the job at its gate panel)
2. actions (Start a new job, with its `N` shortcut beside it)
3. every page
4. every Settings page that the role can see

Typing also searches the 100 most recently changed jobs by title, ID or repository. A job ID that the palette has not
loaded, such as `j_1a2b`, still offers to open that job.

The palette only goes places. It never decides a gate. A keystroke that lands on the wrong row must not approve
anything. So a person approves or denies a gate on the job page or on Home, where its question and details show.

It is an ARIA combobox over a listbox: ↑ and ↓ move, Enter runs, and Escape closes and gives focus back to whatever
had it. A polite live region says how many results there are.

### Phone

The bottom bar has five items, never more: Home, Jobs, Pipelines, Runners, Insights. The phone’s top bar holds
what the bottom bar has no room for: Search, Settings and Sign out. A phone has no inset panel, because 8px on each
side is room that a phone cannot spare. The page runs edge to edge on the surface between the two bars. The document
scrolls, so the browser can fold its own bars away as you read.

### Job detail

A job reads as runs, then steps, then what the picked step did. Under the title and its facts, the runs column lists
every run, newest first. The latest run and the run whose step is shown are open. They show their steps as a timeline
(state icon, name, agent, time). Each other run is one line that says how it ended. A merge gate run carries that
name.

Linked jobs sit under the runs. These are each job that the page's job started, and the jobs that those started,
indented under the job that started them. Each linked job shows:

- its repository, when it is another one
- its pull request
- how the checks of the pull request stand, as a state icon and words (a failed check first)
- the jobs that it starts later, with what they wait for, or why they will not start

A count such as “2 of 4 merged” sits beside the heading when any of them has a pull request.

Beside the runs, the step panel shows the picked step in these tabs:

- **Log**: what the step printed.
- **Transcript**: on a step that an agent ran, the same log read as the agent's messages. It shows the tool calls:
  the verb, then what the call acted on in mono, and why a call failed under it. It also shows a call that the agent
  kept repeating with the same result, and how the step ended.
- **Changes**: the patch that the run kept when it could not push.
- **Route**: on an agent step of a run whose agent left a `route.json`. It shows the playbook that the agent followed
  and why, the principles that changed a decision and the checks that it ran, as facts ruled off from each other. The
  route belongs to the run. So the tab says so, and every agent step of the run shows the same route. On any other
  step the tab is off.

A tab that the picked step does not have shows its log. Until a person picks a step, the panel shows the step that
runs, that waits on a person, or that stopped the latest run.

A decision comes before both the runs and the panel: a gate to approve, or a pull request held for a person. So on a
phone the decision leads the page, and a pick of a step brings the panel into view. A gate before a trigger step that
reads a file lists every job that an approval starts, before Approve. Each job shows its repository, title, inputs
and its whole prompt in a scrolling well.

A held pull request that the merge gate judged has **Merge**, the panel’s primary button. It opens a dialog that says
why the pull request waits, in Jidoka’s words, beside the merge gate’s verdict. Its **Merge pull request** stays off
until the person has read that reason. When the forge refuses a merge, the dialog stays open with the forge’s reason.

A queued job has **Why it waits** there instead. It has one row for each thing that holds the job back:

- no runner online
- what the closest runner lacks
- its project cap
- busy runners
- a retry's backoff
- a harness's usage limit

A row has the attention lamp when a person has to fix it, and the queued lamp when it clears by itself. Then come
**See runners**, and the time when the job fails if no runner takes it. The Jobs preview shows the same reasons,
smaller. `src/job/runs.ts` holds the pick and the order of the runs.

### Factory

Everything that decides how the work runs sits under Factory. Beside each part sits how well it works, from the last
30 days of `GetStats`. `pipelineRows` and `agentRows` in `src/factory/factory.ts` build every row from the RPCs, and
the pages only render them.

- **Pipelines** is a table: each pipeline's name, its steps as unlit lamps, and its jobs, success rate (done over done
  and failed) and cost per job. When the shipped factory files are out of date, a Notice above the table says so,
  with the command that fixes them. A pipeline's name opens its page.
- **A pipeline's page** names its file, its figures, its steps (kind, and the agent it runs or its command) and what
  else its file says. A step opens a dialog with its script, agents and prompts. **Start a job with it** opens New
  job on that pipeline. A viewer has no such button.
- **Agents** is a table: harness, model, the steps that run each agent and in which pipelines, and how those steps
  went (`model_steps`, matched on step, harness and model).
- **Automations** lists what an automation runs, when, its last job and Run.
- **Evals** opens on the eval that runs, or else on the newest (`src/evals/`). It shows the eval's state and how many
  of its jobs it has replayed. Then a table puts the live factory beside the candidate. It shows the jobs that
  succeeded and the jobs that the merge gate would allow, each out of the replays that ended. It also shows the median
  run time and the spend per job. The table shows the change in neutral ink, because a better or worse figure is not
  a state. Each job sits beside its replay, and both link to their pages. The evals before it follow as Past evals.
  The page asks again every 10 s while an eval runs. `comparisonRows` and `pairs` in `src/evals/evals.ts` work out
  every row.

While the factory directory differs from the live factory, Pipelines, Agents, Automations and Evals open on a panel of
the changes (`FactoryChanges` in `src/factory/factory-changes.tsx`). A pipeline's page does too, while the changes
touch that pipeline. The panel is a draft: the surface with a dashed hairline and no hue, because nothing in it runs
yet. It names the changed files. Then come **View diff**, a dialog with each file's diff from the live factory in
mono, and, for an admin, **Run eval** and **Reload**.

Run eval opens a dialog that names the pipelines that the changes touch. The dialog asks how many of their newest
finished jobs to replay: 20 unless the person changes it, and at most 100. It says that each replay opens a real pull
request, which Jidoka closes when the replay ends.

When files do not load, both buttons are off, and the panel says why, as a Problem. When the changes touch no
pipeline, Run eval is off. A control plane split into roles says to restart it instead. After a reload, a Notice with
its outcome takes the place of the changes. It says what the reload applied, in `done`, or in `attention` when a
setting waits for a restart.

Settings has no factory page.

### Settings

Settings holds what people set rarely, in five pages: **Projects**, **Integrations**, **Team**, **Tokens** and **My
account**. `settingsPages` in `src/settings.ts` lists them, and says which pages only an admin sees: all but My
account. An admin opens Settings on Projects. That is the one page whose settings change in the app and not in
`config.yaml`. Anyone else opens Settings on My account. What setup still needs is not a page of Settings. It waits on
Home, in Needs you.

**Integrations** has a card for each integration: GitHub, Forgejo, Linear, MCP and OpenTelemetry. Each card says what
the integration is and does, and how it stands: Connected, Needs you, or Not set up. Not set up is a neutral badge,
because nothing is wrong. Then comes **Manage**, or **Turn on** when the integration is not set up. `integrations` in
`src/settings/integrations.ts` works out every card from the setup checks and the tokens, and the page only renders
them:

| Integration | How it stands | Manage or Turn on opens |
| --- | --- | --- |
| GitHub | the `GitHub` check | its page, `#/settings/integrations/github` |
| Forgejo | the checks named for a forge's host, not set up with none | the guide to `forges` in `config.yaml` |
| Linear | the `Linear` check | its page, `#/settings/integrations/linear`, which says how to turn it on |
| MCP | connected when an active token has the scope to run or read jobs | Tokens, where a bot gets a token of its own |
| OpenTelemetry | the `OpenTelemetry` check, on with `telemetry.otlp_endpoint` | the guide to job traces |

A page under Integrations keeps Integrations current in the side nav, and its trail runs through it.

### Addresses

Each page has one address: `#/home`, `#/jobs`, `#/jobs/<id>`, `#/new`, `#/pipelines`, `#/pipelines/<name>`,
`#/agents`, `#/automations`, `#/evals`, `#/evals/<name>`, `#/runners`, `#/insights`, `#/settings/<page>` and
`#/settings/integrations/<name>`. `#/new?from=<id>` fills New job from that job, and `#/new?pipeline=<name>` opens
it on a pipeline.

An address that the app does not know opens Home in place. So do `#/inbox`, `#/dashboard` and `#/setup`, which Home
and Insights replaced. Nothing redirects them. `redirectFor` in `src/routes.ts` replaces an address in place, so Back
does not return to it:

- `#/settings` with no page, or a Settings page that the role cannot open, goes to the first page that the role can
  open.
- `#/new` for a viewer goes to `#/jobs`.

`routes.test.ts` holds each of these.

## Primitives

The shared components live in `internal/controlplane/web/src/components/ui/`. Each uses these tokens and nothing
else. The components are Button, IconButton, Input, Textarea, Select, Checkbox, Switch, Field, Badge, StatusBadge,
Panel, Table, TableRowHead, DescriptionList, Dialog, ConfirmInline, Tabs, SegmentedControl, Toolbar and Tooltip.
The others are Skeleton, EmptyState, Figure, ErrorBanner, Notice, Banner, Problem, Stat, StatGrid, Meter, Disclosure,
Code, CodeBlock, CopyButton, TextLink, Progress, StatusIcon, StepLamp, UnlitLamp, PipelineStrip and Avatar.

- Banner is a notice about the whole screen, on the tint of a state. It has a title, then what to do. It says that
  the line has stopped and a person must act, as when runs are queued and no runner is online.
- ConfirmInline takes the focus to its way back when it opens, and Escape cancels it.
- TextLink is a link inside text: ink and underlined, never a hue. When it leaves Jidoka, it has the external icon,
  and “(opens in a new tab)” for a screen reader.
- Progress is a few steps as segments, and the done steps take the `--status-done` solid.
- IconButton with an `href` is a link that looks the same.
- StatusIcon is a state's icon alone in its solid, beside a word that says the state, as in a step row or a gate's
  head.
- StepLamp is a step's state as a lamp. See [Step lamp](#step-lamp).
- PipelineStrip is a pipeline's steps from left to right, in a labelled region that scrolls sideways. PipelineNode is
  one step in it: a glyph in a 16px box, a name, a line of meta and a footer slot. It has edge, dashed and selected
  borders. It is a button when it opens something, and a plain tile when it does not.
- Notice is news that does not stop the page, such as “No runners are online” or a job that no runner can take. It
  takes the tint and icon of the state that it is about, and a screen reader reads it out politely. A load or an
  action that failed is an ErrorBanner.
- Disclosure is a summary that opens. With a `title`, it is a section of the page, such as the revoked tokens on
  Tokens. Without one, its summary is the whole line, such as a job's prompt.
- The `inline` layout of DescriptionList sets each term over its value in a wrapping row, as in the facts under a
  job's title. Its `rows` layout rules each fact off from the next, with a term beside its value (over it on a
  phone). A Settings page of facts uses it, each fact with its hint.
- Problem is one thing set up wrong, said where it shows. It says what is wrong in the text colour and icon of its
  state: `attention` for a branch that no check guards, `stopped` for a repository that Jidoka cannot read. Then it
  has a TextLink to the guide that fixes it.
- CopyButton says "Copied" in a polite live region as well as its label.
- Avatar is a person's picture beside their name. It is square on `--radius-element`, like every control. When the
  person has no picture, it shows their initials on the neutral ground. A screen reader does not see it, because the
  name beside it says who.
- Field adds its hint or error to the control’s own `aria-describedby`, so a select can also point at what it
  chooses. Its `action` sits at the far end of the label's line, such as the "Edited for this run" badge and a reset
  beside a prompt.

Open `#/gallery` in the running app to see every component in every variant. Nothing links there.

Beyond the tables above, the tokens add `--color-scrim` behind a dialog. They also add `--size-dialog`,
`--size-tooltip`, `--size-prose` and `--size-form` (the column that a form page sits in) for widths.

## Icons

Jidoka uses [lucide](https://lucide.dev), which is already a dependency (`lucide-react`).

- Stroke width 1.75 (`--icon-stroke-width`), set once on the provider. So icons sit lighter beside Geist at 13 to
  14px than at lucide's default of 2.
- Sizes:
  - `--size-icon-sm`, 14px, in badges and table rows
  - `--size-icon-md`, 16px, in buttons, nav and inputs
  - `--size-icon-lg`, 20px, in empty states and page heads
- An icon beside a word is `aria-hidden`. An icon-only button has an `aria-label` and a tooltip with the same words.
- Use one icon per meaning across the app. Use the state icons in the palette table only for those states.
- Never use an emoji as an icon, and never use a decorative dot for status.

## Mark

The mark is an andon cord that hangs from its rail: the cord that any worker can pull to stop the line, drawn as a
J. [`design-system/mark.html`](design-system/mark.html) shows its construction, sizes and lockup in both themes.

- It is ink (`currentColor`, so `--color-text-primary`), never a hue, never on a tile, never outlined. This is rule 1.
- The mark has one source: `BrandMark` in `internal/controlplane/web/src/components/ui/brand.tsx`. The same paths are
  in `public/favicon.svg`, which follows `prefers-color-scheme` because a browser tab has no theme of ours. They are
  also in `.github/assets/jidoka-mark-light.svg` and `jidoka-mark-dark.svg`, which the README picks between by theme.
  `src/brand-mark.test.ts` fails when a copy draws a different mark.
- The lockup is the mark at 20px beside "Jidoka" in Geist semibold, gap 8px. The smallest size is 16px.
- The favicon is the one place where the mark shows state. Its handle may take the andon colour of the worst job on
  the line (stopped, then attention, then running). Issue #18 wires that.

## Hairline figures

Use [Hairline](https://www.npmjs.com/package/@lucasmarkes/hairline) figures in two places only: empty states (a
list with nothing in it yet) and sign-in. Never put a figure in these places:

- in a list that shows data
- on a list that a filter or a view has narrowed to nothing (it is not empty, so it says how to widen it instead)
- on a screen that already has a figure
- in a panel, as decoration

Home's Needs you is the one empty state on a screen that can show data elsewhere: nothing that waits on you is the
news that Home exists to give. Use a figure from `@lucasmarkes/hairline` first. Draw a new one with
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

- A page never imports Hairline. It passes `figure="<moment>"` to `EmptyState`. Sign-in renders `Figure` itself.
  Both live in `components/ui/`, and `figure.tsx` holds the table above.
- An empty state with a figure stacks the figure over its words, centred. The figure is 240px wide, with its read-out
  in mono under it (`rest`, or what is under the pointer, such as `slot 3 · 0`). Then come the heading, the text and
  at most one action. Without a figure, an empty state aligns left. Sign-in's figure has no read-out.
- Jidoka's own four live in `components/hairline/`. We drew them for the redesign, because no library figure says an
  andon, a line, a rack or an eval. They run on the library's own drawing kernel. The package does not export that
  kernel, so `kernel.js` is an unchanged copy of it. Its first line is the sha256 of the lines from the second to
  `/* /hairline kernel */`, and the one line after that exports it. `LICENSE` is the library's MIT notice.
  `index.js` mounts a figure the way the package does, and `index.d.ts` types it.
- Every figure has a `label`, its accessible name, and an `intensity` of 0.2. Jidoka's own map it onto their range
  the way the package does. No figure gets `play`, and none plays on its own. So a figure moves only under the
  pointer, and under `prefers-reduced-motion` not even then. The line's belt stands still until the pointer comes.
- The app loads a figure's code the first time the figure shows: Jidoka's own four in one chunk, the library's in
  another. Until the code arrives, the figure holds its 5:4 box. If the code fails to load, the empty state keeps its
  words.
- `styles.css` maps `--hairline-plate` to `--color-background-surface`, `--hairline-hi` to `--color-text-secondary`,
  `--hairline-edge` to `--color-border-control`, `--hairline-mid` to `--color-border-strong` and `--hairline-lo` to
  `--color-border-subtle`, so a figure follows dark and light. The plate must be the colour that the figure sits on.
  An empty state's figure sits on a surface, the default. Sign-in's figure sits on the page, so it passes
  `ground="body"`.

## Voice

- **Sentence case everywhere**: page titles, buttons, table heads, nav, badges. "Pull request", not "Pull Request" or "PULL REQUEST".
- **Buttons are a verb and its object**: "Start job", "Retry step", "Cancel job", "Approve". Never "Submit", "OK", "Yes". A destructive button says what it destroys: "Revoke token".
- **States are words, not verbs**: "Failed", "Needs you", "Running". Not “Failing…” or “Is running”.
- **Errors** say what broke and what to do: "Couldn’t reach the runner. It last checked in 4m ago. Check the runner’s logs, then retry."
- **Empty states** follow one pattern: what belongs here, then the one action that fills it. "No jobs yet. Start one from an issue, or with New job." plus a single button. No "Nothing to see here", no exclamation marks.
- Use typographic quotes and apostrophes (’ “ ”). Use no em or en dashes in copy: use a comma, a colon, a full stop or parentheses. Do not join meta strings with middle dots: give each fact its own column or line.
- Labels, buttons, badges, table heads and one-sentence captions end without a full stop. Only text of two or more sentences keeps its full stops.
- Write numbers as digits. Write relative times as "9m ago", "2h ago" or "just now", and put the full timestamp in a `title` or tooltip.

## Hallmark rules

Hallmark's Floor binds every screen, as `--scope app` applies it. App scope skips the Floor rules that are only for
pages: a hero above the fold, about 80 words a screen, a capped container. Everything else holds:

- every colour and font through a token
- no `transition: all`
- `overflow-x: clip` on `html` and `body`
- `:focus-visible` on every control
- a `prefers-reduced-motion` fallback
- no invented figures
- no tracked-caps or uppercase labels
- no middle-dot strings or decorative status dots
- no card in a card
- no emoji icons

Issue #17 and every screen issue must run this exact check, from the repo root, with the dev server running:

```sh
node <hallmark-skill-dir>/scripts/sloplint.mjs internal/controlplane/web/src \
  --genre modern-minimal --scope app --render --url http://localhost:<port>/<route>
```

`--render` needs `puppeteer-core` and Chrome. If puppeteer-core is not installed, put it in a scratch directory
(`PUPPETEER_SKIP_DOWNLOAD=1 npm i puppeteer-core`) and point `HALLMARK_PUPPETEER` at that directory. The linter
writes screenshots to `.hallmark/`, which git ignores. Fix every `FAIL`. Fix or waive every `REFLEX`. Put a waiver in
the stylesheet's stamp, in the form `/* Hallmark · waive <gate> · <evidence> · <reason> */`. The stamp is the first
comment in `styles.css`.

Jidoka overrules these Reflex rules and Hallmark defaults, on the record:

| Rule | What Hallmark says | What Jidoka does, and why |
| --- | --- | --- |
| Body size (`craft.md` § 1) | body text 16px or more | Body is 14px (`--text-base`) and table cells 13px. An operator console shows forty rows at once. At 16px the jobs list loses a third of its rows above the fold. Line heights stay at 20px so that the text stays legible. |
| 64, mono label voice | labels never in mono | Step names (`checkout`, `implement`), model IDs and pipeline IDs stay in mono. They are identifiers that people type in config and match in logs, not labels. Real labels ("Repository", "Started by") are in Geist. Waive per selector with this reason. |
| Familiar face (`fonts.md`) | a custom run picks a display face no theme uses | One family, Geist, at every size. App scope allows a familiar sans. A display face on data would fight the density. |
| F24, hairline under a soft shadow | pick one, edge or shadow | In light, panels and overlays keep both: a white panel on a light ground needs the hairline for its edge and the soft shadow to sit above the page. In dark, a panel has the hairline and a top-lit edge, and an overlay adds a shadow. |

## Astryx mapping

[Astryx](https://astryx.atmeta.com/) is the reference for token structure, component coverage and density. Jidoka
borrows its structure, not its look, and does not depend on it. Where Tailwind v4 already has a namespace that the
app uses, Tailwind's name wins.

| Astryx | Jidoka | Note |
| --- | --- | --- |
| `--color-background-*`, `--color-text-*`, `--color-border-control` | adopted | `body`, `surface`, `overlay`, plus `sunken` and `hover`. Text: `primary`, `secondary`, `tertiary` |
| `--color-accent`, `--color-on-accent` | adopted | the accent is the ink, not a hue |
| `--color-<status>`, `--color-<status>-muted`, `--color-text-<status>` (info, success, warning, error) | renamed to `--status-<state>`, `-tint`, `-fg` | six job states named by meaning, not four generic tones. One prefix, so that a state is one search |
| named hues, syntax colours, data-viz ramps | skipped | no hue outside the andon. Logs are plain mono. A chart series takes a `--status-*` solid only when it is a state (a run that failed), and otherwise a neutral step of ink |
| `--spacing-*` (4px base) | adopted | integer steps only, no `0-5` or `1-5` |
| `--size-element-sm/md/lg` (28/32/36) | adopted | plus `--size-row-*` and `--size-hit-target`, which Astryx does not have |
| `--radius-none/inner/element/container` | adopted, smaller | 0, 2, 6, 12px instead of 0, 8, 12, 16 |
| `--radius-page`, `--radius-chat`, `--radius-full` | skipped | no pills, no chat |
| `--shadow-low/med` | adopted | `--shadow-high` and the inset state rings skipped |
| `--focus-outline-*` | adopted (`--focus-outline-color`) | width 2px, offset 2px, fixed in CSS |
| `--duration-*`, `--ease-*` | renamed steps, adopted easing names | `fast`, `medium`, `slow` are 80, 160, 240ms, shorter than Astryx's 175 to 975. `spin` added |
| `--font-family-*`, `--font-size-*`, `--font-weight-*` | renamed to Tailwind's `--font-sans/mono`, `--text-*`, and `--weight-*` | the app's `@theme` uses Tailwind names. Weights avoid `--font-` for sloplint |
| Components: Button, Icon Button, Dropdown Menu, Segmented Control, Toolbar | adopt | Segmented Control for the jobs filters |
| Badge, Banner, Skeleton, Spinner, Empty State, Toast, Tooltip | adopt | Badge is the andon badge. Spinner only inside a running badge |
| Table, List, Metadata List, Tab List, Breadcrumbs, Side Nav, Top Nav | adopt | Metadata List for the facts under a job title |
| Text Input, Text Area, Selector, Checkbox Input, Switch, Field | adopt | |
| Code, Code Block, Kbd, Timestamp, Timer | adopt | Timer for a running job's elapsed time |
| Dialog, Alert Dialog, Popover, Command Palette, Drawer | adopt, sparingly | a dialog is the last answer, after inline editing |
| Status Dot | skip | Hallmark Floor 10: status is an icon and a word |
| Chat components, Carousel, Lightbox, Bottom Sheet, Rich Text Editor, Calendar | skip | nothing in Jidoka needs them |

## Do and don't

These rows come from the Hallmark audit of `internal/controlplane/web` (21 Floor failures, 253 Reflex findings, 21
warnings before this change). Line numbers are as of commit `7341e5c`.

**Keep.** The status pill already pairs an icon with a word (`display.jsx:6`). Times use tabular figures
(`styles.css:74`). Every data region has a skeleton (`styles.css:958`). The page frame that aligns left works.

| Don't | Do |
| --- | --- |
| Uppercase, tracked labels and table heads (`.label`, `.jobs th`, `.data-table th`: `styles.css:134`, `:166`, `:928`) | `--text-xs`, Geist 500, `--color-text-secondary`, sentence case |
| Raw `rgb()` in rules (`styles.css:85`, `:92`, `:217`, `:888`) and `rgba` in a Tailwind class (`components/ui/button.jsx:10`) | a token from `tokens.css`, every time |
| An indigo primary and a blue active-nav icon (`styles.css:46`, `:96`) that mean nothing | the ink accent. The current nav item is `--color-background-hover` and weight 500 |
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
