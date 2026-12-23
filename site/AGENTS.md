# site

The public site of Jidoka: static files that Astro builds for GitHub Pages.

## Owns

- `astro.config.js`: the address of the site, its base path and its Content Security Policy.
- `src/layouts/` and `src/components/`: the header, the footer and the frame of every page.
- `src/pages/` and `src/styles/`: the landing page and the 404 page. `page.css` has the styles that
  every page can use, and `landing.css` has those of the landing page. `scale.css` holds the sizes
  that the site adds to the design system.
- `src/brand/`: the share card and the Apple touch icon, each with the HTML file that draws it.
- `src/line/`: the line of step lamps on the landing page. `steps.js` reads the steps from the
  default pipeline and has a text for each. `outcomes.js` says what can happen to the job, and the
  page and its script share it.
- `src/docs/`: the guides. `guides.js` reads `docs/README.md` and each guide that it publishes. It
  checks and rewrites the links, splits a long guide and makes the HTML. `split.js` names the
  headings where the pages of a guide start. `loader.js` gives the pages to Astro, and
  `starlight.js` sets up Starlight and replaces the parts of it that break a rule of the site.
- `src/docs/search.js` and `src/docs/search-box.js`: the search. The first makes the index and ranks
  the results. The second runs the search box in the browser.
