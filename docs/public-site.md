# Public site

This page is for a person who changes or publishes the public site. For now the site is one page that
holds the place of the new landing page ([ADR 0036](adr/0036-the-public-site-is-a-placeholder.md)). The
guides are on GitHub, and [the list of guides](README.md) starts there.

## Change a page

[`site/`](../site) holds the public site, which is static files
([ADR 0030](adr/0030-the-public-site-is-static-files.md)). Its [guide](../site/AGENTS.md) lists what
a page must keep.

1. Serve the site, and open the address that Astro prints:

   ```sh
   just site
   ```

2. Change a page in `site/src/`. The browser shows the change.
3. Build the site and check it:

   ```sh
   just site-build
   ```

   The build fails on a broken link and on a broken rule for a static site.
4. Run sloplint over the built pages. It needs Chrome. Set `CHROME_PATH` if Chrome is not in its
   usual place:

   ```sh
   just site-sloplint
   ```

   [Sloplint on the site](#sloplint-on-the-site) says what fails.
5. Check the Lighthouse scores of the landing page. This also needs Chrome:

   ```sh
   just site-lighthouse
   ```

   Each score must be at least 95, and the first load must be under 500 KB.

## Publish the site

[`site.yml`](../.github/workflows/site.yml) builds the site and publishes it on GitHub Pages, at
<https://tsune.dev/>. It runs after each merge to `main` that changes the site or a file that its checks
read. A pull request never deploys.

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

After each deploy, the workflow requests the landing page, its stylesheet and a page that does not exist.
It fails when a status is wrong, or when the page does not have the name Tsune as its heading. It also
fails when the live page shows an install command that is not the
one in `README.md`. GitHub Pages can serve the old site for some minutes, so the check tries for 10
minutes.

If the check fails, open the site first. If it shows a wrong install command, undo the deploy. To run the
check yourself, run this command in `site/` after `npm ci --ignore-scripts`:

```sh
npm run live -- https://tsune.dev/
```

## Look of the site

The site has the mark, the name Tsune and one sentence, in the middle of one raspberry field. The 404 page
has the same look. The site follows no theme, so it looks the same in light and in dark.

- **Mark.** Kit is a white fox. The pages and the share card tilt Kit 15 degrees to the left. Do not redraw
  or mirror Kit, and do not add an outline or a shadow.
- **Colour.** The values are at the top of [`page.css`](../site/src/styles/page.css). The pale parts of the
  field stay at the bottom corners, because white text on them is hard to read. The text needs a contrast
  of 4.5 to 1 at each size of the window.
- **Font.** Figtree, from its Fontsource package.
- **Words.** The site shows no feature and no screen of the app yet.

### Icons and share card

The files are in [`site/src/brand/`](../site/src/brand), apart from the favicon in `site/public/`. Run
`npm run draw` in `site/` to draw the PNG files again after a change. It needs Chrome.

- **Favicon.** A raspberry tile with Kit on it.
- **Touch icon.** The same tile at 180 by 180 pixels, with square corners, because iOS rounds them.
- **Share card.** The landing page at 1200 by 630 pixels. Each page has the same card.

### Sloplint on the site

**Site checks** runs sloplint over each page with `--scope page`. A Floor failure fails the check, and there
is no baseline. The check also prints each `REFLEX` and each `WARN`. Fix or waive a `REFLEX` in the stamp of
`site/src/styles/page.css`.
