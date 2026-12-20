# internal/ship

The deterministic end of a job: the review's verdict, the merge gate, the repository and
formal checks, the tripwire, and the rules for when a pull request can merge.

## Owns

- `internal/ship`: `review.json`, `first-review.json` and `merge-gate.json` and their strict
  readers, and the tripwire. It also owns `Push` and its push guard (`Guard` in `guard.go`, with
  `DefaultPushGuard` and the strict reader `ParsePushHeld`), `OpenPR`, the `Merge` hand-off,
  `Blocker`, and `Watch`/`LookOnce`. `Watch` and `LookOnce` look at the checks of a pull request
  that a step handed over. The `jidoka push`, `pr`, `merge`, `verdict` and `gate`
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
- Formal checks. `ParseFormalCheck` reads the front matter of `.jidoka/verify/<name>/SKILL.md`.
  `Verify` runs the checks that a change touches and writes `verify.json`, which has a strict
  reader. `jidoka verify` runs this code inside a step.
- `route.json`, where an agent says which playbook of the core skill it followed, and its strict
  reader (`ReadRoute`, `ParseRoute`). `AddRoute` ends a pull request's body with the route.
  `ReportRoute` is the route that a run reports when it ends.
- How a pull request names its issue and its parent (`issue.go`). `AddIssue` closes the issue in
  `$JIDOKA_ISSUE`. `AddPartOf` only links the issue in `$JIDOKA_PART_OF`, and turns a closing
  keyword before it into Part of. `AddParentJob` links a linked job's parent.
- Who started the job (`starter.go`): `AddStarter`, which ends a pull request's body with them,
  and the co-author trailer that `Push` puts on the job's commits. `OpenPR` assigns the pull request to them.
- An eval's held-out tests. `Holdout` copies the test files that the replayed job's merged pull
  request changed onto an eval job's work. It runs a command and writes `holdout.json`, which has
  a strict reader (`ReadHoldout`, `ParseHoldout`). `jidoka holdout` runs this code inside a step.
- The screens that a route lists. `AddScreenshots` pushes their screenshots from the control
  directory's `screenshots/` to `ScreenshotsRef`. It shows each screen's "before" beside its
  "after" in the pull request's body.

## Invariants

- No agent decides whether a change merges. `Blocker` needs auto-merge on, no hold, a merge
  gate (when there is one) that approves at low risk, and an accepted review, or no review
  with `--without-review`. A `verify.json` holds the pull request unless every formal check
  passed at the head it hands over.
- `RunChecks` reads the checks from the base branch, never from the change, and runs them all even
  after one fails. A file it cannot read is an error and leaves no `checks.json`, so `check.sh`
  starts no agent for it. `RunChecks` masks `checks.json` before it cuts it, because the runner
  masks only the log. `checks.json` always fits a control file (`checks_test.go`).
- `Verify` reads the formal checks from the base branch, never from the change. A check that
  `Verify` cannot read fails on every change. `Verify` itself fails only when it cannot read the
  repository.
- Only the head commit that the review and the merge gate judged can merge, or the commit that
  Jidoka's own branch update made from it. A head that moved holds the pull request
  (`ErrHeadMoved`), and a hand-off with no head never merges (`ErrNoHead`). A new head after a
  branch update counts as the update's only when its parents are the old head and a commit on the
  base branch. The pull request's diff must also make the edits that it made at the old head
  (`editsOf`). Any other new head leaves the pull request for a person.
- `jidoka merge` hands over only as a step's whole command (`ErrNoHandoff`).
- The names a route takes are the core skill's file names (`TestRouteNamesMatchTheCoreSkill`).
- One table, `testFilePatterns`, says what a test file is. `Holdout` and the tripwire both read
  it.
- The screenshots ref holds one commit with no parent. The commit holds a `screens.json` of the
  screens that it shows, and only their PNGs. Each PNG is a regular file under 5 MiB that starts
  with the PNG signature. The PNGs are the files that `route.json` lists. For a screen that the
  route lists without a "before", they also hold the "before" that the ref held under the same
  name, checked again. Screenshots never stop a pull request from opening. A "before" that cannot
  be shown leaves its screen with the "after" and the reason. The body never quotes git, because
  git's errors can name the remote (`TestScreenshotsThatCannotBeShownSayWhy`,
  `TestABeforeThatCannotBeShownSaysWhy`).
- The tripwire is code, not judgment. It forces `human_review` at high risk, whatever the gate
  said, for any of these:
  - a change to CI workflows
  - a change to agent settings (`.claude/`, `.mcp.json`, `.codex/`)
  - a change to the merge policy, or to the warm workspace setup (`.jidoka/setup.yaml`)
  - a change to the repository checks (`.jidoka/checks.yaml`) or formal checks
    (`.jidoka/verify/`)
  - a change to migrations
  - newly skipped tests
- `Push` pushes nothing in which the push guard finds something, or that it cannot check, unless a
  person allowed it. The guard reads the change past what a step can set in `.git/config` and
  `.gitattributes` (`TestTheRepositorysGitConfigurationHidesNothingFromTheGuard`). It reads every
  commit that the push sends, not only the net change. A finding names a place and never a
  secret's value.
- `Push` changes only commits that are on no branch of `origin`. In them it changes only the
  message and the parents, before the guard reads them. It leaves a merge, a commit that someone
  else made and a signed commit as they are. No failure to name the starter stops a push or a pull
  request (`starter_test.go`).
- The push guard's protected paths and the tripwire's are two lists on purpose. One list holds
  what acts once pushed. The other holds what no merge gate can approve.
- `Holdout` holds out only the files that the replayed job's own commits changed. Those commits
  are the first-parent line of its pull request's head since the eval job's base commit, without
  merges. So tests that its base branch brought in stay out. It never copies a file that holds
  code that its tests check, such as a Rust file. It removes any `holdout.json` first. It fails,
  and writes none, only when it cannot fetch the pull request or write the file. Tests that fail
  are a result (`holdout_test.go`).
- `ReadComments` decides what comments on a pull request ask for, and reads no clock and no forge.
  A command is only the first line of a counted person's comment. A bot's comment is a finding,
  and so is anything else that it writes. `ReadComments` never reads a text with `forge.Marker`. `Batch.Wait` means the
  pull request must not merge yet (`comments_test.go`).
- `QuoteCheckOutput` masks before it cuts, so no part of a secret is left at the cut. It puts all
  that a check printed in one code fence that nothing in it can close (`check_output_test.go`).
- A body with `$JIDOKA_PART_OF` never closes that issue: no closing keyword stays before it
  (`TestAPullRequestThatIsPartOfAnIssueNeverClosesIt`).
- `LookOnce` never waits. A running check returns `Waiting` and the engine looks again.
- A check runs again (`rerun.go`) only at the watch's head and with no push. It runs again at
  most `MaxReruns` times for a head, flaky and cancelled together. Then it must pass like any
  other check before a merge. A failure in a test file that the change adds or edits never runs
  again as flaky, whatever the agent said. This holds for a file that the agent named, that the
  check annotated or that its log names. A forge that cannot run a check again leaves a flaky
  check for a person and a cancelled check failed (`rerun_test.go`).
- `ParseCheckCause` reads `check-cause.json` strictly: one object, known fields, a known cause and one
  sentence of evidence.

## Tests

- `go test ./internal/ship` (contract). Its tests make git commits. On a machine that signs
  commits, run `GIT_CONFIG_GLOBAL=/dev/null go test ./internal/ship`.
