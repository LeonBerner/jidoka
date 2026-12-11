# Frontend

The change alters a screen a person sees. Before you finish, look at each screen you changed,
and leave pictures of it for the person who reviews the change. You may have no display, so you
look through screenshots that a headless browser takes.

1. **Make the change.** Follow the playbook the work would take without this one:
   [Bug fix](bug-fix.md) when a screen is broken, [Performance](performance.md) when it is slow,
   [Refactoring](refactoring.md) when it must look the same, and [Feature](feature.md) otherwise.
   Do its steps, then go on here.
2. **List the screens.** Name each screen the change touches, the URL path that opens it, and the
   state it needs to show the change, such as some data, an open dialog or a narrow window.
3. **Start the app on loopback.** Use the repository's own dev server or preview command, bound
   to `127.0.0.1`, with the fixture or mock data its browser tests use. Wait until it answers.
4. **Take the screenshots** with Playwright, through the repository's Playwright setup when it
   has one. Take each screen in a light and a dark color scheme (`colorScheme`), at a fixed
   viewport, with reduced motion and animations off. When Chromium's own sandbox cannot start
   inside the sandbox you run in, launch it with `--no-sandbox`. In a full-page screenshot, a
   fixed or sticky part such as a sidebar stops at the viewport's height. That is the
   screenshot, not the page, so do not fix it.
5. **Open every screenshot and judge it.** Read each image file. Compare it with the repository's
   design guidance, such as a design system document, and with the screens around it. Look for
   text that is cut off or overlaps, contrast that is hard to read in either scheme, spacing that
   breaks the pattern, and states that look broken. Fix what is off and take the screenshots
   again. A screenshot you did not open does not count.
6. **Keep the final screenshots** where your environment says: one PNG for each screen and
   scheme, named for both, such as `jobs-board-light.png`. With no instruction, keep them out of
   the commit and give their paths in your report.
7. **Stop the app** and run the project's tests.

**Report:** the report of the playbook from step 1, then each screen you changed with its name and
its light and dark screenshots, and what you fixed after you looked.
