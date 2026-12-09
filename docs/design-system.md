# Jidoka design system

Every frontend change in `internal/controlplane/web` builds against this page. The values live in
[`design-system/tokens.css`](design-system/tokens.css). The one-page mock in
[`design-system/index.html`](design-system/index.html) shows them in both themes. Open it in a browser.
`internal/controlplane/web/src/design-tokens.test.ts` holds every colour pair below to WCAG AA. If you change a
value, that test tells you whether it still passes.

## The idea

Jidoka is the Toyota rule that a machine stops itself when something goes wrong, and a person comes to look. The
andon is the lamp that tells the floor which line has stopped.

So in Jidoka **only state is coloured**. Surfaces, text, borders, buttons, links and the current nav item are steel
and ink. A colour on screen always means a job or step is in a state, so a failed job is the first thing you see.
The layout is dense: an operator scans forty jobs and does not read a page.

Three rules follow from that:

1. A hue never decorates. No coloured brand mark, no accent links, no coloured "Admin" or "Default" badge.
2. A state is never colour alone. Each badge is an icon and a word, and the icon differs per state.
3. Nothing animates except a running job.

## Colour

### Andon status palette

One token family per state, named by meaning. Each state has three tokens:

- **Solid** `--status-<state>`: icons standing alone on a surface, progress bars, chart marks. At least 3:1 on every surface.
- **Tint** `--status-<state>-tint`: the badge ground.
- **Text** `--status-<state>-fg`: the badge word and icon, and status text on any surface. At least 4.5:1 on its tint and on every surface.

Solid is never under text, and text is never set in the solid colour.

| State | Means | Icon (lucide) | Dark solid / tint / text | Light solid / tint / text |
| --- | --- | --- | --- | --- |
| `stopped` | Failed. The line waits for someone to look. | `octagon-x` | `oklch(0.64 0.19 27)` / `oklch(0.27 0.06 27)` / `oklch(0.80 0.11 27)` | `oklch(0.56 0.19 27)` / `oklch(0.95 0.025 27)` / `oklch(0.48 0.16 27)` |
| `attention` | Waiting on a person: a gate, an approval, a review. | `hand` | `oklch(0.82 0.16 85)` / `oklch(0.28 0.05 85)` / `oklch(0.87 0.13 88)` | `oklch(0.64 0.145 62)` / `oklch(0.96 0.05 90)` / `oklch(0.47 0.10 65)` |
| `running` | A runner holds the job, or it waits for CI. | `loader-circle`, spinning | `oklch(0.70 0.13 235)` / `oklch(0.27 0.05 235)` / `oklch(0.82 0.09 235)` | `oklch(0.58 0.13 240)` / `oklch(0.95 0.025 240)` / `oklch(0.47 0.12 245)` |
| `queued` | Accepted, no runner yet. | `clock-3` | `oklch(0.62 0.01 250)` / `oklch(0.25 0.008 250)` / `oklch(0.80 0.01 250)` | `oklch(0.60 0.01 250)` / `oklch(0.95 0.004 250)` / `oklch(0.45 0.01 250)` |
| `done` | Finished. A merged pull request is done too. | `check`; `git-merge` when merged | `oklch(0.70 0.15 150)` / `oklch(0.26 0.045 150)` / `oklch(0.82 0.12 150)` | `oklch(0.58 0.15 150)` / `oklch(0.95 0.035 150)` / `oklch(0.45 0.11 150)` |
| `cancelled` | Stopped on purpose. Nothing to fix. | `ban` | `oklch(0.56 0.008 250)` / `oklch(0.23 0.006 250)` / `oklch(0.72 0.008 250)` | `oklch(0.60 0.006 250)` / `oklch(0.94 0.003 250)` / `oklch(0.52 0.008 250)` |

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
| Step `pending` | `queued` | Pending |
| Step `succeeded`, `approved` | `done` | the duration, Approved |
| Step `skipped`, `cancelled` | `cancelled` | Skipped, Resumed, Cancelled |
| Runner busy / online / not responding | `running` / `done` / `stopped` | Busy (holds a job) / Online / Not responding |
| PR open / merged / closed unmerged | neutral / `done` / `cancelled` | Open / Merged / Closed |
| Merge-gate risk low, medium / high | neutral / `attention` | Low risk, Medium risk / High risk |

