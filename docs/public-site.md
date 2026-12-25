# Public site

This page is for a person who changes or publishes the public site: its pages, its pictures, its video
and its look.

## Change a page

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

   [Sloplint on the site](#sloplint-on-the-site) says what fails.
5. Check the Lighthouse scores of the landing page and of one long guide. This also needs Chrome:

   ```sh
   just site-lighthouse
   ```

   Each score must be at least 95, and the first load must be under 500 KB.

## Publish the site

[`site.yml`](../.github/workflows/site.yml) builds the site and publishes it on GitHub Pages, at
<https://tsune.dev/>. It runs after each merge to `main` that changes the site, a guide or another
file that the site reads. A pull request never deploys.

The custom domain is in the settings of the repository, under **Pages**. Its DNS records are at
Cloudflare. Keep the records of the site **DNS only**, so that visitors connect to GitHub and get its
certificate.

**Caution:** Keep the TXT record `_github-pages-challenge-LeonBerner`. It stops another GitHub user from
taking the domain if the site goes away.

### Deploy by hand

1. Start the workflow on `main`:

   ```sh
   gh workflow run site.yml --ref main
   ```

2. Follow the run until **Check the live site** passes:

   ```sh
   gh run watch "$(gh run list --workflow site.yml --limit 1 --json databaseId --jq '.[0].databaseId')"
   ```

### Undo a bad deploy

**Caution:** Revert the change too, as step 3 says. The next deploy publishes `main`, so it brings a bad
change back.

1. List the deploys, and find the last good one:

   ```sh
   gh run list --workflow site.yml --branch main
   ```

2. Run it again. It builds its own commit and publishes the result. GitHub refuses a run that is more than
   30 days old.

   ```sh
   gh run rerun <run id>
   ```

3. Revert the bad change in a pull request, and merge it.

### Check the live site

After each deploy, the workflow requests the landing page, its stylesheet, one guide and a page that does
not exist. It fails when a status is wrong. It also fails when the live install command is not the one in
`README.md`. GitHub Pages can serve the old site for some minutes, so the check tries for 10 minutes.

If the check fails, open the site and compare the install command first. If the command is wrong, undo the
deploy. To run the check yourself, run this command in `site/` after `npm ci --ignore-scripts`:

```sh
npm run live -- https://tsune.dev/
```

## Update the pictures of the site

The public site shows parts of the web app at a device scale of 2, in light and dark. The pictures
are in `site/src/assets/screenshots/`.

1. To add a picture or change a crop, edit `sitePictures` in
   `web/e2e/screens.spec.js`.
2. Run `just e2e-update`. It writes the pictures.
3. Look at each picture at 640 pixels wide. If you cannot read its text, crop it to a smaller part.

`README.md` shows the picture of the Jobs page, so it changes too.

CI takes the pictures too, but it does not compare them with the committed files. The
comparison with the [baselines](dev/web.md#web-gate) already finds a changed screen.

## Record the video of the site

The landing page has a video of one job, in light and dark. It shows the real web app with sample
data, and its clock runs fast so that the waits are short. The files are in `site/src/assets/video/`.

1. Install `ffmpeg` with `libx264`. If it is not on your `PATH`, set `FFMPEG` to its path.
2. In `web`, run `npm ci`, then `npx playwright install chromium`.
3. To change what happens to the job, edit `e2e/video/story.js` in that folder. To change the order
   or the length of the scenes, edit `play` in `e2e/video/record.js`.
4. To change a caption, edit `site/src/assets/video/captions.json`. The page shows the same text.
5. Run `npm run e2e:video`. It writes both videos and their poster pictures.
6. Watch both videos to the end. Each must be 30 seconds or less, and under 5 MB.

CI does not record the video. Record it again after a change to the Jobs page or the job page that a
visitor would see.

## Look of the site

The [public site](../site) is Ledger at a larger scale. An operator scans the app, but a visitor
reads a page from top to bottom. The site therefore has larger text and more space than the app.

| Topic | Rule |
| --- | --- |
| Keeps | The colour tokens, Geist and Geist Mono, the radii, the [mark](design-system.md#mark), the [voice](design-system.md#voice) rules and the [three rules](design-system.md#the-three-rules) |
| Adds | Three display sizes for headings, a larger body size, more space between sections and a maximum text width |
| The cord | On the landing page, the cord of the mark hangs from the header at a large size. Its handle takes the colour of the job on the line under it: `stopped` or `attention`. It is ink when the job merges, because nobody has to come |
| The line | The steps of the default pipeline are [step lamps](design-system.md#step-lamp) at four times their size. Each has the word of its state beside it |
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
| `--text-guide-title` | 32 to 44px, line height 1.1 | the title of a guide (`h1`) |
| `--text-guide-task` | 24 to 28px, line height 1.2 | the heading of a task in a guide (`h2`) |
| `--size-measure` | 58ch | the maximum width of a paragraph |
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

### Guides

A guide has the header, the footer and the page width of the landing page. Its headings are smaller,
because a reader scans a guide for one task. Each kind of content has its own look:

| Content | Look |
| --- | --- |
| A task (`h2`) | A `--color-border-strong` line above its heading |
| The steps of a task | A numbered box in `--color-accent` for each step, at the size of the lamps of **The line**. A line joins the boxes |
| A table | A frame, and a header row on `--color-background-sunken`. A name in code never breaks |
| A caution or a warning | A box in `--status-attention-tint`, with its label in `--status-attention-fg` |
| The parts of a split guide | A row of links under the title. The current one has a line under it |
| Code | One colour, on `--color-background-sunken` |

- **Sidebar.** The search is at the top. Under it, one group of guides is open at a time, and it
  starts with the group of the current page. Under 800px, the button **All guides** opens the list.
- **On this page.** The list of headings is beside the text from 1,152px. On a narrower window, it is
  closed under the title.
- **Search.** The results open under the box. Each one has the name of the guide, the heading of the
  best section and the text around the match. The match is bold, with no colour. ⌘K or Ctrl+K goes to
  the box, as it opens the [command palette](design-system.md#command-palette) of the app.
- **Docs home.** It shows one to three guides of each group, with one line about each.
- **Wide content.** A table, a diagram or a command scrolls in its own box. The page never scrolls
  sideways.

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
