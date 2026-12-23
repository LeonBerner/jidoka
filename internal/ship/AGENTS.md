# internal/ship

This module is the deterministic end of a job. It owns the review's verdict, the merge gate, the
repository checks, the formal checks and the tripwire. It also owns the rules for when a pull
request can merge.

## Owns

- **Push, pull request and merge.** `internal/ship` owns `review.json`, `first-review.json` and
  `merge-gate.json` with their strict readers, and the tripwire. It owns `Push` and its push guard
  (`Guard` in `guard.go`, with `DefaultPushGuard` and the strict reader `ParsePushHeld`). It also
  owns `OpenPR`, the `Merge` hand-off, `Blocker`, and `Watch`/`LookOnce`.
- **The watch.** `Watch` and `LookOnce` look at the checks of a pull request that a step handed
  over. The `jidoka push`, `pr`, `merge`, `verdict` and `gate` commands run this code inside a
  step.
- **Comments.** `comments.go` decides what comments on a job's pull request ask for. It holds
  `ReadComments`, the `/jidoka` commands, and `Batch.Quote`, which gives the comments as the
  job's log keeps them.
- **The change at a gate.** `ReadChange` in `change.go` reads the patch and the diff of a checkpoint
  into commits, files and hunks.
- **Repository checks.** `checks.go` holds `ParseRepositoryChecks`, which reads
  `.jidoka/checks.yaml`, and `RunChecks`, which runs every check and writes `checks.json`.
  `jidoka check` runs this code inside a step.
- **Failed checks.** `QuoteCheckOutput` (`check_output.go`) quotes what a failed check printed
  for the prompt of a fix run. `ParseCheckCause` (`check_cause.go`) reads why a failed check
  failed. `RerunFlaky` and the rules in `rerun.go` run a flaky or cancelled check again, and
  `LookOnce` applies them.
- **Formal checks.** `ParseFormalCheck` reads the front matter of
  `.jidoka/verify/<name>/SKILL.md`. `Verify` runs the checks that a change touches and writes
  `verify.json`, which has a strict reader. `jidoka verify` runs this code inside a step.
- **The route.** In `route.json` an agent says which playbook of the core skill it followed.
  `ReadRoute` and `ParseRoute` are its strict readers. `AddRoute` ends the body of a pull request
  with the route. `ReportRoute` is the route that a run reports when it ends.
- **Issues.** `issue.go` says how a pull request names its issue and its parent. `AddIssue`
  closes the issue in `$JIDOKA_ISSUE`. `AddPartOf` only links the issue in `$JIDOKA_PART_OF`, and
  turns a closing keyword before it into Part of. `AddParentJob` links the parent of a linked job.
- **The job and its starter.** `starter.go` names the job and who started it. `AddJob` ends the
  body of a pull request with both. `Push` puts a co-author trailer for the starter on the job's
  commits, and `OpenPR` assigns the pull request to the starter.
- **Held-out tests.** `Holdout` copies onto the work of an eval job the test files that the merged
  pull request of the replayed job changed. It runs a command and writes `holdout.json`, which has
  a strict reader (`ParseHoldout`). `jidoka holdout` runs this code inside a step.
- **Screenshots.** `AddScreenshots` pushes the screenshots of the screens that a route lists. It
  pushes them from `screenshots/` in the control directory to `ScreenshotsRef`. It shows the
  "before" of each screen beside its "after" in the body of the pull request.

## Invariants

### Who decides a merge

- No agent decides whether a change merges. `Blocker` needs auto-merge on and no hold. It needs a
  merge gate that approves at low risk, when there is a gate. It also needs an accepted review, or
  no review with `--without-review`.
- A `verify.json` holds the pull request unless every formal check passed at the head that the
  step hands over.
