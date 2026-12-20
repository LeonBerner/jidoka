# internal/forge

The port to the code hosts Jidoka works on, and its GitHub and Forgejo adapters.

## Owns

- `internal/forge`: the `Forge`, `Step` and `Pull` ports, `RepoRef`, and the neutral pull
  request, check, merge and error states.
- `internal/forge/github`: GitHub, driven through `gh` by its `internal/ghclient`, and GitHub's
  issues as a label tracker (`NewIssues`).
- `internal/forge/forgejo`: a Forgejo server through its REST API, and its issues as a label
  tracker (`NewIssues`).
- `internal/forge/labeltracker`: the `tracker.Tracker` of a forge's issues handed to Jidoka by a
  label, written once over the `Host` port each adapter fills
  ([ADR 0021](../../docs/adr/0021-one-label-tracker-for-forge-issues.md)).
- `internal/forge/forgetest`: an in-memory forge for tests, which serves github.com, and
  `Contract`, the cases every adapter passes through a `Host` that seeds and reads its fake.
  The in-memory forge does not run them: it answers from hooks and values a test sets.

## Invariants

- Every adapter passes `forgetest.Contract` on its fake, in its `TestContract`. What every forge
  does is a case there, and an adapter's own tests check only what its host does its own way.
- Only an adapter reads a host's states and error text. It maps states to the `forge` ones and
  wraps each failure with `forge.Classify`. Callers ask `forge.IsTransient`, `IsNotFound` and
  the like, never the message.
- `RepoRef.String` parses back to the same `RepoRef`: `owner/name` on github.com,
  `host/owner/name` elsewhere. Jobs, config and source keys store that form.
- `Merge` merges only while the pull request's head is the head it was given. `PullDiff` returns
  the whole diff or an error, never a truncated diff. Both adapters read at most 8 MiB, and a diff
  over that leaves the pull request open for a person
  (`TestPullDiffOverTheLimitIsAPermanentError`, `TestPullDiffReadsThePullRequestsDiffWhole`).
- `Close` closes a pull request only while it is open and then deletes its branch, so a second
  call is no error. It never touches a merged pull request or a fork's branch (contract case
  `CloseClosesThePullRequestAndDeletesItsBranchOnce`).
- `UpdateBranch` merges the base into the branch and never rebases it. So the new head's
  parents are the old head and a commit on the base. `ship` checks this before it merges
  (contract case `ParentsAndOnBaseReadTheRepositorysCommits`).
- `Blobs` reads every path's blob ID at the one commit it names. It leaves out a path with no
  file there, and `File` answers `ErrNoFile` for such a path (contract case
  `BlobsAndFileReadTheRepositorysCommits`).
- `CheckOutput` is raw: neither masked nor cut to a prompt's size, and the change's own code may
  have written it. Only `ship.QuoteCheckOutput` puts it in a prompt. A forge that has nothing
  answers `ErrNoCheckOutput`, and any other error comes with the part that the adapter read
  (contract case `CheckOutputReadsTheLogOfAFailedCheck`,
  `TestCheckOutputKeepsTheAnnotationsWhenTheLogIsGone`).
- `RerunCheck` runs a check again at the same head and changes no code. A forge, or a check, it
  cannot run again answers `ErrCannotRerun` (contract case
  `RerunCheckRunsAFailedCheckAgainOrSaysItCannot`). GitHub runs only its own Actions jobs again.
  It uses a token made for that call alone with `githubapp.RerunPermissions`, which no run's token
  has. Forgejo cannot run a check again.
- A GitHub Actions log does not say which step a line is from, so `stepLines` goes by the step's
  times (`TestCheckOutputOfAnActionsJobIsItsFailedSteps`). `gh` prints a log with colors only with
  `--allow-escape-sequences`, which older versions do not know.
- Every comment Jidoka posts, through a `Forge`, a `Step` or a tracker, ends with `forge.Marker`,
  so its own comments never read as a person's, whichever account posted them
  (`CommentsAndLabelsGoOnThePullRequest`).
- A `ReviewComment` has an `ID` of its own across the forge's kinds of text. Compare `PostedAt`,
  not `At`, to tell what is new. A person can write a comment in a draft review up to days before
  they submit the review and anyone can read it. Forgejo's `submitted_at` is when the review
  started, so its adapter reads `updated_at`. The adapter keeps other people's replies in the
  review they answer (`TestReviewCommentsReadForgejosReviewsAsTheyWerePosted`).
