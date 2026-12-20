# Frontend

The change alters a screen a person sees. Before you finish, look at each screen you changed.
Leave pictures of it before and after the change for the person who reviews it. You may have no
display, so you look through screenshots that a headless browser takes.

1. **List the screens** before your first edit. Name each screen the change touches and the URL
   path that opens it. Name the state the screen needs to show the change, such as some data, an
   open dialog or a narrow window. Say which screens are new.
2. **Take the "before" screenshots** of each screen that is not new, at the commit the change
   starts from. That is the base commit, not where you start, because a branch can already hold
   earlier work on the change. Check it out apart from your work, such as in a second worktree.
   Take the screenshots as the "Taking screenshots" section below says. When the app
   cannot start there, say so and go on with the "after" alone.
3. **Make the change.** Follow the playbook that the work would take without this one:
   - [Bug fix](bug-fix.md) when a screen is broken
   - [Performance](performance.md) when it is slow
   - [Refactoring](refactoring.md) when it must look the same
   - [Feature](feature.md) otherwise.

   Do its steps, then go on here.
4. **Take the "after" screenshots** with the same viewport, data, state and color schemes as the
   "before" ones.
5. **Open every screenshot and judge it.** Read each image file. Compare it with the repository's
   design guidance, such as a design system document. Compare it with the screens around it, and
   with its "before": only what the change meant to change must differ. Look for text that is cut off or
   overlaps, contrast that is hard to read in either scheme, spacing that breaks the pattern, and
   states that look broken. Fix what is off and take the "after" screenshots again. A screenshot
   you did not open does not count.
6. **Keep the final screenshots** where your environment says: one PNG for each screen, scheme
   and side, named for all three, such as `jobs-board-before-light.png` and
   `jobs-board-light.png`. With no instruction, keep them out of the commit and give their paths
   in your report.
7. **Stop the app** and run the project's tests.

## Taking screenshots

Start the app on loopback with the repository's own dev server or preview command, bound to
`127.0.0.1`. Give it the fixture or mock data that its browser tests use, and wait until it
answers. Take the screenshots with Playwright, through the repository's Playwright setup when it
has one. Take each screen in a light and a dark color scheme (`colorScheme`), at a fixed
viewport, with reduced motion and animations off. If Chromium's own sandbox cannot start inside
the sandbox you run in, launch Chromium with `--no-sandbox`. In a full-page screenshot, a fixed
or sticky part such as a sidebar stops at the viewport's height. That is the screenshot, not the
page, so do not fix it. Stop the app before you start it at another commit.

**Report:** the report of the playbook from step 3. Then give each screen you changed with its
name, its light and dark screenshots before and after, and what you fixed after you looked. Say
which screens are new. For a screen that is not new and has no "before", say why.