Anything that is not a state (a role, "Default", "Overridden", "You", "Required", a pipeline name) is a **neutral
badge**: `--color-background-hover` ground, `--color-text-secondary` text. Never a status hue.

### Neutral surfaces and elevation

Steel greys at hue 250 with almost no chroma. Dark is the default theme. Light applies under `[data-theme="light"]`;
the app follows `prefers-color-scheme` until the person picks one.

| Token | Use | Dark | Light |
| --- | --- | --- | --- |
| `--color-background-sunken` | step logs, code wells, sidebar | `oklch(0.145 0.005 250)` | `oklch(0.965 0.003 250)` |
| `--color-background-body` | the page | `oklch(0.17 0.006 250)` | `oklch(0.985 0.002 250)` |
| `--color-background-surface` | tables, panels, cards | `oklch(0.205 0.007 250)` | `oklch(1 0 0)` |
| `--color-background-overlay` | menus, popovers, dialogs | `oklch(0.24 0.008 250)` | `oklch(1 0 0)` |
| `--color-background-hover` | a row or item under the pointer, the current nav item, neutral badges | `oklch(0.255 0.008 250)` | `oklch(0.96 0.004 250)` |
| `--color-border-subtle` | dividers, table rules, panel edges | `oklch(0.30 0.008 250)` | `oklch(0.90 0.005 250)` |
| `--color-border-strong` | scrollbars, separators that must show | `oklch(0.40 0.010 250)` | `oklch(0.82 0.008 250)` |
| `--color-border-control` | inputs, checkboxes, secondary buttons (3:1) | `oklch(0.56 0.010 250)` | `oklch(0.60 0.010 250)` |
| `--color-text-primary` | body text, titles | `oklch(0.95 0.004 250)` | `oklch(0.22 0.010 250)` |
| `--color-text-secondary` | meta, table heads, labels | `oklch(0.76 0.008 250)` | `oklch(0.45 0.012 250)` |
| `--color-text-tertiary` | timestamps, disabled text, placeholders | `oklch(0.66 0.010 250)` | `oklch(0.53 0.012 250)` |
| `--color-accent` | the primary button: the ink itself | `oklch(0.95 0.004 250)` | `oklch(0.22 0.010 250)` |
| `--color-accent-hover` | its hover | `oklch(0.86 0.006 250)` | `oklch(0.32 0.012 250)` |
| `--color-on-accent` | text on the primary button | `oklch(0.17 0.006 250)` | `oklch(0.985 0.002 250)` |
| `--focus-outline-color` | the focus ring, 2px solid, 2px offset | `oklch(0.95 0.004 250)` | `oklch(0.22 0.010 250)` |

Elevation has four steps: sunken, body, surface, overlay. In dark, each step is lighter and there is no shadow
(`--shadow-low: none`). In light, surfaces are white and carry a hairline plus `--shadow-low`
(`0 1px 2px`); overlays add `--shadow-med` (`0 8px 24px`). Both shadows use `--color-shadow`. Never a card inside a
card: a panel inside a panel becomes a section of it with a divider.

Every text token is at least 4.5:1 on every surface. Focus, control borders and the accent are at least 3:1.

## Type

| Role | Face | Why |
| --- | --- | --- |
| UI | **IBM Plex Sans** (400, 500, 600) | Replaces Inter. Hallmark bans Inter as a default because every generated app ships it, and Jidoka looked generic for that reason. Plex was drawn for an engineering company, its grotesque has the machined, slightly squared feel of the direction, it has true tabular figures, and it is OFL and on Fontsource (`@fontsource-variable/ibm-plex-sans`). |
| Mono | **IBM Plex Mono** (400, 500) | Logs, job IDs, SHAs, PR numbers, durations, step names, model IDs, inline code. It was drawn with Plex Sans, so the two sit on one baseline at one size without nudging. |

Tokens follow Tailwind v4's namespace, which the app's `@theme` block already uses: `--font-sans`, `--font-mono`,
`--text-<step>` and `--text-<step>--line-height`. Weights are `--weight-normal` (400), `--weight-medium` (500) and
`--weight-semibold` (600). They are not named `--font-weight-*`, because sloplint counts every `--font-*` token as
a family and fails the build at five. Use Tailwind's `font-medium` and `font-semibold` utilities, or `var(--weight-*)`.

Six steps, ratio about 1.15 to 1.2, against a 16px root:

