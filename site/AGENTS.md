# site

The public site: static files that Astro builds for GitHub Pages. For now it is one page that holds the
place of the new landing page ([ADR 0036](../docs/adr/0036-the-public-site-is-a-placeholder.md)).

## Owns

- `astro.config.js`: the address of the site and its Content Security Policy.
- `src/pages/`, `src/layouts/` and `src/styles/`: the landing page, the 404 page and their look.
- `src/components/Metadata.astro`: the metadata of every page.
- `src/brand/`: Kit, the share card and the Apple touch icon, with the HTML files that draw the last two.
- `policy.js`: an Astro integration that puts the Content Security Policy first in each page.
- `checks/`: the rules of a static site and the link check, as an Astro integration. `rules.js`
  checks the built files and knows nothing of Astro. `integration.js` runs it at the end of each
  build, and a broken rule fails the build. `sloplint.js` runs sloplint over the built pages.
  `lighthouse.js` runs Lighthouse over the landing page, and holds the budget of each score and of
  the first load. `live.js` checks the live site after a deploy.
- [`.github/workflows/site.yml`](../.github/workflows/site.yml): the deploy to GitHub Pages
  ([how](../docs/public-site.md#publish-the-site)).

## Invariants

- The site is only static files. It keeps the
  [rules for a static site](../docs/adr/0030-the-public-site-is-static-files.md#rules-for-a-static-site),
  and the build checks each of them. Do not weaken a check to make a page pass. Change the page, or
  write a new record first.
- In `site/`, only `astro.config.js` names the address. If the address changes, search the repository
  for the old one. A page takes the base path from `import.meta.env.BASE_URL`, which is `/`. An internal
  link ends with `/` too.
- A page of `Layout.astro` gives it a `title` and a `description`.
- Do not redraw Kit. `src/brand/kit.svg` and `public/favicon.svg` have the same shape, and
  `kit.test.js` compares them ([look](../docs/public-site.md#look-of-the-site)).
- Do not edit the PNG files in `src/brand/` by hand. Change the HTML file or `page.css`, then run
  `npm run draw`. It needs Chrome.
- GitHub Pages serves `404.html` for any address under the base path. Each address on that page
  therefore starts with the base path, and the build fails on a relative one.
- The site has no `robots.txt`, because a crawler can read every page.
- `siteChecks` stays last in `astro.config.js`, because it checks what the other integrations write.
- If a page shows the install command, it gets the command from `README.md` through `installCommand`. Do
  not write the command in a page.
- `internal/archtest` does not read `.astro` files. Check their text by hand against
  [the writing guide](../docs/writing.md).
- Install packages with `npm ci --ignore-scripts`. A new package needs a reason in its pull request.
  If a package needs its install script, name it in the record and say why. Pin exact versions.
- `overrides` in `package.json` moves `css-what` and `css-select` to versions without known security
  problems, because SVGO 4.1.0 asks for older ones. Remove both when Astro brings an SVGO that asks
  for `css-what` 8.1.0 or later.
- If the site reads another file outside `site/`, add the file to `SITE_INPUTS` in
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
- `policy.test.js` tests the build step that moves the policy.
- `just site-sloplint` builds the site and runs sloplint over it. It needs Chrome.
- `just site-lighthouse` builds the site and checks the Lighthouse scores of the landing page, in the
  mobile profile. It needs Chrome.
- **Site checks** in CI runs `npm test`, the build, sloplint and Lighthouse.
