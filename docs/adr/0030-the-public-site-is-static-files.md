# 0030: The public site is static files, built by Astro outside the binary

*   **Status:** Accepted
*   **Date:** 2026-12-22
*   **Issue:** [#620](https://github.com/LeonBerner/jidoka/issues/620)

## Context

The README is the only front page of Jidoka, and people read the guides on GitHub with no search.
[#619](https://github.com/LeonBerner/jidoka/issues/619) plans a public site on GitHub Pages, with a
landing page and the guides.

A public site is also something to attack. Its visitors copy a command that installs a program on
their machines. The control plane has a web app already, but that app is behind a sign-in and serves
one team.

## Decision

- **Astro builds the site from `site/`.** Astro writes plain HTML pages, and sends no script unless a
  page asks for one. The site has its own `package.json` and lockfile.
- **The site is not part of the `jidoka` binary.** A release does not contain it, and the control
  plane never serves it.
- **The site shares one file with the web app**, `docs/design-system/tokens.css`. It shares no
  components and no other styles, because a dense app and a public page change for different reasons.
- **One file holds the address.** `site` and `base` in `site/astro.config.js` are the only place
  that names the address of the site. Every internal link takes the base path from there, so the
  site can move to a domain of its own.
- **The site keeps the rules below**, and the build checks them. The checks are an Astro integration
  in `site/checks/`, so no build can leave them out.

### Rules for a static site

| Rule | Why |
| --- | --- |
| The build output is static. The Astro configuration has no server adapter and no on-demand page | No code of ours runs on a server |
| No page has a form, an iframe or a cookie | The site takes no data and keeps none |
| Every script, style, font and picture comes from the site itself | Another host cannot change the page |
| Every page has a Content Security Policy that allows only the site's own files. Inline code needs a hash | Injected code does not run |
| No script puts text from the address or from a search into the page as HTML | A link cannot carry an attack |
| The install command on the page is the same as the one in `README.md` | This command is what an attacker would most like to change |

Some checks are stricter than the rule, because a program can then decide them:

- A script cannot use `innerHTML` or a similar call at all, whatever text it writes.
- An inline event handler or a `style` attribute fails, although a policy could allow one by hash.
- A script cannot hold an install command. A button that copies the command must read it from the page.

### The build

- `npm ci --ignore-scripts` installs the packages from the lockfile. No package needs its install
  script. Only `fsevents` has one, and it arrives with a binary for macOS.
- The site has two direct packages, `astro` and `parse5`. `parse5` reads a page as a browser does, so
  a check sees the same elements as a visitor. A pattern over the text of the page would miss some.
- The build gets no secrets.

Astro 7.5.3 needs Node.js 22.23.4, so this decision raises the version in `.tool-versions`.

### Alternatives

- **Serve the site from the control plane.** The site would then share a process with the jobs and
  the credentials of a team, and would need a server.
- **Write the pages by hand.** That works for a landing page. The guides need Markdown, navigation
  and search, and Astro has a docs framework for them.
- **Render the guides with the web app.** A visitor would download a React app to read text.

## Consequences

- GitHub Pages cannot send headers of our own, so the policy is in a `<meta>` tag. Such a tag cannot
  stop another site from framing a page. The risk is small, because the site has nothing to sign in
  to or to submit.
- Astro adds the hashes of its own small scripts to the policy of every page, even when the page
  does not use them. They allow only those exact scripts.
- The Astro dev server sends no policy and runs no check of the pages. `just site-build` does both.
- A feature that needs a server, a form or another host needs a new record first.