- `jidoka merge` hands over only as the whole command of a step (`ErrNoHandoff`).
- The tripwire is code, not judgment. It forces `human_review` at high risk, whatever the gate
  said, for any of these changes:
  - a change to CI workflows, or to local CI actions (`.github/actions/` and its Forgejo and Gitea
    twins)
  - a change to agent settings (`.claude/`, `.mcp.json`, `.codex/`)
  - a change to agent instructions (`AGENTS.md`, `AGENTS.override.md`, `CLAUDE.md`,
    `CLAUDE.local.md`) in any folder
  - a change to `CODEOWNERS` in any place that a forge reads it
  - a change to the merge policy, or to the warm workspace setup (`.jidoka/setup.yaml`)
  - a change to the repository checks (`.jidoka/checks.yaml`) or formal checks
    (`.jidoka/verify/`)
  - a change to migrations
  - newly skipped tests

### The pull request of a job

- `OpenPR` and `Merge` find the pull request of the job by its branch and its base. They never
  take a pull request from the same branch into another base for the job's
  (`TestOpenPRLeavesAPullRequestIntoAnotherBaseAlone`).
- A person can change the base of the job's pull request on the forge. The pull request that the
  job recorded, in `$JIDOKA_PR`, stays the job's while its head is the job's branch. An open pull
  request into the job's base comes before a recorded one that is not open
  (`TestJobPRTakesTheRecordedPullRequestOnlyWithTheJobsBranch`). `lookUpPR` in `engine` goes by
  the same rule.

### The head that merges

- Only the head commit that the review and the merge gate judged can merge. The commit that
  Jidoka's own branch update made from that head can merge too.
- A head that moved holds the pull request (`ErrHeadMoved`). A hand-off with no head never merges
  (`ErrNoHead`).

### The merge queue

- `LookOnce` reads only `PullRequest.Queued` and the state of the pull request, never the name of
  a forge. A pull request in the queue waits, and Jidoka never sends its merge again
  (`merge_queue_test.go`).
- The watch keeps the head that waits in the queue (`Watch.Queued`). A merge at that head is
  `Merged`, with the commit that the queue landed, so the job counts the merge as Jidoka's.
  `LookOnce` then deletes the branch. A merge at any other head is `Settled`.
- When the queue removes the pull request, it is left open.
- A new head after a branch update counts as the head of the update only in one case. Its parents
  must be the old head and a commit on the base branch. The diff of the pull request must also
  make the edits that it made at the old head (`editsOf`). Any other new head leaves the pull
  request for a person.
- A merge that got no answer keeps its head in `Watch.MergeSent`. A later look that finds the
  pull request merged at that head returns `Merged`, not `Settled`, so the job counts the merge
  as Jidoka's (`TestLookAfterAMergeWithNoAnswerReturnsMerged`).

### Checks

- `RunChecks` reads the checks from the base branch, never from the change. It runs them all,
  even after one fails.
- A checks file that `RunChecks` cannot read is an error and leaves no `checks.json`, so
  `check.sh` starts no agent for it.
- `RunChecks` masks `checks.json` before it cuts it, because the runner masks only the log.
  `checks.json` always fits a control file (`checks_test.go`).
- `Verify` reads the formal checks from the base branch, never from the change. A check that
  `Verify` cannot read fails on every change. `Verify` itself fails only when it cannot read the
  repository.
- `LookOnce` never waits. A running check returns `Waiting`, and the engine looks again.
- `LookOnce` never merges past a check that the base branch's rules require and that did not run.
  It waits for the check until `StartGrace` ends, and then leaves the pull request open
  (`TestLookWaitsForARequiredCheckThatHasNotRunAndThenLeavesItOpen`). The rules apply on every
  forge, even when Jidoka's account may bypass them.
- One check stays pending for at most `PendingLimit`, on every forge. Then `LookOnce` leaves the
  pull request open and offers PR Steward no fix run. A failed check comes first
  (`pending_test.go`).
- `Watch.Pending` has one clock for each pending check, by name and link. A clock ends when its
  check is not pending, is gone or has a new link. A clock holds the time of the first look, not an
  age, so a look that finds nothing new does not change the watch.
- `QuoteCheckOutput` masks before it cuts, so no part of a secret is left at the cut. It puts all
  that a check printed in one code fence that nothing in the output can close
  (`check_output_test.go`).