| Token | Size / line height | Use |
| --- | --- | --- |
| `--text-xs` | 12 / 16 | table heads, badges, meta, timestamps |
| `--text-sm` | 13 / 20 | table cells, logs, secondary text |
| `--text-base` | 14 / 20 | body, controls, nav |
| `--text-md` | 16 / 24 | section heads (`h2`), dialog titles |
| `--text-lg` | 19 / 26 | page titles (`h1`) |
| `--text-xl` | 23 / 30 | the job title on Job detail, and nothing else |

Headings are 600, one colour (`--color-text-primary`), sentence case, `text-wrap: balance`. Body is 400; emphasis
in a row (the job title) is 500. Numbers that line up (durations, counts, costs, times) use
`font-variant-numeric: tabular-nums`. No letter-spacing anywhere, and no uppercase transforms.

## Space, radius and density

**Spacing** is a 4px grid: `--spacing-1` 4px, `-2` 8px, `-3` 12px, `-4` 16px, `-5` 20px, `-6` 24px, `-8` 32px,
`-10` 40px, `-12` 48px. Nothing between steps: no 7px, 9px or 13px.

- Page padding: `--spacing-6` top, `--spacing-8` sides on desktop, `--spacing-4` under 48rem.
- Between blocks on a page: `--spacing-6`. Inside a panel: `--spacing-4` padding, `--spacing-3` between rows of fields.
- Table cells: `--spacing-3` horizontal, no vertical padding (the row height sets it).

**Radius** is nearly square, like a machine panel:

| Token | Value | Use |
| --- | --- | --- |
| `--radius-none` | 0 | table rows, anything flush inside a container |
| `--radius-inner` | 2px | badges, `kbd`, inline code |
| `--radius-element` | 4px | buttons, inputs, menu items |
| `--radius-container` | 6px | panels, tables, dialogs, popovers |

No pill radius. A status badge is a 2px tag, not a capsule.

**Density** is the design. Heights are fixed so rows line up:

| Token | Height | Use |
| --- | --- | --- |
| `--size-row-compact` | 28px | step rows and log lines inside a job |
| `--size-row-default` | 40px | job rows, runner rows, settings rows |
| `--size-row-touch` | 48px | any list under 48rem wide |
| `--size-element-sm` | 28px | buttons and inputs inside a row or toolbar |
| `--size-element-md` | 32px | the default button and input |
| `--size-element-lg` | 36px | the one primary action on a form page |
| `--size-hit-target` | 44px | the minimum touch target; extend with padding or a pseudo-element, not a bigger box |

Table heads are 32px. Under 40rem, a job row keeps only state, title and updated; the rest moves to Job detail.
Tables beat cards: a list of things with the same fields is a table.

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

The primary nav has two groups and Settings apart:

| Group | Pages, in order | Why there |
| --- | --- | --- |
| Work | Inbox, Dashboard, Jobs | What waits on you, how the line runs, then every job. The order goes from most urgent to most complete. |
| Factory | Automations, Runners | What makes jobs and what runs them. You change these, you don’t watch them. |
| Settings | Settings, at the foot | Eight subpages, six admin only. It is visited, not watched, so it leaves the main list. |

`navigation` in `src/routes.ts` is the one list. The sidebar, the phone bar and the command palette all read it.
The current item is `--color-background-hover` and weight 500, never a hue.

### Landing page

**The Dashboard stays the landing page.** `#/`, and any address the app does not know, opens it. The inbox does
not take its place, for three reasons:

- The inbox's count is in the nav on every page, the Dashboard included, so whatever waits is one click away without
  making it the first screen.
- A viewer’s inbox is always empty, because a viewer decides no gates and starts no jobs. A landing page that is
  empty for a whole role is the wrong landing page.
- Every link to `#/` and to the Dashboard keeps meaning what it meant.

### Inbox

`#/inbox` lists what waits on the person signed in (`src/inbox.js`):

1. Every job paused at a gate, if their role may decide gates (admin, member, operator; not viewer). The one that
   has waited longest is on top. Each has its question, an optional reason, and Approve and Deny, which send the
   same request as the job page.
2. Every job they started that failed in the last 7 days, newest first. A job’s `created_by` is matched against the
   GitHub login, or the token name for a token. After a week a failure leaves the inbox. The Jobs list’s Failed
   filter still has it.

The shell loads the inbox, so the nav count, the page and the palette never disagree. The count is in the
attention colours beside the word Inbox, and the link’s name says it: “Inbox, 2 waiting on you”.

