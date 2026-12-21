# Frontend

The change alters a screen that a person sees. Before you finish, look at each screen that you
changed. Leave pictures of it before and after the change for the person who reviews it. You may
have no display, so you look through screenshots that a headless browser takes.

1. Before your first edit, list each screen that the change touches, with the URL path that opens
   it. Say which screens are new.
2. For each screen, name the state that it needs to show the change. The state can be some data,
   an open dialog or a narrow window.
3. Check out the base commit apart from your work, such as in a second worktree. The base commit
   is where the change starts, not where you start. A branch can already hold earlier work on the
   change.
4. At the base commit, take the "before" screenshots of each screen that is not new, as
   [Take the screenshots](#take-the-screenshots) says. If the app cannot start there, say so, and
   go on with the "after" screenshots alone.
5. Make the change with the playbook that the work would take without this one. Do its steps, then
   come back to this playbook:
   - [Bug fix](bug-fix.md) when a screen is broken
   - [Performance](performance.md) when it is slow
   - [Refactoring](refactoring.md) when it must look the same
   - [Feature](feature.md) otherwise.
6. Take the "after" screenshots with the same viewport, data, state and color schemes as the
   "before" ones.
7. Open each screenshot, and read the image file. A screenshot that you did not open does not
   count.
8. Judge each screenshot by [what to look for](#what-to-look-for). Fix what is off, and take the
   "after" screenshots again.
9. Keep the final screenshots where your environment says, named as
   [Screenshot files](#screenshot-files) says. With no instruction, keep them out of the commit,
   and give their paths in your report.
10. Stop the app, and run the project's tests.

**Report:** the report of the playbook from step 5. Then give each screen that you changed with
its name, its light and dark screenshots before and after, and what you fixed after you looked.
Say which screens are new. For a screen that is not new and has no "before", say why.

## Take the screenshots

1. Start the app on loopback with the repository's own dev server or preview command, bound to
   `127.0.0.1`.
2. Give it the fixture or mock data that its browser tests use, and wait until it answers.
3. Take the screenshots with Playwright, through the repository's Playwright setup when it has
   one. If Chromium's own sandbox cannot start inside the sandbox that you run in, launch Chromium
   with `--no-sandbox`.
4. Take each screen in a light and a dark color scheme (`colorScheme`), at a fixed viewport. Use
   reduced motion, and turn animations off.
5. Stop the app before you start it at another commit.

In a full-page screenshot, a fixed or sticky part such as a sidebar stops at the viewport's
height. That is the screenshot and not the page, so do not fix it.

## What to look for

Compare each screenshot with these:

- the repository's design guidance, such as a design system document
- the screens around it
- its "before": only what the change meant to change must differ.

Look for these faults:

- text that is cut off or overlaps
- contrast that is hard to read in either color scheme
- spacing that breaks the pattern
- states that look broken.

## Screenshot files

Keep one PNG for each screen, color scheme and side, named for all three. Examples are
`jobs-board-before-light.png` and `jobs-board-light.png`.