- `ParseCheckCause` reads `check-cause.json` strictly: one object, known fields, a known cause and
  one sentence of evidence.

### Running a check again

- A check runs again (`rerun.go`) only at the head of the watch, and only with no push.
- A check runs again at most `MaxReruns` times for a head, flaky and cancelled runs together.
  Then it must pass like any other check before a merge.
- A failure in a test file that the change adds or edits never runs again as flaky, whatever the
  agent said. This holds for a file that the agent named, that the check annotated or that its
  log names.
- A forge that cannot run a check again leaves a flaky check for a person, and a cancelled check
  failed (`rerun_test.go`).

### Push and the push guard

- `Push` pushes nothing in which the push guard finds something, or that the guard cannot check,
  unless a person allowed it.
- The guard reads the change past what a step can set in `.git/config` and `.gitattributes`
  (`TestTheRepositorysGitConfigurationHidesNothingFromTheGuard`). It reads every commit that the
  push sends, not only the net change. A finding names a place and never the value of a secret.
- The protected paths of the push guard and of the tripwire are two lists on purpose. One list
  holds what acts once it is pushed. The other holds what no merge gate can approve.
- `Push` changes only commits that are on no branch of `origin`, and the guard reads them after
  each change. It leaves a merge, a commit that someone else made and a signed commit as they are.
  To name the starter, it changes only the message and the parents.
- When the job's branch moved, `Push` rebases these commits once (`rebase.go`) and pushes a second
  time, never a third. It never forces a push. After a rebase that fails, `HEAD` and the files in
  the workspace are as they were (`rebase_test.go`).
- The fetch before a rebase also moves the base branch. Otherwise the guard takes the base
  branch's commits for the job's change
  (`TestTheGuardDoesNotTakeTheBaseBranchForTheJobsChange`).
- No failure to name the starter stops a push or a pull request (`starter_test.go`).

### Comments

- `ReadComments` decides what the comments on a pull request ask for. It reads no clock and no
  forge (`comments_test.go`).
- A command is only the first line of a comment by a counted person. A comment by a bot is a
  finding, and so is anything else that the bot writes. A bot gives no commands.
- `ReadComments` never reads a text with `forge.Marker`.
- `Batch.Wait` means that the pull request must not merge yet.

### Issues and routes

- A body with `$JIDOKA_PART_OF` never closes that issue, because no closing keyword stays before
  it (`TestAPullRequestThatIsPartOfAnIssueNeverClosesIt`).
- The names that a route takes are the file names of the core skill
  (`TestRouteNamesMatchTheCoreSkill`).

### Held-out tests

- One table, `testFilePatterns`, says what a test file is. `Holdout` and the tripwire both read
  it.
- `Holdout` holds out only the files that the own commits of the replayed job changed. Those
  commits are the first-parent line of the head of its pull request since the base commit of the
  eval job, without merges. Tests that its base branch brought in therefore stay out.
- `Holdout` never copies a file that holds code that its tests check, such as a Rust file.
- `Holdout` removes any `holdout.json` first. It fails, and writes none, only when it cannot fetch
  the pull request or write the file. Tests that fail are a result (`holdout_test.go`).

### Screenshots

- The screenshots ref holds one commit with no parent. The commit holds a `screens.json` of the
  screens that it shows, and only their PNGs.
- Each PNG is a regular file under 5 MiB that starts with the PNG signature. The PNGs are the
  files that `route.json` lists.
- For a screen that the route lists without a "before", the commit also holds the "before" that
  the ref held under the same name. Jidoka checks that file again.
- Screenshots never stop a pull request from opening. A "before" that cannot be shown leaves its
  screen with the "after" and the reason.
- The body never quotes git, because the errors of git can name the remote
  (`TestScreenshotsThatCannotBeShownSayWhy`, `TestABeforeThatCannotBeShownSaysWhy`).

## Tests

- `go test ./internal/ship` (contract). Its tests make git commits. On a machine that signs
  commits, run `GIT_CONFIG_GLOBAL=/dev/null go test ./internal/ship`.