### Command palette

⌘K on a Mac, Ctrl+K elsewhere, or the Search button in the sidebar or the phone’s top bar. It lists, in this order:
gates waiting on you (Enter opens the job at its gate panel), actions (Start a new job, with its `N` shortcut shown
beside it), every page, and every Settings page the role may see. Typing also searches the 100 most recently changed
jobs by title, ID or repository; a job ID it has not loaded, such as `j_1a2b`, still offers to open that job.

The palette only goes places. It never decides a gate: a keystroke that lands on the wrong row must not approve
anything, so a gate is approved or denied on the job page or in the Inbox, where its question and details show.

It is an ARIA combobox over a listbox: ↑ and ↓ move, Enter runs, Escape closes and gives focus back to whatever had
it. A polite live region says how many results there are.

### Phone

Five items along the bottom, never more: Inbox, Dashboard, Jobs, Automations, Runners. The phone’s top bar holds
what the bar has no room for: Search, Settings and Sign out.

### Addresses

Every hash address that worked before still works. One that moved goes through `redirectFor` in `src/routes.ts`,
which replaces it in place so Back does not return to it: `#/setup` goes to the Settings overview (or My Account
for a non-admin), a Settings page a role may not see to the first one
it may, and `#/new` for a viewer to `#/jobs`. `routes.test.ts` holds each.

## Primitives

The shared components live in `internal/controlplane/web/src/components/ui/`, each built from these tokens and
nothing else: Button, IconButton, Input, Textarea, Select, Checkbox, Switch, Field, Badge, StatusBadge, Panel,
Table, TableRowHead, DescriptionList, Dialog, ConfirmInline, Tabs, SegmentedControl, Toolbar, Tooltip, Skeleton,
EmptyState, Figure, ErrorBanner, Notice, Banner, Problem, Stat, StatGrid, Meter, Disclosure, Code, CodeBlock, CopyButton,
TextLink, Progress, StatusIcon, PipelineStrip and Avatar. Banner is a notice about the whole screen on the tint of a state, a title then what
to do: the line has stopped and a person must act, as when runs are queued and no runner is online. ConfirmInline takes
the focus to its way back when it opens, and Escape cancels it. TextLink is a link inside text: ink and underlined,
never a hue, with the external icon and “(opens in a new tab)” for a screen reader when it leaves Jidoka. Progress is a
few steps as segments, done ones in the `--status-done` solid; IconButton with an `href` is a link drawn the same.
StatusIcon is a state's icon alone in its solid, beside a word that says the state (a step row, a pipeline node). PipelineStrip is a pipeline's steps left to right in a labelled region that scrolls sideways, and PipelineNode is one step in it: a glyph, a name, a line of meta and a footer slot, with edge, dashed and selected borders. It is a button when it opens something (Job detail's step output, Settings' step dialog) and a plain tile when it does not.
Notice is news that does not stop the page (“No runners are online”, a job no runner can take), in the tint and icon of
the state it is about, read out politely; a load or an action that failed is an ErrorBanner. Disclosure is a summary
that opens: with a `title` it is a section of the page, such as the Dashboard's detailed metrics; without one its
summary is the whole line, such as a job's prompt. DescriptionList's `inline` layout sets each term over its value in a
wrapping row: the facts under a job's title. Its `rows` layout rules each fact off from the next, a term beside its value (over it on a phone): a Settings page of facts, each with its hint. Problem is one thing set up wrong, said where it shows: what is wrong in the text colour and icon of its state (`attention` for a branch no check guards, `stopped` for a repository Jidoka cannot read), then a TextLink to the guide that fixes it. CopyButton says "Copied" in a polite live region as well as its label.
Avatar is a person's picture beside their name, square on `--radius-element` like every panel, or their initials on the
neutral ground when they have none; it is hidden from a screen reader, since the name beside it says who.
Field adds its hint or error to the control’s own `aria-describedby`, so a select can also point at what it chooses.
Its `action` sits at the far end of the label's line, such as the "Edited for this run" badge and a reset beside a prompt.
Open `#/gallery` in the running app to see every one in every variant; nothing links there.
Beyond the tables above, the tokens add `--color-scrim` behind a dialog, and `--size-dialog`,
`--size-tooltip`, `--size-prose` and `--size-form` (the column a form page sits in) for widths.

## Icons

