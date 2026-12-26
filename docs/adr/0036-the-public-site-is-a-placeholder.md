# 0036: The public site is a placeholder with no guides

*   **Status:** Accepted. Amends [0030](0030-the-public-site-is-static-files.md) on the guides, the search,
    the shared tokens and the install command
*   **Date:** 2026-12-26
*   **Issue:** [#793](https://github.com/LeonBerner/tsune/issues/793)

## Context

Jidoka gets the name Tsune and a new look ([#913](https://github.com/LeonBerner/tsune/issues/913)). The
public site at <https://tsune.dev/> still had the old name, the old mark and the old look on each page. The
new landing page is not ready.

## Decision

- **The site is one page and a 404 page.** The page has the mark, the name Tsune and one sentence.
- **The guides leave the site, and so does their search.** They stay in `docs/`, and people read them on
  GitHub. The web app, the control plane, the runner and `scripts/setup-vm.sh` link to them there.
- **Starlight and the packages of the guides leave with them.**
- **The site shares no file with the web app.** It has the colours of the new look, which the app does not
  have yet.
- **The page needs no install command.** If a page shows one, it must still be the one in `README.md`.
- **The rules for a static site stay**, and the build still checks them.

## Alternatives

- **Keep the guides beside the new page.** They would keep the old name and the old look in public, one
  click from the new ones.
- **Change the guides to the new look now.** That is part of #793, and it needs the new design system first.
- **Take the site away.** The address would then show an error page of GitHub.

## Consequences

- An old link to `https://tsune.dev/docs/` shows the 404 page. An installed version of Jidoka still has such
  links, until it is updated.
- A link to a guide on GitHub shows the guide of `main`, as the site did.
- The guides have no search of their own until they come back. GitHub can search the files.
- The old code of the site is in the history, up to commit `c46b7510`. It is the start for the guides in
  #793, and that change needs a new record.
