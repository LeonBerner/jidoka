# Web app redesign prototype

A clickable, throwaway prototype of the redesigned web app. It is one HTML file with made-up data. Nothing in it is production code: the real build happens in `internal/controlplane/web`, tracked by the redesign epic.

Open `index.html` in a browser. The bar at the bottom switches between three visual directions, shows empty states, and shows a note per screen on what changed and where the idea came from. ⌘K opens search, `N` starts a job, `J` and `K` move through the Jobs list, and `[` hides the sidebar.

## What it decides

- **Screens.** Home replaces Inbox and Dashboard: a composer to start a job, then what needs you, what is on the line and what shipped today. Jobs is a list beside a preview. A job page shows its runs and steps on the left and the selected step's transcript, log, changes and route on the right. Pipelines, Agents, Automations and Evals form a Factory section, where staged changes lead to an eval and then a reload. Insights replaces Dashboard. Settings shrinks to five pages.
- **Look.** The Ledger direction: light, Geist, airy rows and ink buttons, so only state carries colour. Each step of a job is a small lamp lit in its state colour.
- **Width.** Lists, tables and logs use the full width. Home, Settings, a pipeline's page and Evals are capped at 1280px and centred.
- **Empty states.** An animated line figure that answers the pointer: an andon tower on Home, a conveyor on Jobs, a rack on Runners and a balance on Evals.

## Files

| File | What it is |
| --- | --- |
| `index.html` | The built page. Open this one |
| `src.html` | The page without the figures. Edit this one |
| `figures/*.js` | The four empty-state figures |
| `hairline-kernel.js` | The drawing engine the figures run on, from [hairline](https://github.com/lucasmarkes/hairline), unchanged. MIT licensed, see `HAIRLINE-LICENSE` |
| `build.py` | Puts the kernel and the figures into `src.html` and writes `index.html` |

After editing `src.html` or a figure, run `python3 docs/prototypes/ui-redesign/build.py`.
