# internal/ship

The deterministic end of a job: the review's verdict, the merge gate, the formal checks, the
tripwire, and the rules for when a pull request may merge.

## Owns

- `internal/ship`: `review.json` and `merge-gate.json` and their strict readers, the tripwire,
  `Push`, `OpenPR`, the `Merge` hand-off, `Blocker`, and `Watch`/`LookOnce`, which look at a
  handed-over pull request's checks. The `jidoka push`, `pr`, `merge`, `verdict` and `gate`
  commands run this code inside a step.
- Formal checks: `ParseFormalCheck`, which reads the front matter of
  `.jidoka/verify/<name>/SKILL.md`, `Verify`, which runs the checks a change touches and writes
  `verify.json`, and its strict reader. `jidoka verify` runs this code inside a step.
- `route.json`, where an agent says which playbook of the core skill it followed, its strict
  reader (`ReadRoute`, and `ParseRoute` for a body read elsewhere), `AddRoute`, which ends a pull
  request's body with the route, and `ReportRoute`, the route a run reports when it ends, with
  the titles of its names. The names it takes are the skill's file names
  (`TestRouteNamesMatchTheCoreSkill`). The runner reads the file itself, through its hostile
  control-file reader, and hands the body to `ReportRoute`.
- `AddIssueLink`, which ends a pull request's body with the line that links and closes the job's
  issue (`$JIDOKA_ISSUE`): `Closes #12`, `Fixes ENG-123` for a tracker's identifier, or
  `Part of #12` off the default branch, where forges ignore closing words. A body that already
  has such a line keeps it alone (`issue_test.go`).
- The screens a route lists: `AddScreenshots`, which pushes their screenshots from the control
  directory's `screenshots/` to `ScreenshotsRef` and shows them in the pull request's body.

## Invariants

- No agent decides whether a change merges. `Blocker` needs auto-merge on, no hold, a merge
  gate (when there is one) that approves at low risk, and an accepted review, or no review
  with `--without-review`. A `verify.json` holds the pull request unless every formal check
  passed at the head it hands over.
- `Verify` reads the formal checks from the base branch, never from the change. A check that
  cannot be read fails on every change, and `Verify` fails only when it cannot read the
  repository.
- Only the head commit the review and merge gate judged, or the one Jidoka's own branch update
  made from it, may merge. A head that moved holds the pull request (`ErrHeadMoved`), and a
  hand-off with no head never merges (`ErrNoHead`). A new head after a branch update is the
  update's only when its parents are the old head and a commit on the base branch, and the pull
  request's diff makes the edits it made at the old head (`editsOf`); any other leaves the pull
  request for a person.
- `jidoka merge` hands over only as a step's whole command (`ErrNoHandoff`).
- The screenshots branch holds one commit with no parent and only the PNGs `route.json` lists,
  each a regular file under 5 MiB that starts with the PNG signature. Screenshots never stop a
  pull request from opening, and the body never quotes git, whose errors can name the remote
  (`TestScreenshotsThatCannotBeShownSayWhy`).
- The tripwire is code, not judgment: changes to CI workflows, agent settings (`.claude/`,
  `.mcp.json`, `.codex/`), the merge policy, formal checks (`.jidoka/verify/`) or migrations, or
  newly skipped tests, force `human_review` at high risk whatever the gate said.
- `LookOnce` never waits. A running check returns `Waiting` and the engine looks again.
- `ship` is part of the shared kernel and imports only the kernel
  (`internal/archtest/imports_test.go`).

## Tests

- `go test ./internal/ship` (contract). Its tests make git commits, so on a machine that signs
  commits run `GIT_CONFIG_GLOBAL=/dev/null go test ./internal/ship`.
