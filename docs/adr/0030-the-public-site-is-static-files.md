# 0030: The public site is static files, built by Astro outside the binary

*   **Status:** Accepted, amended by [0036](0036-the-public-site-is-a-placeholder.md)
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
  in `site/` that names the address of the site. Every internal link takes the base path from there, so
  the site can move to a domain of its own.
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
- `parse5` reads a page as a browser does, so a check sees the same elements as a visitor. A pattern
  over the text of the page would miss some.
- The build gets no secrets.

Astro 7.5.3 needs Node.js 22.23.4, so this decision raises the version in `.tool-versions`.

### The guides

The guides in `docs/` are pages of the site too
([#628](https://github.com/LeonBerner/jidoka/issues/628)). The Markdown files stay the only source.

- **[Starlight](https://starlight.astro.build) makes the pages.** It gives the routes, the groups
  of the sidebar and the list of headings. The site draws the frame of a page itself, so that a guide
  has the same header, footer and width as the landing page. Some parts of Starlight use inline
  styles, inline scripts, the storage of the browser or `innerHTML`. The site replaces those parts
  too, and does not make a rule weaker for them.
- **The site reads the Markdown itself**, with `satteri`, the parser that Astro uses. One pass over
  the tree can then check each link, split a long guide and show the HTML in a guide as text.
  `github-slugger` gives each heading the same anchor as on GitHub.
- **`beautiful-mermaid` draws the diagrams.** Mermaid itself needs a browser, in the build or on the
  page. This package needs neither. The build removes its styles, because they load a font from
  another host.
- **Code has one colour.** Both highlighters of Astro and Starlight write inline styles. The design
  system also keeps colour for a state.

### The search

The search of the guides runs in the browser
([#629](https://github.com/LeonBerner/jidoka/issues/629)). The build writes the text of each guide to
`docs/search.json`, and a page loads that file when a visitor first uses the search box. The site
ranks the results itself, in about 100 lines.

- **It sends nothing to another host.** The index is a file of the site.
- **It shows text as text.** The script makes an element for each result, and never writes HTML.
- **It needs no WebAssembly**, so the Content Security Policy allows none.
- **A test holds the ranking.** `site/src/docs/search.test.js` searches the real guides for eight
  words, and checks the first result for each.

The index has about 580 KB, or 180 KB as GitHub Pages compresses it. That is small enough to load as
one file. If the guides grow to several times their size, the search needs an index in parts.

### Alternatives

- **Serve the site from the control plane.** The site would then share a process with the jobs and
  the credentials of a team, and would need a server.
- **Write the pages by hand.** That works for a landing page. The guides need Markdown, navigation
  and search, and Astro has a docs framework for them.
- **Search with Pagefind**, which Starlight brings. It loads its index in parts, so it fits a much
  larger site. It needs WebAssembly, and its own search box writes the results as HTML.
- **Render the guides with the web app.** A visitor would download a React app to read text.

## Consequences

- GitHub Pages cannot send headers of our own, so the policy is in a `<meta>` tag. Such a tag cannot
  stop another site from framing a page. The risk is small, because the site has nothing to sign in
  to or to submit.
- Astro adds the hashes of its own small scripts to the policy of every page, even when the page
  does not use them. They allow only those exact scripts.
- The Astro dev server sends no policy and runs no check of the pages. `just site-build` does both.
- A feature that needs a server, a form or another host needs a new record first.