- `PR.UpdatedAt` moves with every text `ReviewComments` reads, on GitHub and on Forgejo.
- `ReviewComments` and `PullCommits` read every page, oldest first, and set `Bot` for a bot's
  account (contract cases `ReviewCommentsReadReviewsTheDiffAndTheConversationOldestFirst` and
  `PullCommitsNameTheirAuthors`).
- Jidoka follows an account by its ID, so a rename keeps it (`AccountByID`). A login or ID that
  could change the path an adapter asks for names no account (`ValidLogin`, `ValidAccountID`).
  Only the forge's answer that it has no such account is `ErrNoAccount` (contract case
  `AccountByIDFollowsARename`). GitHub's lookups name no repository, so they run on the
  process's own `gh` credentials, not an installation token.
- `Permission` is the account's, by its ID. Jidoka never uses an answer about another account
  that has the login now (contract case `PermissionIsTheAccountsAndNotTheLogins`). Jidoka
  remembers an answer for at most five minutes, an answer of none for seconds, and a failure
  never. So a forge that fails leaves an error and not the last answer
  (`TestAFailingForgeGivesNoPermission`). Each replica remembers its own answers.
- `Reads` is for showing and never for writing. Its answer stands for an hour, and a no does too.
  While the forge fails with something that may pass, the answer stands for two hours
  (`TestReadsKeepsItsAnswerThroughAShortOutage`). On a public repository it asks only whether the
  account exists. Callers that ask at once share one question (`TestReadsAtOnceAskOnce`).
- `Credit` names an account by its login now and the forge's no-reply address, never the person's
  own. Forgejo shows a signed-in caller the real address, so its adapter asks for the profile
  without the token (contract case `CreditIsTheLoginNowAndNeverTheirOwnAddress`).
- `UnmetRules` never counts an approval by the starter it is given, and wants at least one by
  someone else wherever reviews are required (`NeedsOtherApproval`). It cannot tell whether the
  starter alone met a code owner rule.
- GitHub's `read` is what anyone has on a public repository. Decide on `permission`, never on
  `role_name`, which may be a custom role's.
- Forgejo's bot is no admin, so its adapter never asks for `/collaborators/{login}/permission`,
  which only an admin can ask for. Whoever can be assigned issues can write code, except the
  members of teams that explain it otherwise (`TestPermissionToWriteIsToWriteCode`). A team it needs
  and cannot see into is an error that names it
  (`TestPermissionFailsWhileATeamThatMattersIsHidden`).
- `ghclient` runs `gh` with no shell and redacts tokens from its errors
  (`TestErrorsAreClassifiedAndRedacted`).
- The label tracker decides. A `Host` only reads and writes its forge's issues. Who put
  a label on is the last label event by account ID, and is empty whenever that is not certain
  (`TestAssignmentsSayWhoLastPutEachLabelOn`). The tracker logs a claim or a status that the host
  does not take once, and never returns an error for it
  (`TestStartLogsOnceWhatTheHostDoesNotTake`).
- The Forgejo adapter reads a list until a page comes back empty. So a server that holds fewer
  items to a page than Jidoka asks for never cuts a list short. A timeline longer than the adapter
  reads fails closed (`TestForgejoIssuesReadTheWholeTimelineInShortPages`).
- Forgejo's timeline shows a label by its current name, so the Forgejo tracker matches label
  events by label ID. A label put on before it took its current name counts for no one under that
  name (`TestForgejoIssuesIgnoreALabelRenamedAfterItWentOn`).

## Tests

- `go test ./internal/forge` (unit)
- `go test ./internal/forge/labeltracker` (unit, on an in-memory host)
- `go test ./internal/forge/github` (contract, on [fakegh](../fakegh/AGENTS.md)). Its
  `TestContract` runs [the Forge contract](forgetest/contract.go).
- `go test ./internal/forge/github/internal/ghclient` (contract, on fakegh)
- `go test ./internal/forge/forgejo` (contract, on [fakeforgejo](../fakeforgejo/AGENTS.md)). Its
  `TestContract` runs the Forge contract too.
- The contract's cases and the step tests make commits and set `GIT_CONFIG_GLOBAL=/dev/null`
  themselves.
