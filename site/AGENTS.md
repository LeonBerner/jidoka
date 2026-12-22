# site

The public site of Jidoka: static files that Astro builds for GitHub Pages.

## Owns

- `astro.config.js`: the address of the site, its base path and its Content Security Policy.
- `src/layouts/` and `src/components/`: the header, the footer and the frame of every page.
- `src/pages/` and `src/styles/`: the pages. Today there is one placeholder page. `scale.css` holds
  the sizes that the site adds to the design system.
- `src/links.js`: the links that leave the site.
- `theme.js`: a Vite plugin that makes the dark tokens follow `prefers-color-scheme`.
- `policy.js`: an Astro integration that puts the Content Security Policy first in each page.
- `src/assets/screenshots/`: the pictures of the web app. `npm run e2e:update` in
  `internal/controlplane/web` writes them from sample data, so do not edit them by hand
  ([how](../docs/development.md#update-the-pictures-of-the-site)).
- `checks/`: the rules of a static site and the link check, as an Astro integration. `rules.js`
  checks the built files and knows nothing of Astro. `integration.js` runs it at the end of each
  build, and a broken rule fails the build. `sloplint.js` runs sloplint over the built pages.

## Invariants

- The site is only static files. It keeps the
  [rules for a static site](../docs/adr/0030-the-public-site-is-static-files.md#rules-for-a-static-site),
  and the build checks each of them. Do not weaken a check to make a page pass. Change the page, or
  write a new record first.
- Only `astro.config.js` names the address and the base path. A page takes the base path from
  `import.meta.env.BASE_URL`, and `/` is at its end. An internal link ends with `/` too.
- The site takes its values from `docs/design-system/tokens.css`. It shares nothing else with the
  web app. A value that only the site uses goes in `src/styles/scale.css`, by the
  [rules for the public site](../docs/design-system.md#public-site).
- `public/favicon.svg` is a copy of the mark. `brand-mark.test.ts` in the web app compares it with
  the source.
- The fonts come from the same Fontsource packages as the fonts of the web app.
- `policyFirst` stays before `siteChecks` in `astro.config.js`, because the checks read the order.
- A page gets the install command from `README.md` through `installCommand`. Do not write the
  command in a page.
- Install packages with `npm ci --ignore-scripts`. A new package needs a reason in its pull request.
  If a package needs its install script, name it in the record and say why. Pin exact versions.
- `overrides` in `package.json` moves `css-what` and `css-select` to versions without known security
  problems, because SVGO 4.1.0 asks for older ones. Remove both when Astro brings an SVGO that asks
  for `css-what` 8.1.0 or later.
- If the site reads another file outside `site/`, add the file to `SITE_INPUTS` in
  `scripts/ci_changes.py`. CI then checks the site when that file changes.

## Tests

- `just site` serves the site and reloads it on each change. It does not check the pages and sends
  no Content Security Policy.
- `just site-build` builds the site into `site/dist`, and runs the checks on it.
- `npm test` in `site/` tests the checks. `rules.test.js` breaks each rule in turn on a small site.
  `integration.test.js` runs real Astro builds. A new rule needs a row in `broken`.
- `theme.test.js` and `policy.test.js` test the two build steps.
- `just site-sloplint` builds the site and runs sloplint over it. It needs Chrome.
- **Site checks** in CI runs `npm test`, the build and sloplint.