- `src/docs/main-guides.js`: the guides that the docs home shows.
- `src/components/docs/`: the parts of Starlight that the site replaces, such as the frame of a page.
- `src/pages/docs/`: the docs home and the index of the search.
- `src/links.js`: the links that more than one page uses.
- `theme.js`: a Vite plugin that makes the dark tokens follow `prefers-color-scheme`.
- `policy.js`: an Astro integration that puts the Content Security Policy first in each page.
- `src/assets/screenshots/`: the pictures of the web app. `npm run e2e:update` in
  `internal/controlplane/web` writes them from sample data, so do not edit them by hand
  ([how](../docs/public-site.md#update-the-pictures-of-the-site)).
- `src/assets/video/`: the video of one job, its poster pictures and its captions. `npm run e2e:video`
  in `internal/controlplane/web` records it from sample data
  ([how](../docs/public-site.md#record-the-video-of-the-site)).
- `checks/`: the rules of a static site and the link check, as an Astro integration. `rules.js`
  checks the built files and knows nothing of Astro. `integration.js` runs it at the end of each
  build, and a broken rule fails the build. `sloplint.js` runs sloplint over the built pages.
  `lighthouse.js` runs Lighthouse over the landing page and one long guide, and holds the budget of each score and of
  the first load. `live.js` checks the live site after a deploy.
- [`.github/workflows/site.yml`](../.github/workflows/site.yml): the deploy to GitHub Pages
  ([how](../docs/public-site.md#publish-the-site)).

## Invariants

- The site is only static files. It keeps the
  [rules for a static site](../docs/adr/0030-the-public-site-is-static-files.md#rules-for-a-static-site),
  and the build checks each of them. Do not weaken a check to make a page pass. Change the page, or
  write a new record first.
- In `site/`, only `astro.config.js` names the address and the base path. If the address changes, search
  the repository for the old one, because the web app, the runner and `README.md` name it too. A page
  takes the base path from `import.meta.env.BASE_URL`, and `/` is at its end. An internal link ends
  with `/` too.
- The site takes its values from `docs/design-system/tokens.css`. It shares nothing else with the
  web app. A value that only the site uses goes in `src/styles/scale.css`, by the
  [rules for the public site](../docs/public-site.md#look-of-the-site).
- `public/favicon.svg` is a copy of the mark. `brand-mark.test.ts` in the web app compares it with
  the source.
- `Metadata.astro` writes the metadata of every page. A page of `Layout.astro` gives it a `title` and
  a `description`. A guide gets its title from its first heading, and its description from
  `docs/README.md`.
- `docs/README.md` decides which guides are on the site, and the groups and the order of the
  sidebar. Only the group **Work on Jidoka** stays off the site. A new guide needs no change here,
  and the build fails when `docs/README.md` does not list it.
- The web app and the runner link to pages of the site. If you split a guide or move a heading,
  `TestDocLinksFromCodeResolve` in `examples` names each link that breaks.
- `src/docs/main-guides.js` names one to three guides of each group. If you add a group to
  `docs/README.md`, name its main guides there. The build fails when a group has none.
- The search shows text as text. `search-box.js` makes elements, and never writes HTML.
- If a test in `search.test.js` names the wrong first result, read the results before you change a
  score. A better heading or a better line in `docs/README.md` is often the right change.
- HTML in a guide shows as text. The only raw HTML in a guide is a diagram that `diagram.js` drew.
- Before you split a guide in `split.js`, check that it has more than about 1,400 words. Do not split
  a page of **Understand Jidoka**, `recipes.md` or `runner-protocol.md`.
- `starlightReplacements` replaces internal files of Starlight by their path. After you update
  Starlight, build the site. A file that moved comes back, and then the build fails on its styles.
- Do not edit the PNG files in `src/brand/` by hand. Change the HTML file, then run `npm run draw`.
  It needs Chrome.
- GitHub Pages serves `404.html` for any address under the base path. Each address on that page
  therefore starts with the base path, and the build fails on a relative one.
- The site has no `robots.txt`. Crawlers read it only at the root of the host, which is not ours.
- The fonts come from the same Fontsource packages as the fonts of the web app.
- The video loads nothing before the visitor starts it, apart from its poster picture. Keep
  `preload="none"`, and never add `autoplay`.
- `siteChecks` stays last in `astro.config.js`, because it checks what the other integrations write.
- A page gets the install command from `README.md` through `installCommand`. Do not write the
  command in a page.
- The names of the steps on the landing page come from `examples/factory/pipelines/default.yaml`. The
  build fails when a step has no text, or a text has no step. If you change what a step does, read
  its text too.
- Each claim on the landing page is in `README.md`, `VISION.md` or `SECURITY.md`. If you change the
  claim there, change the page. An example says that it is an example.
- The landing page works without a script. A control that needs one has the class `scripted`, which
  hides it when scripts are off.
- `internal/archtest` does not read `.astro` files or `src/line/`. Check their text by hand against
  [the writing guide](../docs/writing.md).
- Install packages with `npm ci --ignore-scripts`. A new package needs a reason in its pull request.
  If a package needs its install script, name it in the record and say why. Pin exact versions.
- `overrides` in `package.json` moves `css-what` and `css-select` to versions without known security
  problems, because SVGO 4.1.0 asks for older ones. Remove both when Astro brings an SVGO that asks
  for `css-what` 8.1.0 or later.
- If the site reads another file outside `site/` that is not a guide, add the file to `SITE_INPUTS` in
  `scripts/ci_changes.py`, and to `paths` in `site.yml`. CI then checks the site when that file changes,
  and a merge deploys it. `scripts/test_ci_changes.py` fails when the two lists differ.
- `site.yml` gives `pages: write` and `id-token: write` to its deploy job only, and no job gets a secret.
  The deploy job runs no code from the repository. Never give the workflow a `pull_request` trigger.

## Tests

- `just site` serves the site and reloads it on each change. It does not check the pages and sends
  no Content Security Policy.
- `just site-build` builds the site into `site/dist`, and runs the checks on it.
- `npm test` in `site/` tests the checks. `rules.test.js` breaks each rule in turn on a small site.
  `integration.test.js` runs real Astro builds. A new rule needs a row in `broken`.
- `live.test.js` runs the check of the live site against a small server, and breaks each part in turn.
- `theme.test.js` and `policy.test.js` test the two build steps.
- `src/docs/guides.test.js` tests the guides on a small repository: the split, each kind of link and
  the HTML that a guide must not add.
- `src/docs/search.test.js` tests the ranking on small pages, and the first result for eight words on
  the real guides.
- `src/line/line.test.js` tests the steps and the lamps of the line against the default pipeline.
- `just site-sloplint` builds the site and runs sloplint over it. It needs Chrome.
- `just site-lighthouse` builds the site and checks the Lighthouse scores of the landing page and of
  one long guide, in the mobile profile. It needs Chrome.
- **Site checks** in CI runs `npm test`, the build, sloplint and Lighthouse.
