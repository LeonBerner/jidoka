# Jidoka design system

The design system is the look of Jidoka's web app, which we call Ledger, and the rules that keep it.
Every frontend change in `internal/controlplane/web` builds against it. In Ledger only state has
colour, so a failed job is the first thing that an operator sees. The values live in
[`design-system/tokens.css`](design-system/tokens.css). The one-page mock in
[`design-system/index.html`](design-system/index.html) shows them in light and dark. The public site
has the same look at a larger scale, and [Public site](#public-site) has its rules.

## Build a screen

1. Build the screen from the [primitives](#primitives) in
   `internal/controlplane/web/src/components/ui/`.
2. Take every colour, size, radius, duration and font from a token in `tokens.css`.
3. Give colour only to a state, as the [three rules](#the-three-rules) say.
4. Write the copy by the [voice](#voice) rules.
5. Start the dev server, and run sloplint from the root of the repository:

   ```sh
   node <hallmark-skill-dir>/scripts/sloplint.mjs internal/controlplane/web/src \
     --genre modern-minimal --scope app --render --url http://localhost:<port>/<route>
   ```

   Issue #17 and every screen issue must run this exact check. The linter writes screenshots to
   `.hallmark/`, which git ignores.
6. Fix every `FAIL`.
7. Fix or waive every `REFLEX`. Put a waiver in the stamp of the stylesheet, in the form
   `/* Hallmark · waive <gate> · <evidence> · <reason> */`. The stamp is the first comment in
   `styles.css`.
8. Run the browser gate, as [Development](development.md#check-the-web-apps-screens) says.

`--render` needs `puppeteer-core` and Chrome. If puppeteer-core is not installed, put it in a
scratch directory (`PUPPETEER_SKIP_DOWNLOAD=1 npm i puppeteer-core`). Then point
`HALLMARK_PUPPETEER` at that directory.

## Change a token

1. Change the value in [`design-system/tokens.css`](design-system/tokens.css).
2. Run the web app's unit tests. `internal/controlplane/web/src/design-tokens.test.ts` holds every
   colour pair on this page to WCAG AA, and tells you whether the new value still passes.
3. Open [`design-system/index.html`](design-system/index.html) in a browser, and look at the value
   in light and dark.
4. Change the tables on this page to match.

## Add an empty-state figure

1. Pick a figure from `@lucasmarkes/hairline` that fits the moment.
2. If no library figure fits, draw a new one with `/hairline-create`, and say why in the PR.
3. Add a row for the moment to the table in `figure.tsx`, and to [Figures](#hairline-figures).
4. Pass `figure="<moment>"` to `EmptyState`.

[Hairline figures](#hairline-figures) says where a figure can go.

## The three rules

- **A hue never decorates.** No coloured brand mark, no accent links, no coloured "Admin" or
  "Default" badge.
- **A state is never colour alone.** Each badge is an icon and a word, and the icon differs for each
  state. A step lamp, which is colour alone, always carries the word of its state for a screen
  reader.
- **Nothing animates except a running job.**

[The idea](#the-idea) says why.

## Colour

### Andon status palette

Each state has one family of tokens, named by its meaning. The family has three tokens:

| Token | Name | Use | Contrast |
| --- | --- | --- | --- |
| `--status-<state>` | Solid | icons that stand alone on a surface, step lamps, progress bars, chart marks | At least 3:1 on every ground |
| `--status-<state>-tint` | Tint | the ground of a badge: the solid at 9 to 22% alpha | none, it takes the tone of the surface under it |
| `--status-<state>-fg` | Text | the word and icon of a badge, and status text on any surface | At least 4.5:1 on its tint over every ground, and on every ground |

A badge sits on any surface, a hovered row included, because its tint is translucent. Solid is never
under text, and text never takes the solid colour.

| State | Means | Icon (lucide) | Light solid / tint / text | Dark solid / tint / text |
| --- | --- | --- | --- | --- |
| `stopped` | Failed. The line waits for someone to look. | `octagon-x` | `oklch(0.56 0.19 27)` / `oklch(0.56 0.19 27 / 0.09)` / `oklch(0.48 0.16 27)` | `oklch(0.64 0.19 27)` / `oklch(0.64 0.19 27 / 0.16)` / `oklch(0.8 0.11 27)` |
| `attention` | Waiting on a person: a gate, an approval, a review. | `hand` | `oklch(0.62 0.14 60)` / `oklch(0.8 0.15 85 / 0.22)` / `oklch(0.46 0.1 62)` | `oklch(0.82 0.16 85)` / `oklch(0.82 0.16 85 / 0.14)` / `oklch(0.87 0.13 88)` |
| `running` | A runner holds the job, or it waits for CI. | `loader-circle`, spinning | `oklch(0.58 0.13 240)` / `oklch(0.58 0.13 240 / 0.09)` / `oklch(0.47 0.12 245)` | `oklch(0.7 0.13 235)` / `oklch(0.7 0.13 235 / 0.16)` / `oklch(0.82 0.09 235)` |
| `queued` | Accepted, no runner yet. A step's lamp stays dark. | `clock-3` | `oklch(0.6 0.01 265)` / `oklch(0.6 0.01 265 / 0.1)` / `oklch(0.45 0.015 265)` | `oklch(0.62 0.012 265)` / `oklch(0.62 0.012 265 / 0.16)` / `oklch(0.8 0.012 265)` |
| `done` | Finished. A merged pull request is done too. | `check`, or `git-merge` when merged | `oklch(0.58 0.15 150)` / `oklch(0.58 0.15 150 / 0.1)` / `oklch(0.43 0.11 150)` | `oklch(0.7 0.15 150)` / `oklch(0.7 0.15 150 / 0.14)` / `oklch(0.82 0.12 150)` |
| `cancelled` | Stopped on purpose. Nothing to fix. | `ban` | `oklch(0.6 0.006 265)` / `oklch(0.6 0.006 265 / 0.1)` / `oklch(0.48 0.01 265)` | `oklch(0.56 0.01 265)` / `oklch(0.56 0.01 265 / 0.16)` / `oklch(0.72 0.01 265)` |

`queued` and `cancelled` are both grey on purpose, because neither needs anyone. Their icon and word
tell them apart.

### UI states

The UI states in `jobs.js` (`jobState`) and elsewhere map onto the palette as below. `job/states.js`
holds the job and step rows as `jobAndon` and `stepAndon`.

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
| Step `sent_back`, and the run that it ended | `cancelled` | Sent back, with `undo-2` |
| Runner busy / online / not responding | `running` / `done` / `stopped` | Busy (holds a job) / Online / Not responding |
| PR open / merged / closed unmerged | neutral / `done` / `cancelled` | Open / Merged / Closed |
| Merge-gate risk low, medium / high | neutral / `attention` | Low risk, Medium risk / High risk |

A **neutral badge** is the badge for anything that is not a state, such as a role, "Default",
"Overridden", "You", "Required" or a pipeline name. It has a `--color-background-hover` ground and
`--color-text-secondary` text. It never takes a status hue.

### Surfaces, ink and hairlines

Neutrals sit at hue 265, a blue-grey that reads as ink rather than steel. Light is the reference
theme and applies under `:root` and `[data-theme="light"]`. Dark applies under
`[data-theme="dark"]`. The app follows `prefers-color-scheme`, and there is no picker.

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

The four surfaces are opaque: sunken, body, surface and overlay. Hover and the two hairlines are the
text colour at low alpha. A hovered row, a divider or a neutral badge therefore reads the same on
any surface:

| Token | Light alpha | Dark alpha |
| --- | --- | --- |
| hover | 4.5% | 5.5% |
| `subtle` | 9% | 9% |
| `strong` | 16% | 16% |

The control border stays opaque, because the edge of an input must reach 3:1 on its own.

The accent is ink, not a hue. A primary button is the text colour with the ground colour on it, in
both themes.

The tokens also add `--color-scrim`, behind a dialog.

### Elevation

| Theme | Panel | Overlay |
| --- | --- | --- |
| Light | white on the ground, with a hairline and `--shadow-low`: two soft layers of ink at 4% (`0 1px 1px`, `0 2px 6px`) | adds `--shadow-med` (`0 18px 44px`, ink at 16%) |
| Dark | each step up is lighter, and `--shadow-low` is a top-lit edge (`inset 0 1px 0`, white at 4%) | adds `--shadow-med` (`0 16px 40px`, black at 45%) |

Never put a card inside a card. A panel inside a panel becomes a section of it, with a divider.

### Contrast

| Token | Minimum contrast |
| --- | --- |
| Every text token | 4.5:1 on every ground |
| Every status text | 4.5:1 on every ground, and on its tint over every ground |
| Focus, the control border, the accent and each status solid | 3:1 on every ground |

A ground is one of the four surfaces, or the hover colour over one of them. `design-tokens.test.ts`
lays each translucent colour over what it sits on in gamma-encoded sRGB, the way a browser blends
it, and then measures.

## Type

| Role | Face | Why |
| --- | --- | --- |
| UI | Geist (400 and 500, and 600 for rare emphasis) | A quiet grotesque drawn for interfaces: open shapes at 12 to 14px, true tabular figures, and one variable file for every weight. It replaces IBM Plex Sans, whose machined feel suited the old steel look but not Ledger's lighter page. It is still not Inter, which Hallmark bans as a default because every generated app ships it. OFL, on Fontsource (`@fontsource-variable/geist`). |
| Mono | Geist Mono (400, 500) | Logs, job IDs, SHAs, PR numbers, durations, step names, model IDs, inline code, step lamp labels. It was drawn with Geist, so the two sit on one baseline at one size without nudging (`@fontsource-variable/geist-mono`). |

The scale has five sizes, against a 16px root:

| Token | Size / line height | Use |
| --- | --- | --- |
| `--text-xs` | 12 / 16 | table heads, badges, meta, timestamps, step lamp labels |
| `--text-sm` | 13 / 20 | table cells, logs, secondary text |
| `--text-base` | 14 / 20 | body, controls, nav |
| `--text-md` | 16 / 24 | section heads (`h2`), dialog titles |
| `--text-lg` | 24 / 32 | page titles (`h1`), the job title on Job detail, a figure's number |

| Token | Weight | Use |
| --- | --- | --- |
| `--weight-normal` | 400 | body |
| `--weight-medium` | 500 | headings, and emphasis in a row, such as the job title |
| `--weight-semibold` | 600 | rare emphasis only: the wordmark, the title of a banner, a `strong` inside a sentence |

Use Tailwind's `font-medium` and `font-semibold` utilities, or `var(--weight-*)`. The tokens follow
the namespace of Tailwind v4, which the `@theme` block of the app already uses: `--font-sans`,
`--font-mono`, `--text-<step>` and `--text-<step>--line-height`. The names of the weights do not
start with `--font-weight-`, because sloplint counts every `--font-*` token as a family and fails
the build at five.

- Headings are 500, one colour (`--color-text-primary`), sentence case, `text-wrap: balance`. Size
  carries the hierarchy, not weight.
- Numbers that line up, such as durations, counts, costs and times, use
  `font-variant-numeric: tabular-nums`.
- Do not add letter-spacing to text under 16px.
- Do not transform text to uppercase.

## Space, shape and density

### Spacing

Spacing is a 4px grid: `--spacing-1` 4px, `-2` 8px, `-3` 12px, `-4` 16px, `-5` 20px, `-6` 24px, `-8`
32px, `-10` 40px, `-12` 48px. Nothing goes between the steps: no 7px, 9px or 13px.

| Place | Spacing |
| --- | --- |
| Page padding | `--spacing-6` top, `--spacing-8` sides on desktop, `--spacing-4` under 48rem |
| Between blocks on a page | `--spacing-6` |
| Inside a panel | `--spacing-4` padding, `--spacing-3` between rows of fields |
| Table cells | `--spacing-3` horizontal, no vertical padding (the row height sets it) |

### Radius

Radius is soft on controls, softer on panels, and square on the small marks:

| Token | Value | Use |
| --- | --- | --- |
| `--radius-none` | 0 | table rows, anything flush inside a container |
| `--radius-inner` | 2px | badges, `kbd`, inline code, the step lamp |
| `--radius-element` | 6px | buttons, inputs, menu items, pipeline nodes |
| `--radius-container` | 12px | panels, tables, dialogs, popovers |

Do not use a pill radius. A status badge is a 2px tag, not a capsule.

### Density

Density is the design. The heights are fixed, so that rows line up:

| Token | Height | Use |
| --- | --- | --- |
| `--size-row-compact` | 28px | step rows and log lines inside a job |
| `--size-row-default` | 44px | job rows, settings rows |
| `--size-row-touch` | 48px | any list under 48rem wide |
| `--size-element-sm` | 28px | buttons and inputs inside a row or toolbar |
| `--size-element-md` | 32px | the default button and input |
| `--size-element-lg` | 36px | the one primary action on a form page |
| `--size-hit-target` | 44px | the minimum touch target. Extend it with padding or a pseudo-element, not a bigger box |

- Table heads are 32px.
- Under 40rem, a job row keeps only state, title and updated. The rest moves to Job detail.
- Tables beat cards: a list of things with the same fields is a table.

### Width

Lists, tables and logs run the full width of the page, so a long job title or log line has room. A
page that a person reads from top to bottom has a cap of `--size-page` (1280px). It sits in the
centre, never pinned to one side, and its root is `mx-auto w-full max-w-(--size-page)`.

| Width | Pages |
| --- | --- |
| Capped at `--size-page` | Home, Insights, Pipelines, Agents, Evals and Settings |
| Full width, because they hold lists, tables and logs | Jobs, Runners, Automations and the page of a job |

Inside either, a form keeps `--size-form`, the column that a form page sits in, and prose keeps
`--size-prose`. The tokens also add `--size-dialog` and `--size-tooltip`. `e2e/layout.spec.js` holds
the rule at 1920px.

## Step lamp

The step lamp is the one signature detail of Ledger. `StepLamp` in `components/ui/step-lamp.tsx` is
an 8px square with 2px corners (`--radius-inner`):

| Look | When | Drawn as |
| --- | --- | --- |
| Lit | the step has a state | the solid of the step's state (`--status-<state>`) |
| Dark | the step is `queued`, planned but not run yet | no fill, a hairline outline in `--color-border-strong` |
| Labelled | optional | the step's name beside it in 12px Geist Mono, gap 8px |

The label takes the text colour of the state for `stopped`, `attention` and `running`. It takes
`--color-text-secondary` for `done`, and `--color-text-tertiary` for `queued` and `cancelled`.

A lamp is colour alone, so it always carries the word of its state for a screen reader. The word is
`andon` in `status.ts`, and it comes after the label when there is one. A lamp never blinks or
pulses.

Use the lamp wherever the steps of a job appear as a row of states:

- each linked job under the runs of a job
- each job on the line of Home, labelled
- each live job in the Jobs list

A step on the timeline of a run keeps its state icon. That is where a person reads what each step
did, and the shape of the icon tells the states apart without colour.

The step of a pipeline has no state until a job runs it. Pipelines therefore draws each step as an
`UnlitLamp`: dark, with its name beside it. The outline of a gate is in the `--status-attention`
solid, because a gate will stop the job for a person. To a screen reader, an unlit lamp says only
“gate”, and never the word of a state.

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

- Animate only `color`, `background-color`, `border-color`, `opacity` and `transform`. Never use
  `transition: all`, and never animate width, height, top or left.
- The running icon is the only motion that loops. A stopped job never blinks or pulses. The colour
  and the icon are enough, and flashing is an accessibility hazard.
- New log lines and new rows appear without animation.
- Do not reveal on scroll, and do not choreograph a load.
- Under `prefers-reduced-motion: reduce`, every transition and animation drops to 0.01ms. The
  running icon stands still (the word still says Running), and scrolling is instant.

## Icons

Jidoka uses [lucide](https://lucide.dev), which is already a dependency (`lucide-react`).

| Token | Size | Use |
| --- | --- | --- |
| `--icon-stroke-width` | 1.75 | every icon, set once on the provider |
| `--size-icon-sm` | 14px | badges and table rows |
| `--size-icon-md` | 16px | buttons, nav and inputs |
| `--size-icon-lg` | 20px | empty states and page heads |

- At a stroke width of 1.75, icons sit lighter beside Geist at 13 to 14px than at the default of
  lucide, which is 2.
- An icon beside a word is `aria-hidden`. An icon-only button has an `aria-label` and a tooltip with
  the same words.
- Use one icon for each meaning across the app. Use the state icons in the palette table only for
  those states.
- Never use an emoji as an icon, and never use a decorative dot for status.

## Mark

The mark is an andon cord that hangs from its rail, drawn as a J. Any worker can pull the cord to
stop the line. [`design-system/mark.html`](design-system/mark.html) shows its construction, sizes
and lockup in both themes.

- **Colour.** It is ink (`currentColor`, so `--color-text-primary`), never a hue, never on a tile,
  never outlined. This is the first of the [three rules](#the-three-rules).
- **Source.** The mark has one source: `BrandMark` in
  `internal/controlplane/web/src/components/ui/brand.tsx`.
- **Copies.** The same paths are in `public/favicon.svg`, which follows `prefers-color-scheme`
  because a browser tab has no theme of ours. They are also in
  `.github/assets/jidoka-mark-light.svg` and `jidoka-mark-dark.svg`, which the README picks between
  by theme. `site/public/favicon.svg` is the copy of the public site. `src/brand-mark.test.ts` fails
  when a copy draws a different mark.
- **Lockup.** The lockup is the mark at 20px beside "Jidoka" in Geist semibold, gap 8px. The
  smallest size is 16px.
- **Favicon.** In the app, the favicon is the one place where the mark shows state. Its handle may
  take the andon colour of the worst job on the line (stopped, then attention, then running). Issue
  #18 wires that. On the landing page of the [public site](#public-site), the cord shows state too.

## Hairline figures

Use [Hairline](https://www.npmjs.com/package/@lucasmarkes/hairline) figures in two places only:
empty states (a list with nothing in it yet) and sign-in. Never put a figure in these places:

- in a list that shows data
- on a list that a filter or a view narrowed to nothing (it is not empty, so it says how to
  widen it instead)
- on a screen that already has a figure
- in a panel, as decoration

Home's Needs you is the one empty state on a screen that can show data elsewhere. Nothing that waits
on you is the news that Home exists to give. The mock for this page has no figure, because none of
what it shows is an empty state.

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

- **Use.** A page never imports Hairline. It passes `figure="<moment>"` to `EmptyState`. Sign-in
  renders `Figure` itself. Both live in `components/ui/`, and `figure.tsx` holds the table above.
- **Layout.** An empty state with a figure stacks the figure over its words, centred. The figure is
  240px wide, with its read-out in mono under it (`rest`, or what is under the pointer, such as
  `slot 3 · 0`). Then come the heading, the text and at most one action. Without a figure, an empty
  state aligns left. The figure of sign-in has no read-out.
- **Motion.** Every figure has a `label`, its accessible name, and an `intensity` of 0.2. No figure
  gets `play`, and none plays on its own. A figure moves only under the pointer, and under
  `prefers-reduced-motion` not even then. The belt of the line stands still until the pointer comes.
- **Loading.** The app loads the code of a figure the first time the figure shows. Jidoka's own four
  load in one chunk, and the figures of the library in another. Until the code arrives, the figure
  holds its 5:4 box. If the code fails to load, the empty state keeps its words.
- **Colour.** `styles.css` maps `--hairline-plate` to `--color-background-surface`, `--hairline-hi`
  to `--color-text-secondary`, `--hairline-edge` to `--color-border-control`, `--hairline-mid` to
  `--color-border-strong` and `--hairline-lo` to `--color-border-subtle`. A figure therefore follows
  dark and light. The plate must be the colour that the figure sits on.
- **Ground.** The figure of an empty state sits on a surface, the default. The figure of sign-in
  sits on the page, so it passes `ground="body"`.

## Primitives

The shared components live in `internal/controlplane/web/src/components/ui/`. Each uses these tokens
and nothing else:

- Button, IconButton, Input, Textarea, Select, Checkbox, Switch, Field
- Badge, StatusBadge, StatusIcon, StepLamp, UnlitLamp, Avatar
- Panel, Table, TableRowHead, DescriptionList, Disclosure, Tabs, SegmentedControl, Toolbar
- Dialog, ConfirmInline, Tooltip
- Skeleton, EmptyState, Figure, ErrorBanner, Notice, Banner, Problem
- Stat, StatGrid, Meter, Progress, PipelineStrip
- Code, CodeBlock, CopyButton, TextLink

Open `#/gallery` in the running app to see every component in every variant. Nothing links there.

| Component | What it is |
| --- | --- |
| Avatar | The picture of a person beside their name. It is square on `--radius-element`, like every control. When the person has no picture, it shows their initials on the neutral ground. A screen reader does not see it, because the name beside it says who. |
| Banner | A notice about the whole screen, on the tint of a state, with a title and then what to do. It says that the line stopped and a person must act, as when runs are queued and no runner is online. |
| ConfirmInline | It takes the focus to its way back when it opens, and Escape cancels it. |
| CopyButton | It says "Copied" in a polite live region as well as its label. |
| DescriptionList | The `inline` layout sets each term over its value in a wrapping row, as in the facts under the title of a job. The `rows` layout rules each fact off from the next, with a term beside its value (over it on a phone). A Settings page of facts uses `rows`, each fact with its hint. |
| Disclosure | A summary that opens. With a `title`, it is a section of the page, such as the revoked tokens on Tokens. Without one, its summary is the whole line, such as the prompt of a job. |
| Field | It adds its hint or error to the control's own `aria-describedby`, so a select can also point at what it chooses. Its `action` sits at the far end of the line of the label, such as the "Edited for this run" badge and a reset beside a prompt. |
| IconButton | With an `href`, it is a link that looks the same. |
| Notice | News that does not stop the page, such as "No runners are online" or a job that no runner can take. It takes the tint and icon of the state that it is about, and a screen reader reads it out politely. A load or an action that failed is an ErrorBanner. |
| PipelineStrip | The steps of a pipeline from left to right, in a labelled region that scrolls sideways. PipelineNode is one step in it: a glyph in a 16px box, a name, a line of meta and a footer slot. It has edge, dashed and selected borders. It is a button when it opens something, and a plain tile when it does not. |
| Problem | One thing set up wrong, said where it shows. It says what is wrong in the text colour and icon of its state. `attention` is for a branch that no check guards, and `stopped` for a repository that Jidoka cannot read. Then it has a TextLink to the guide that fixes it. |
| Progress | A few steps as segments. The done steps take the `--status-done` solid. |
| StatusIcon | The icon of a state alone in its solid, beside a word that says the state, as in a step row or the head of a gate. |
| StepLamp | The state of a step as a lamp. See [Step lamp](#step-lamp). |
| TextLink | A link inside text: ink and underlined, never a hue. When it leaves Jidoka, it has the external icon, and "(opens in a new tab)" for a screen reader. |

## Voice

These rules apply to the text of the web app. Text in the web app can use contractions.

- **Sentence case everywhere**: page titles, buttons, table heads, nav, badges. "Pull request", not
  "Pull Request" or "PULL REQUEST".
- **Buttons are a verb and its object**: "Start job", "Retry step", "Cancel job", "Approve". Never
  "Submit", "OK", "Yes". A destructive button says what it destroys: "Revoke token".
- **States are words, not verbs**: "Failed", "Needs you", "Running". Not “Failing…” or “Is running”.
- **Errors** say what broke and what to do:
  "Couldn’t reach the runner. It last checked in 4m ago. Check the runner’s logs, then retry."
- **Empty states** follow one pattern: what belongs here, then the one action that fills it.
  "No jobs yet. Start one from an issue, or with New job." plus a single button. No
  "Nothing to see here", no exclamation marks.
- **Punctuation.** Use typographic quotes and apostrophes (’ “ ”). Use no em or en dashes in copy.
  Use a comma, a colon, a full stop or parentheses. Do not join meta strings with middle dots. Give
  each fact its own column or line.
- **Full stops.** Labels, buttons, badges, table heads and one-sentence captions end without a full
  stop. Only text of two or more sentences keeps its full stops.
- **Numbers and times.** Write numbers as digits. Write relative times as "9m ago", "2h ago" or
  "just now", and put the full timestamp in a `title` or tooltip.

## Information architecture

Jidoka promises two things: you can see what runs, and you can see what waits on a
person. Both are one click or one keystroke from any page.

### Navigation

The primary nav has three groups and Settings apart:

| Group | Pages, in order | Why there |
| --- | --- | --- |
| Work, with no heading | Home, Jobs | What waits on you, then every job. You come here to act. |
| Factory | Pipelines, Agents, Automations, Evals | How the work runs, what starts it, and how you try a change to it on past jobs before you reload it. You change these, you do not watch them. |
| Operate | Runners, Insights | What runs the jobs, and how the line ran over days and weeks. |
| Settings | Settings, at the foot | Five pages, four of them for admins only. People visit it and do not watch it, so it leaves the main list. |

`navigation` in `src/routes.ts` is the one list. The sidebar, the phone bar, the command palette and
the breadcrumbs all read it. `groupHeadings` names the groups that have a heading, in sentence case.
The current item is `--color-background-hover` and weight 500, never a hue.

### Shell

The sidebar and a slim top strip share the sunken ground, with no rule between them. The page sits
on one raised panel (`--color-background-surface`, a hairline, `--radius-container` and
`--shadow-low`). The panel is inset 8px from the strip, the right edge and the bottom. On a desk the
shell holds still, and the page scrolls inside its panel. The panel goes back to its top when the
address changes. The own panels of each screen still sit on that panel until its redesign (#278 to
#284) makes them sections of it.

The sidebar holds these items, from top to bottom:

- the workspace
- the mark and "Jidoka", which opens Home
- New job with its `N` key (not for a viewer), beside Search with ⌘K
- the groups
- at its foot: Settings, the person signed in (avatar, handle and role, which opens My account) and
  Sign out

Outside a text field and with no dialog open, `[` hides the sidebar and shows it again. The panel
then takes the room, 8px from the left.

The top strip holds the toggle of the sidebar, whose tooltip names `[`. Then come the breadcrumbs
(`breadcrumbs` in `src/routes.ts`): the heading of the group, the nav item, and the page under it.
Examples are Factory › Pipelines, Jobs › `j_1a2b` and Settings › Integrations › GitHub. Only the
steps that are pages link.

### Landing page

Home is the landing page. `#/`, and any address that the app does not know, opens it. Home is where
both promises meet: what waits on you, and what is on the line now. Insights, which was the
Dashboard, says how the line ran over weeks, which no one needs first. A new install opens on
Home too, and its Needs you lists what setup lacks.

### Home

Home (`src/home/`) heads its page with the date and both promises in numbers. An example is
“3 jobs need you, 4 are on the line”. When setup has a problem, an example is
“2 jobs and 1 setup problem need you”. `homeJobs` and `homeSections` in `src/home/home.ts` work out
every row, and the components only render them.

The page has four parts, from the top down:

| Part | What it holds |
| --- | --- |
| The composer | A prompt with the repository, pipeline, harness and model beside it. A viewer has no composer. |
| Needs you | The inbox (`src/inbox.ts`), in the order below. |
| On the line | Jobs that a runner holds, then those that wait for CI, then those that wait for a runner, the oldest first in each. |
| Shipped today | Jobs that ended well on today's date, merged or done, the newest first. Each has its pull request, run time and spend. |

The composer has two buttons:

- **Start job** (⌘↵, or Ctrl+Enter) sends `CreateJob` and opens the job. It is the only primary
  button of the page.
- **Save as automation** sends the same fields with `CreateAutomation`, under a name that it
  suggests from the prompt.

The composer shares its draft with New job (`new-job/use-job-draft.ts`).

Needs you lists these items, in this order:

- **Setup problems.** For an admin, every setup check that found a problem (`setupProblems` in
  `src/setup.ts`). A problem is a required step that fails, or a warning such as a pipeline that no
  online runner can run. An optional feature that is off is not a problem. Each item says what the
  check found and what to do. It links to the page that holds more about it (`checkLink` in
  `src/settings.ts`), and to the guide that fixes it.
- **Gates.** Every job paused at a gate, if the role of the person can decide gates (admin, member,
  operator, but not viewer). The one that waited longest is on top. Each has its question, an
  optional reason, and Approve and Deny. These send the same request as the job page.
- **Held pull requests.** Every pull request held for a person to merge, for the same roles. That is
  a job whose pull request is ready and does not wait for its checks. Each has the risk and reason
  of the merge gate, and a link to the pull request. The one that waited longest is on top.
- **Merge.** A held pull request that the merge gate judged also has Merge, which opens the merge
  dialog of the job page.
- **Failures.** Every job that the person started that failed in the last 7 days, newest first, with
  the step it stopped at and why. Home matches the `created_by` of a job against the GitHub login,
  or against the token name for a token. After a week a failure leaves the inbox. The Failed filter
  of the Jobs list still has it.

A row of On the line says what its job does now. It shows the steps of the job as labelled step
lamps. These come from the latest run of the job, and are lit up to the step that its runner
reports. On the line and Shipped today list ten jobs each, and link to Jobs for the rest.

A side column holds numbers only. On a narrow screen it goes under the rest. It shows:

- the runners that hold a job, out of all of them, and any that do not respond
- the last 7 days: merged without a person, success rate, median time to merge, spend
- the three automations that a schedule starts next

The shell loads the inbox and the setup, so the nav count, Needs you and the palette never disagree.
The count is in the attention colours beside the word Home, and the name of the link says it:
“Home, 2 waiting on you”.

### Insights

Insights (`src/insights/`) says how the line ran over 7, 30 or 90 days, for every project or for
one. It opens on 30. `insightsView` in `src/insights/insights.ts` works out every number from
`GetStats`, and the components only draw them.

| Part, from the top | What it shows |
| --- | --- |
| Four figures | Jobs finished, success rate, merged without a person and spend. Each says how it moved against the days before the range, then what it is made of. |
| Runs per day | A column for each day, 320px tall and as wide as its panel. Failures sit at the foot in the `stopped` solid. Runs that succeeded are ink, and those of today are darker. The dates are mono, with today named. |
| Merge gate | A row for each project with jobs in the range. Its agreement is a Meter over “10 of 12 verdicts”. Then come how often the gate was too loose and how often it was too strict, in that order. |
| Harness and model | How often the steps of each harness and model passed, as a Meter. Then the median that a run spent on it, and the median time that a step on it ran. |

- **Moves.** A count or a spend moves by a share of itself (“+18%”). A share moves by points
  (“+3 points”). The days before are a second read of twice the range, less the range.
- **90 days.** `GetStats` looks back 90 days at most. A range of 90 days therefore has nothing to
  compare with, and the line under the title says so.
- **The plot.** The plot of runs per day is one tab stop, and the arrow keys read each day.
- **Too loose first.** Too loose comes first because it says whether auto-merge is safe.
- **Auto-merge.** An admin also sees whether the project auto-merges, as a link to Settings →
  Projects. That page shows the agreement of the last 30 days beside each switch.
- **No verdicts.** When the range has no answered verdict, the merge gate panel says so in one line.

### Command palette

Open the palette with ⌘K on a Mac, Ctrl+K elsewhere, or the Search button in the sidebar or the top
bar of the phone. It lists these, in this order:

- gates that wait on you (Enter opens the job at its gate panel)
- actions (Start a new job, with its `N` shortcut beside it)
- every page
- every Settings page that the role can see

Typing also searches the 100 most recently changed jobs by title, ID or repository. A job ID that
the palette did not load, such as `j_1a2b`, still offers to open that job.

The palette only goes places, and it never decides a gate. A keystroke that lands on the wrong row
must not approve anything. A person approves or denies a gate on the job page or on Home, where its
question and details show.

The palette is an ARIA combobox over a listbox. ↑ and ↓ move, Enter runs, and Escape closes and
gives the focus back to whatever had it. A polite live region says how many results there are.

### Phone

The bottom bar has five items, never more: Home, Jobs, Pipelines, Runners, Insights. The top bar of
the phone holds what the bottom bar has no room for: Search, Settings and Sign out. A phone has no
inset panel, because 8px on each side is room that a phone cannot spare. The page runs edge to edge
on the surface between the two bars. The document scrolls, so the browser can fold its own bars away
as you read.

### Job detail

A job reads as runs, then steps, then what the picked step did. Under the title and its facts, the
runs column lists every run, newest first. The latest run and the run whose step is shown are open.
They show their steps as a timeline (state icon, name, agent, time). Each other run is one line that
says how it ended. A merge gate run carries that name.

`src/job/runs.ts` holds the pick and the order of the runs.

Linked jobs sit under the runs. These are each job that the job of the page started, and the jobs
that those started, indented under the job that started them. Each linked job shows:

- its repository, when it is another one
- its pull request
- how the checks of the pull request stand, as a state icon and words (a failed check first)
- the jobs that it starts later, with what they wait for, or why they will not start

A count such as “2 of 4 merged” sits beside the heading when any of them has a pull request.

Beside the runs, the step panel shows the picked step in these tabs:

| Tab | Shows |
| --- | --- |
| Log | What the step printed. |
| Transcript | On a step that an agent ran, the same log read as the messages of the agent. It shows the tool calls: the verb, then what the call acted on in mono, and why a call failed under it. It also shows a call that the agent kept repeating with the same result, and how the step ended. |
| Changes | The patch that the run kept when it could not push. |
| Route | On an agent step of a run whose agent left a `route.json`. It shows the playbook that the agent followed, and why. It shows the principles that changed a decision and the checks that it ran, as facts ruled off from each other. The route belongs to the run, so the tab says so, and every agent step of the run shows the same route. On any other step the tab is off. |

A tab that the picked step does not have shows its log. Until a person picks a step, the panel shows
the step that runs, that waits on a person, or that stopped the latest run.

A decision comes before both the runs and the panel: a gate to approve, or a pull request held for a
person. On a phone the decision therefore leads the page, and a pick of a step brings the panel into
view. A gate before a trigger step that reads a file lists every job that an approval starts, before
Approve. Each job shows its repository, title, inputs and its whole prompt in a scrolling well.

The gate also shows the change so far: the files of each commit, then the files not committed. A
diff has no hue, because a hue is a state. An added line has the hover background and `+`, and a
removed line has `−`. The files start open when the whole change has at most 200 lines.

A line's
number is a button that opens a comment under the line. Each file takes one Tab for its lines, and
the arrow keys move between them. One Send back takes the reason and every comment. It becomes the
primary button once a comment has text.

A held pull request that the merge gate judged has Merge, the primary button of the panel. It opens
a dialog that says why the pull request waits, in Jidoka's words, beside the verdict of the merge
gate. Its Merge pull request button stays off until the person reads that reason. When the forge
refuses a merge, the dialog stays open with the reason of the forge.

A queued job has Why it waits there instead. It has one row for each thing that holds the job back:

- no runner online
- what the closest runner lacks
- its project cap
- busy runners
- the backoff of a retry
- the usage limit of a harness

A row has the attention lamp when a person must fix it, and the queued lamp when it clears by
itself. Then come See runners, and the time when the job fails if no runner takes it. The Jobs
preview shows the same reasons, smaller.

### Factory

Everything that decides how the work runs sits under Factory. Beside each part sits how well it
works, from the last 30 days of `GetStats`. `pipelineRows` and `agentRows` in
`src/factory/factory.ts` build every row from the RPCs, and the pages only render them.

| Page | What it shows |
| --- | --- |
| Pipelines | A table: the name of each pipeline, its steps as unlit lamps, and its jobs, success rate (done over done and failed) and cost per job. When the shipped factory files are out of date, a Notice above the table says so, with the command that fixes them. The name of a pipeline opens its page. |
| The page of a pipeline | Its file, its figures, its steps (kind, and the agent it runs or its command) and what else its file says. A step opens a dialog with its script, agents and prompts. Start a job with it opens New job on that pipeline. A viewer has no such button. |
| Agents | A table: harness, model, the steps that run each agent and in which pipelines, and how those steps went (`model_steps`, matched on step, harness and model). |
| Automations | What an automation runs, when, its last job and Run. |
| Evals | It opens on the eval that runs, or else on the newest (`src/evals/`). |

The Evals page shows the state of the eval and how many of its jobs it replayed. Then a table
puts the live factory beside the candidate. It shows the jobs that succeeded and the jobs that the
merge gate would allow, each out of the replays that ended. It also shows the median run time and
the spend per job. The table shows the change in neutral ink, because a better or worse figure is
not a state. Each job sits beside its replay, and both link to their pages.

The evals before it follow as Past evals. The page asks again every 10 s while an eval runs.
`comparisonRows` and `pairs` in `src/evals/evals.ts` work out every row.

While the factory directory differs from the live factory, Pipelines, Agents, Automations and Evals
open on a panel of the changes (`FactoryChanges` in `src/factory/factory-changes.tsx`). The page of
a pipeline does too, while the changes touch that pipeline. The panel is a draft: the surface with a
dashed hairline and no hue, because nothing in it runs yet. It names the changed files. Then come
View diff and, for an admin, Run eval and Reload. View diff opens a dialog with the diff of each
file from the live factory, in mono.

Run eval opens a dialog that names the pipelines that the changes touch. The dialog asks how many of
their newest finished jobs to replay: 20 unless the person changes it, and at most 100. It says that
each replay opens a real pull request, which Jidoka closes when the replay ends.

- When files do not load, both buttons are off, and the panel says why, as a Problem.
- When the changes touch no pipeline, Run eval is off.
- A control plane split into roles says to restart it instead.
- After a reload, a Notice with its outcome takes the place of the changes. It says what the reload
  applied, in `done`, or in `attention` when a setting waits for a restart.

Settings has no factory page.

### Settings

Settings holds what people set rarely, in five pages: Projects, Integrations, Team, Tokens and My
account. `settingsPages` in `src/settings.ts` lists them, and says which pages only an admin sees:
all but My account.

- An admin opens Settings on Projects. That is the one page whose settings change in the app and not
  in `config.yaml`.
- Anyone else opens Settings on My account.
- What setup still needs is not a page of Settings. It waits on Home, in Needs you.

Integrations has a card for each integration: GitHub, Forgejo, Linear, MCP and OpenTelemetry. Each
card says what the integration is and does, and how it stands: Connected, Needs you, or Not set up.
Not set up is a neutral badge, because nothing is wrong. Then comes Manage, or Turn on when the
integration is not set up. `integrations` in `src/settings/integrations.ts` works out every card
from the setup checks and the tokens, and the page only renders them:

| Integration | How it stands | Manage or Turn on opens |
| --- | --- | --- |
| GitHub | the `GitHub` check | its page, `#/settings/integrations/github` |
| Forgejo | the checks named for a forge's host, not set up with none | the guide to `forges` in `config.yaml` |
| Linear | the `Linear` check | its page, `#/settings/integrations/linear`, which says how to turn it on |
| MCP | connected when an active token has the scope to run or read jobs | Tokens, where a bot gets a token of its own |
| OpenTelemetry | the `OpenTelemetry` check, on with `telemetry.otlp_endpoint` | the guide to job traces |

A page under Integrations keeps Integrations current in the side nav, and its trail runs through it.

### Addresses

Each page has one address:

| Address | Opens |
| --- | --- |
| `#/home` | Home |
| `#/jobs`, `#/jobs/<id>` | Jobs, and the page of a job |
| `#/new` | New job |
| `#/new?from=<id>` | New job, filled from that job |
| `#/new?pipeline=<name>` | New job, on a pipeline |
| `#/pipelines`, `#/pipelines/<name>` | Pipelines, and the page of a pipeline |
| `#/agents` | Agents |
| `#/automations` | Automations |
| `#/evals`, `#/evals/<name>` | Evals, and one eval |
| `#/runners` | Runners |
| `#/insights` | Insights |
| `#/settings/<page>` | A Settings page |
| `#/settings/integrations/<name>` | The page of an integration |

An address that the app does not know opens Home in place. `#/inbox`, `#/dashboard` and
`#/setup`, which Home and Insights replaced, do too. Nothing redirects them. `redirectFor` in
`src/routes.ts` replaces an address in place, so Back does not return to it:

- `#/settings` with no page, or a Settings page that the role cannot open, goes to the first page
  that the role can open.
- `#/new` for a viewer goes to `#/jobs`.

`routes.test.ts` holds each of these.

## Public site

The [public site](../site) is Ledger at a larger scale. An operator scans the app, but a visitor
reads a page from top to bottom. The site therefore has larger text and more space than the app.

| Topic | Rule |
| --- | --- |
| Keeps | The colour tokens, Geist and Geist Mono, the radii, the [mark](#mark), the [voice](#voice) rules and the [three rules](#the-three-rules) |
| Adds | Three display sizes for headings, a larger body size, more space between sections and a maximum text width |
| The cord | On the landing page, the cord of the mark hangs from the header at a large size. Its handle takes the colour of the job on the line under it: `stopped` or `attention`. It is ink when the job merges, because nobody has to come |
| The line | The steps of the default pipeline are [step lamps](#step-lamp) at four times their size. Each has the word of its state beside it |
| Motion | None on load or on scroll. A video plays only when the visitor starts it |

### Sizes of the site

The site imports [`tokens.css`](design-system/tokens.css) for each value that it shares with the
app. The values that it adds are in [`scale.css`](../site/src/styles/scale.css), because the app
does not use them. A size with a range grows with the width of the window.

| Token | Value | Use |
| --- | --- | --- |
| `--text-display-lg` | 40 to 72px, line height 1.05 | the title of a page (`h1`) |
| `--text-display-md` | 28 to 40px, line height 1.1 | the heading of a section (`h2`) |
| `--text-display-sm` | 20px, line height 1.3 | a heading in a section (`h3`), and the word "Jidoka" in the header |
| `--text-lead` | 18 to 22px, line height 1.45 | the first paragraph of a page |
| `--text-body` | 17px, line height 1.55 | body text and links |
| `--spacing-section` | 56 to 120px | above and below a section |
| `--spacing-gutter` | 20 to 48px | the sides of a page |
| `--size-measure` | 62ch | the maximum width of a paragraph |
| `--size-mark-unit` | 12 to 16px | one unit of the 32-unit grid of the mark, at the size of the cord |
| `--size-rail` | 4 units of the mark, 48 to 64px | the height of the header |
| `--size-lamp` | 32px | a step lamp |
| `--radius-lamp` | 8px | the corners of a step lamp |

The two larger display sizes have tighter letter-spacing. Headings are 500, as in the app. A page is
at most `--size-page` wide.

### Header and footer

- **Header.** The header is the rail of the mark: a full-width bar in `--color-accent`, with its text
  and its focus ring in `--color-on-accent`. It has the word "Jidoka", **Docs** and **GitHub**. It
  does not repeat the mark, because the cord on the landing page completes it.
- **Footer.** The footer has **Docs**, **GitHub**, **Security** and **MIT License**. The license link
  goes to `LICENSE`, which names every copyright holder.
- **Links.** Each link in the header and the footer is `--size-hit-target` tall. A link in text is
  ink and underlined.
- **Theme.** The site follows `prefers-color-scheme`, with no picker and no script.

### Share card and touch icon

Other sites show the share card beside a link to the site. A phone shows the touch icon on its home
screen. Neither follows the theme of the visitor, so both are drawn in light only. The files are in
[`site/src/brand/`](../site/src/brand).

- **Share card.** It is 1200 by 630 pixels, on `--color-background-body`. It has "Jidoka", the line
  "A job runner for coding agents" and the mark. Every page has the same card.
- **Touch icon.** It is 180 by 180 pixels, with the mark on `--color-background-body`. This is the one
  place where the mark has a ground of its own, because iOS makes a clear ground black.

### Sloplint on the site

**Site checks** runs sloplint over every page, with one of two scopes:

- **The landing page and the 404 page** have `--scope page`. This scope has the rules for a page
  that persuades. They include the space between sections, the size of the headings and at most 80
  words on a screen.
- **The guides** have `--scope app`, which skips those rules. A reader opens a guide to work with it
  and to look things up, so a screen of a guide holds a full table.

Do not use `--scope component`, because it also skips the check for sideways scroll.

A Floor failure fails the check, and there is no baseline. The check also prints each `REFLEX` and
each `WARN`. Fix or waive a `REFLEX` in the stamp of `site/src/styles/page.css`.

## Hallmark rules

Hallmark's Floor binds every screen, as `--scope app` applies it. App scope skips the Floor rules
that are only for pages: a hero above the fold, about 80 words a screen, a capped container.
Everything else holds:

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

Jidoka overrules these Reflex rules and Hallmark defaults, on the record:

| Rule | What Hallmark says | What Jidoka does, and why |
| --- | --- | --- |
| Body size (`craft.md` § 1) | body text 16px or more | Body is 14px (`--text-base`) and table cells 13px. An operator console shows forty rows at once. At 16px the jobs list loses a third of its rows above the fold. Line heights stay at 20px so that the text stays legible. |
| 64, mono label voice | labels never in mono | Step names (`checkout`, `implement`), model IDs and pipeline IDs stay in mono. They are identifiers that people type in config and match in logs, not labels. Real labels ("Repository", "Started by") are in Geist. Waive each selector with this reason. |
| Familiar face (`fonts.md`) | a custom run picks a display face no theme uses | One family, Geist, at every size. App scope allows a familiar sans. A display face on data would fight the density. |
| F24, hairline under a soft shadow | pick one, edge or shadow | In light, panels and overlays keep both: a white panel on a light ground needs the hairline for its edge and the soft shadow to sit above the page. In dark, a panel has the hairline and a top-lit edge, and an overlay adds a shadow. |

## Astryx mapping

[Astryx](https://astryx.atmeta.com/) is the reference for token structure, component coverage and
density. Jidoka borrows its structure, not its look, and does not depend on it. Where Tailwind v4
already has a namespace that the app uses, the name of Tailwind wins.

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

## How it works

### The idea

Jidoka is the Toyota rule that a machine stops itself when something goes wrong, and a person comes
to look. The andon is the lamp that tells the floor which line stopped.

In Jidoka, therefore, only state has colour. Surfaces, text, borders, buttons, links and the current
nav item are ink on a light ground, or light ink on a dark one. A colour on screen always means that
a job or step is in a state, so a failed job is the first thing you see. The layout is dense,
because an operator scans forty jobs and does not read a page.

Ledger has white panels on a light ground, hairlines instead of fills and ink buttons. It has one
quiet sans, and a small square lamp for each step of a job. Light is the reference theme, and we
draw dark with the same care.

### Jidoka's own figures

Jidoka's own four figures live in `components/hairline/`. We drew them for the redesign, because no
library figure says an andon, a line, a rack or an eval. They run on the drawing kernel of the
library, and map `intensity` onto their range the way the package does.

The package does not export that kernel, so `kernel.js` is an unchanged copy of it. Its first line
is the sha256 of the lines from the second to `/* /hairline kernel */`. The one line after that
exports it. `LICENSE` is the MIT notice of the library. `index.js` mounts a figure the way the
package does, and `index.d.ts` types it.

## Audit findings

These rows come from the Hallmark audit of `internal/controlplane/web`: 21 Floor failures, 253
Reflex findings and 21 warnings before this change. Line numbers are as of commit `7341e5c`.

The audit found these things to keep:

- The status pill already pairs an icon with a word (`display.jsx:6`).
- Times use tabular figures (`styles.css:74`).
- Every data region has a skeleton (`styles.css:958`).
- The page frame that aligns left works.

| Instead of | Use |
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
