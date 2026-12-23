# Public site

This page is for a person who changes the public site: its pages, its pictures and its video.
[Public site](design-system.md#public-site) in the design system has the rules for its look.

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

   [Public site](design-system.md#sloplint-on-the-site) in the design system says what fails.
5. Check the Lighthouse scores of the landing page. This also needs Chrome:

   ```sh
   just site-lighthouse
   ```

   Each score must be at least 95, and the first load must be under 500 KB.

## Update the pictures of the site

The public site shows parts of the web app at a device scale of 2, in light and dark. The pictures
are in `site/src/assets/screenshots/`.

1. To add a picture or change a crop, edit `sitePictures` in
   `internal/controlplane/web/e2e/screens.spec.js`.
2. Run `just e2e-update`. It writes the pictures with the
   [baselines](development.md#update-the-baselines).
3. Look at each picture at 640 pixels wide. If you cannot read its text, crop it to a smaller part.

CI takes the pictures too, but it does not compare them with the committed files. The baselines
already find a changed screen.

## Record the video of the site

The landing page has a video of one job, in light and dark. It shows the real web app with sample
data, and its clock runs fast so that the waits are short. The files are in `site/src/assets/video/`.

1. Install `ffmpeg` with `libx264`. If it is not on your `PATH`, set `FFMPEG` to its path.
2. In `internal/controlplane/web`, run `npm ci`, then `npx playwright install chromium`.
3. To change what happens to the job, edit `e2e/video/story.js` in that folder. To change the order
   or the length of the scenes, edit `play` in `e2e/video/record.js`.
4. To change a caption, edit `site/src/assets/video/captions.json`. The page shows the same text.
5. Run `npm run e2e:video`. It writes both videos and their poster pictures.
6. Watch both videos to the end. Each must be 30 seconds or less, and under 5 MB.

CI does not record the video. Record it again after a change to the Jobs page or the job page that a
visitor would see.
