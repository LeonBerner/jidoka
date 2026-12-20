# internal/ship

The deterministic end of a job: the review's verdict, the merge gate, the repository and
formal checks, the tripwire, and the rules for when a pull request may merge.

## Owns

- `internal/ship`: `review.json`, `first-review.json` and `merge-gate.json` and their strict readers, the tripwire,
  `Push` and its push guard (`Guard` in `guard.go`, with `DefaultPushGuard` and the strict reader
  `ParsePushHeld`), `OpenPR`, the `Merge` hand-off, `Blocker`, and `Watch`/`LookOnce`, which look at a
  handed-over pull request's checks. The `jidoka push`, `pr`, `merge`, `verdict` and `gate`
  commands run this code inside a step.
- What comments on a job's pull request ask for (`comments.go`): `ReadComments`, the `/jidoka`
  commands, and `Batch.Quote`, the comments as a job's log keeps them.
- Repository checks (`checks.go`): `ParseRepositoryChecks`, which reads `.jidoka/checks.yaml`, and
  `RunChecks`, which runs every check and writes `checks.json`. `jidoka check` runs this code inside
  a step.
- What a failed check printed, as a fix run's prompt quotes it (`QuoteCheckOutput` in
  `check_output.go`).
- Why a failed check failed (`ParseCheckCause` in `check_cause.go`), and running a flaky or
  cancelled check again (`RerunFlaky` and the rules in `rerun.go`), which `LookOnce` applies.
- Formal checks: `ParseFormalCheck`, which reads the front matter of
  `.jidoka/verify/<name>/SKILL.md`, `Verify`, which runs the checks a change touches and writes
  `verify.json`, and its strict reader. `jidoka verify` runs this code inside a step.
- `route.json`, where an agent says which playbook of the core skill it followed, its strict
  reader (`ReadRoute`, `ParseRoute`), `AddRoute`, which ends a pull request's body with the
  route, and `ReportRoute`, the route a run reports when it ends.
- How a pull request names its issue and its parent (`issue.go`): `AddIssue`, which closes the issue
  in `$JIDOKA_ISSUE`, `AddPartOf`, which only links the issue in `$JIDOKA_PART_OF` and turns a closing
  keyword before it into Part of, and `AddParentJob`, which links a linked job's parent.
- Who started the job (`starter.go`): `AddStarter`, which ends a pull request's body with them, and the
  co-author trailer `Push` puts on the job's commits. `OpenPR` assigns the pull request to them.
- An eval's held-out tests: `Holdout`, which copies the test files the replayed job's merged pull
  request changed onto an eval job's work, runs a command and writes `holdout.json`, and its
  strict reader (`ReadHoldout`, `ParseHoldout`). `jidoka holdout` runs this code inside a step.
- The screens a route lists: `AddScreenshots`, which pushes their screenshots from the control
  directory's `screenshots/` to `ScreenshotsRef` and shows each screen's "before" beside its
  "after" in the pull request's body.

## Invariants

- No agent decides whether a change merges. `Blocker` needs auto-merge on, no hold, a merge
  gate (when there is one) that approves at low risk, and an accepted review, or no review
  with `--without-review`. A `verify.json` holds the pull request unless every formal check
  passed at the head it hands over.
- `RunChecks` reads the checks from the base branch, never from the change, and runs them all even
  after one fails. A file it cannot read is an error and leaves no `checks.json`, so `check.sh`
  starts no agent for it. `checks.json` is masked before it is cut, since the runner masks only the
  log, and always fits a control file (`checks_test.go`).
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
- The names a route takes are the core skill's file names (`TestRouteNamesMatchTheCoreSkill`).
- What a test file is lives in one table, `testFilePatterns`, which `Holdout` and the tripwire
  both read.
- The screenshots ref holds one commit with no parent, a `screens.json` of the screens it shows
  and only their PNGs, each a regular file under 5 MiB that starts with the PNG signature. Those are
  the files `route.json` lists, and the "before" the ref held of a screen the route lists by the
  same name without one, checked again. Screenshots never stop a pull request from opening, a
  "before" that cannot be shown leaves its screen with the "after" and the reason, and the body
  never quotes git, whose errors can name the remote (`TestScreenshotsThatCannotBeShownSayWhy`,
  `TestABeforeThatCannotBeShownSaysWhy`).
- The tripwire is code, not judgment: changes to CI workflows, agent settings (`.claude/`,
  `.mcp.json`, `.codex/`), the merge policy, the warm workspace setup (`.jidoka/setup.yaml`),
  the repository checks (`.jidoka/checks.yaml`), formal checks (`.jidoka/verify/`) or migrations,
  or newly skipped tests, force `human_review` at high risk whatever the gate said.
- `Push` pushes nothing the push guard finds something in, or cannot check, unless a person allowed
  it. The guard reads the change past what a step can set in `.git/config` and `.gitattributes`
  (`TestTheRepositorysGitConfigurationHidesNothingFromTheGuard`), and every commit the push sends,
  not only the net change. A finding names a place and never a secret's value.
- `Push` changes only commits that are on no branch of `origin`, and in them only the message and the
  parents, before the guard reads them. It leaves a merge, a commit someone else made and a signed one
  as they are, and no failure to name the starter stops a push or a pull request (`starter_test.go`).
- The push guard's protected paths and the tripwire's are two lists on purpose: one holds what acts
  once pushed, the other what no merge gate may approve.
- `Holdout` holds out only the files the replayed job's own commits changed: the first-parent
  line of its pull request's head since the eval job's base commit, without merges, so tests its
  base branch brought in stay out. It never copies a file that holds code its tests check, such
  as a Rust file. It removes any `holdout.json` first, and fails, writing none, only when it
  cannot fetch the pull request or write the file; tests that fail are a result
  (`holdout_test.go`).
- `ReadComments` decides what comments on a pull request ask for, and reads no clock and no forge.
  A command is only the first line of a counted person's comment. A bot's is a finding, and so is
  anything else it writes, and a text with `forge.Marker` is never read. `Batch.Wait` means the
  pull request must not merge yet (`comments_test.go`).
- `QuoteCheckOutput` masks before it cuts, so no part of a secret is left at the cut, and puts all a
  check printed in one code fence that nothing in it can close (`check_output_test.go`).
- A body with `$JIDOKA_PART_OF` never closes that issue: no closing keyword stays before it
  (`TestAPullRequestThatIsPartOfAnIssueNeverClosesIt`).
- `LookOnce` never waits. A running check returns `Waiting` and the engine looks again.
- A check runs again (`rerun.go`) only at the watch's head, with no push, at most `MaxReruns` times
  for a head, flaky and cancelled together, and must then pass like any other before a merge. A
  failure in a test file the change adds or edits is never run again as flaky, whatever the agent
  said: one it named, one the check annotated or one its log names. A forge that cannot run it
  again leaves a flaky check for a person and a cancelled one failed (`rerun_test.go`).
- `ParseCheckCause` reads `check-cause.json` strictly: one object, known fields, a known cause and one
  sentence of evidence.

## Tests

- `go test ./internal/ship` (contract). Its tests make git commits, so on a machine that signs
  commits run `GIT_CONFIG_GLOBAL=/dev/null go test ./internal/ship`.