[lucide](https://lucide.dev), already a dependency (`lucide-react`).

- Stroke width **1.75** (`--icon-stroke-width`), set once on the provider, so icons sit lighter beside Plex at 13 to 14px than lucide's default of 2.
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
- The lockup is the mark at 20px beside "Jidoka" in Plex Sans semibold, gap 8px. Smallest size 16px.
- The favicon is the one place the mark shows state: its handle may take the andon colour of the worst job on the
  dashboard (stopped, then attention, then running). Wiring that is #18.

## Hairline figures

[Hairline](https://www.npmjs.com/package/@lucasmarkes/hairline) figures are allowed in two places only: **empty
states** (a list with nothing in it yet) and **sign-in**. Never on a screen that shows data, never two on one
screen, never as decoration in a panel. Use a figure from `@lucasmarkes/hairline` first; draw a new one with
`/hairline-create` only when no library figure fits, and say why in the PR. The mock for this page has no figure,
because none of what it shows is an empty state.

| Moment | Figure | Why |
| --- | --- | --- |
| No jobs yet | Basket | An empty wire basket: the bin work arrives in, with nothing in it. |
| No automations yet | Relay | A hub passing a signal down its branches, hop by hop: work that starts itself. |
| No runners connected | Plug | A plug on the floor, short of its socket: nothing is connected. |
| No repositories connected | Branches | A commit graph: the repository a job works on. |
| No projects yet | Drawer | A filing cabinet whose drawer holds nothing yet. |
| Sign-in | Padlock | The lock you open by signing in. |

- A page never imports Hairline. It passes `figure="<moment>"` to `EmptyState`; sign-in renders `Figure` itself.
  Both live in `components/ui/`, and `figure.tsx` holds the table above.
- Every figure has a `label`, its accessible name, and an `intensity` of 0.2. None is given `play`, and none of the
  six plays on its own, so a figure moves only under the pointer, and under `prefers-reduced-motion` not even then.
- Hairline is one chunk, loaded the first time a figure shows. Until it arrives the figure holds its 5:4 box, and
  if it fails the empty state keeps its words.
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
| 64, mono label voice | labels never in mono | Step names (`checkout`, `implement`), model IDs and pipeline IDs stay in mono. They are identifiers typed in config and matched in logs, not labels. Real labels ("Repository", "Started by") are in Plex Sans. Waive per selector with this reason. |
| Familiar face (`fonts.md`) | a custom run picks a display face no theme uses | One family, Plex Sans, at every size. In app scope a familiar sans is allowed; a display face on data would fight the density. |
| F24, hairline under a soft shadow | pick one, edge or shadow | In light, overlays keep both: white on near-white needs the hairline to have an edge, and the shadow to sit above the page. In dark, overlays have the hairline only. |

## Astryx mapping

[Astryx](https://astryx.atmeta.com/) is the reference for token structure, component coverage and density. Jidoka
borrows its structure, not its look, and does not depend on it. Where Tailwind v4 already has a namespace that the
app uses, Tailwind's name wins.

| Astryx | Jidoka | Note |
| --- | --- | --- |
| `--color-background-*`, `--color-text-*`, `--color-border-control` | adopted | `body`, `surface`, `overlay`, plus `sunken` and `hover`; text `primary`, `secondary`, `tertiary` |
| `--color-accent`, `--color-on-accent` | adopted | the accent is the ink, not a hue |
| `--color-<status>`, `--color-<status>-muted`, `--color-text-<status>` (info, success, warning, error) | renamed to `--status-<state>`, `-tint`, `-fg` | six job states named by meaning, not four generic tones; one prefix so a state is one search |
| named hues, syntax colours, data-viz ramps | skipped | no hue outside the andon; logs are plain mono; a dashboard series takes a `--status-*` solid only when it is a state (a run's outcome, a merged pull request), and otherwise a neutral step of ink |
| `--spacing-*` (4px base) | adopted | integer steps only, no `0-5` or `1-5` |
| `--size-element-sm/md/lg` (28/32/36) | adopted | plus `--size-row-*` and `--size-hit-target`, which Astryx does not have |
| `--radius-none/inner/element/container` | adopted, smaller | 0, 2, 4, 6px instead of 0, 8, 12, 16 |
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
| Uppercase, tracked labels and table heads (`.label`, `.jobs th`, `.data-table th`: `styles.css:134`, `:166`, `:928`) | `--text-xs`, Plex Sans 500, `--color-text-secondary`, sentence case |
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
