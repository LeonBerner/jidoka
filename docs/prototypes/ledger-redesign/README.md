# Prototype of the Ledger redesign

**Replaced on 25 December 2026** by the [Tsune redesign](../tsune-redesign/README.md). Do not build from this
prototype.

A clickable prototype of the new web app and the new landing page, with sample data. The owner
approved the look on 24 December 2026. It is a reference for the design guide
([#784](https://github.com/LeonBerner/jidoka/issues/784)) and for the parts of
[#721](https://github.com/LeonBerner/jidoka/issues/721) that build it. It is not product code.

## Open it

Open `index.html` in a browser. It needs no build and no server. It loads its fonts from Google Fonts,
so it shows other fonts when you are offline.

- **All views** lists each page and each state of a job. **Landing page** is the public site.
- **Every motion** plays each animation.
- **Notes on this view** says why a page looks as it does, and what new work it needs.
- The bar at the bottom also changes the theme, the role and the size of the screen.

## Files

| File | What it has |
| --- | --- |
| `css/tokens.css` | Colours, type, spacing and durations |
| `css/app.css` | The web app |
| `css/site.css` | The landing page |
| `js/loom.js` | The clock of the sample jobs, and the drawing of the threads |
| `js/ui.js` | Icons and small parts |
| `js/work.js` | The floor, jobs, New job and Sign in |
| `js/operate.js` | Factory, Runners, Insights and Settings |
| `js/motion.js` | The animations and the notes |
| `js/site.js` | The landing page |
| `js/main.js` | Routes, the sidebar, the cord and dialogs |
| `js/data.js` | Sample data |
| `img/` | Pictures of this prototype, for its landing page |

## Limits

- When the prototype and an issue differ, the issue is right.
- Jidoka cannot do everything that the prototype shows. For example, nobody can stop the line today
  ([#792](https://github.com/LeonBerner/jidoka/issues/792)).
- The checks used Chromium and WebKit at phone, tablet and desktop sizes. Nobody tried a real phone.
