# internal/forge

This module is the port to the code hosts that Jidoka works on, with its GitHub and Forgejo
adapters.

## Owns

- **The port.** `internal/forge` holds the `Forge`, `Step` and `Pull` ports and `RepoRef`. It also
  holds the neutral states of a pull request, a check, a merge and an error.
- **GitHub.** `internal/forge/github` drives GitHub through `gh`, by its `internal/ghclient`. It
  also reads the issues of GitHub as a label tracker (`NewIssues`).
- **Forgejo.** `internal/forge/forgejo` drives a Forgejo server through its REST API. It also
  reads the issues of Forgejo as a label tracker (`NewIssues`).
- **The label tracker.** `internal/forge/labeltracker` is the `tracker.Tracker` of the issues
  that a person hands to Jidoka with a label on a forge. It is written once, over the `Host`
  port that each adapter fills
  ([ADR 0021](../../docs/adr/0021-one-label-tracker-for-forge-issues.md)).
- **The test forge.** `internal/forge/forgetest` holds an in-memory forge for tests, which serves
  github.com. It also holds `Contract`: the cases that every adapter passes, through a `Host`
  that seeds and reads its fake. The in-memory forge does not run the cases, because it answers
  from hooks and values that a test sets.

## Invariants

### Adapters

- Every adapter passes `forgetest.Contract` on its fake, in its `TestContract`. What every forge
  does is a case there. An adapter's own tests check only what its host does in its own way.
- Only an adapter reads the states and the error text of a host. It maps states to the `forge`
  states, and wraps each failure with `forge.Classify`. Callers ask `forge.IsTransient`,
  `IsNotFound` and the like, never the message.
- `ghclient` runs `gh` with no shell, and redacts tokens from its errors
  (`TestErrorsAreClassifiedAndRedacted`).
- `RepoRef.String` parses back to the same `RepoRef`: `owner/name` on github.com, and
  `host/owner/name` elsewhere. Jobs, config and source keys store that form.

### Pull requests and merges

- `FindPR` and `BranchPR` find a pull request by its head and its base, never by its head alone.
  A branch can have pull requests into more than one base. An empty base is the default branch,
  which each adapter reads as its `CreatePR` does (contract case
  `FindPRAndBranchPRFindOnlyThePullRequestIntoTheBase`).
- Forgejo before v15 ignores the filters of a list. The Forgejo adapter therefore compares the
  head and the base of each pull request itself.
- `PRByNumber` reads a pull request whatever its base, and gives no head for the pull request of
  a fork. `engine` and `ship` own the rule that says when a number names the pull request of a
  job (contract case `PRByNumberReadsAPullRequestWhateverItsBase`).
- `Merge` merges only while the head of the pull request is the head that it was given.
- Where the base branch has a merge queue, `Merge` puts the pull request in the queue and returns
  `Queued`. It leaves the branch, and a pull request in the queue already is no error. A forge
  with no merge queue never returns `Queued`, and merges with a merge commit (contract case
  `MergeWithNoQueueMergesAndNamesTheMergeCommit`). Only the GitHub adapter knows the queue. It
  reads `isMergeQueueEnabled` and `isInMergeQueue` by GraphQL, and never sends `--delete-branch`
  to a queue (`TestMergeOnABranchWithAMergeQueuePutsThePullRequestInTheQueue`).
- GitHub reads a pull request into a branch with a merge queue as blocked. The GitHub adapter
  reads it as ready, and `UnmetRules` still names the reviews and checks that the rules want.
- `DeleteBranch` deletes only the branch of a merged pull request, and only once. It leaves a
  fork's branch alone (contract case `DeleteBranchDeletesOnlyTheBranchOfAMergedPullRequest`). On
  GitHub it leaves the branch to a repository that deletes branches on a merge.
- A host can merge a pull request and lose the answer. So callers merge through `forge.PullOn`,
  never through an adapter. After an error that can pass, `Pull.Merge` reads the pull request
  again. A pull request merged at the head that it was given is no error. One in the merge queue
  at that head returns `Queued`
  (`TestMergeReadsThePullRequestBackOnlyAfterAnErrorThatCanPass`, contract case
  `MergeReadsThePullRequestBackWhenTheAnswerIsLost`).
- `PullDiff` returns the whole diff or an error, never a diff that is cut short. Both adapters
  read at most 8 MiB. A diff over that size leaves the pull request open for a person
  (`TestPullDiffOverTheLimitIsAPermanentError`, `TestPullDiffReadsThePullRequestsDiffWhole`).
- `Close` closes a pull request only while it is open, and then deletes its branch. A second call
  is therefore no error. `Close` never touches a merged pull request or the branch of a fork
  (contract case `CloseClosesThePullRequestAndDeletesItsBranchOnce`).
- `UpdateBranch` merges the base into the branch and never rebases it. The parents of the new head
  are therefore the old head and a commit on the base. `ship` checks this before it merges
  (contract case `ParentsAndOnBaseReadTheRepositorysCommits`).
- `MergedPRs` finds the pull request of each commit that a merge, a squash or a rebase brought in.
  It never names one for a direct push (contract case
  `MergedPRsFindsTheCommitsOfAMergeASquashAndARebase`). Forgejo knows only the last commit of a
  merge. For another commit, the Forgejo adapter searches the default branch, within
  `maxListPages` and `maxRebased`. It can therefore miss an old commit.
- `BranchExists` finds a branch only by its exact name, never by a prefix or by an old name. GitHub
  answers for a renamed branch under its old name, so the GitHub adapter asks for the ref (contract
  case `BranchExistsFindsOnlyABranchWithThatName`).
- `Blobs` reads the blob ID of every path at the one commit that it names. It leaves out a path
  with no file there, and `File` answers `ErrNoFile` for such a path (contract case
  `BlobsAndFileReadTheRepositorysCommits`).

### Checks

- `CheckOutput` is raw. It is not masked, it is not cut to the size of a prompt, and it can come
  from the code of the change. Only `ship.QuoteCheckOutput` puts it in a prompt.
- A forge that has no check output answers `ErrNoCheckOutput`. Any other error comes with the part
  that the adapter read (contract case `CheckOutputReadsTheLogOfAFailedCheck`,
  `TestCheckOutputKeepsTheAnnotationsWhenTheLogIsGone`).
- A GitHub Actions log does not say which step a line is from, so `stepLines` goes by the times
  of the steps (`TestCheckOutputOfAnActionsJobIsItsFailedSteps`). `gh` prints a log with colors
  only with `--allow-escape-sequences`, which older versions do not know.
- `RerunCheck` runs a check again at the same head, and changes no code. A forge or a check that
  it cannot run again answers `ErrCannotRerun` (contract case
  `RerunCheckRunsAFailedCheckAgainOrSaysItCannot`).
- GitHub runs only its own Actions jobs again. It uses a token made for that call alone, with
  `githubapp.RerunPermissions`, which the token of no run has. Forgejo cannot run a check again.

### Comments and reviews

- Every comment that Jidoka posts ends with `forge.Marker`, through a `Forge`, a `Step` or a
  tracker. Its own comments therefore never read as the comments of a person, whichever account
  posted them (`CommentsAndLabelsGoOnThePullRequest`).
- A `ReviewComment` has an `ID` of its own across the kinds of text of the forge.
- Compare `PostedAt`, not `At`, to tell what is new. A person can write a comment in a draft
  review days before they submit the review and anyone can read it.
- The `submitted_at` of Forgejo is when the review started, so its adapter reads `updated_at`.
  The adapter keeps the replies of other people in the review that they answer
  (`TestReviewCommentsReadForgejosReviewsAsTheyWerePosted`).
- `PR.UpdatedAt` moves with every text that `ReviewComments` reads, on GitHub and on Forgejo.
- `ReviewComments` and `PullCommits` read every page, oldest first. They set `Bot` for the account
  of a bot (contract cases `ReviewCommentsReadReviewsTheDiffAndTheConversationOldestFirst` and
  `PullCommitsNameTheirAuthors`).
- The engine acts only on text newer than the last that it read. So it never comes back to a
  comment that a read skipped. The adapters therefore read each list of `ReviewComments` that has
  pages through `forge.ReadPages` (`TestReviewCommentsReadEveryTextWhenAListMoves` in each). GitHub
  says in its `Link` header whether a list goes on.

### Accounts and permissions

- Jidoka follows an account by its ID, so a rename keeps it (`AccountByID`).
- A login or an ID that could change the path that an adapter asks for names no account
  (`ValidLogin`, `ValidAccountID`). Only the answer of the forge that it has no such account is
  `ErrNoAccount` (contract case `AccountByIDFollowsARename`).
- The lookups of GitHub name no repository, so they run on the process's own `gh`
  credentials, not on an installation token.
- `Permission` is the permission of the account, by its ID. Jidoka never uses an answer about
  another account that has the login now (contract case
  `PermissionIsTheAccountsAndNotTheLogins`).
- `ReadsAll` decides what leaves Jidoka, and `Reads` only what Jidoka shows. A Forgejo team can give
  the issues without the code, so `ReadsAll` reads the units of each team. It fails when a team that
  matters is hidden (`TestReadsAllNeedsTheCodeAndNotOnlyTheIssues`).
- `ReadThrough` sends only what `readable` lists. Forgejo shows its bot more than a reader sees, so an
  addition must show nothing of another repository and nothing that needs write access
  (`TestReadThroughPassesOnOnlyReadsOfTheRepository`).
- Jidoka remembers a `Permission` answer for at most five minutes, an answer of none for seconds,
  and a failure never. A forge that fails therefore leaves an error and not the last answer
  (`TestAFailingForgeGivesNoPermission`). Each replica remembers its own answers.
- `Reads` is for showing, and never for writing. Its answer stands for an hour, and a no stands
  for an hour too. While the forge fails with an error that can pass, the answer stands for two
  hours (`TestReadsKeepsItsAnswerThroughAShortOutage`).
- On a public repository, `Reads` asks only whether the account exists. Callers that ask at the
  same time share one question (`TestReadsAtOnceAskOnce`).
- `Credit` names an account by its login now and the no-reply address of the forge, never the
  person's own address. Forgejo shows the real address to a caller who is signed in, so its
  adapter asks for the profile without the token (contract case
  `CreditIsTheLoginNowAndNeverTheirOwnAddress`).
- `RequiredChecks` lists the checks that the rules of the base branch want, whether or not they
  ran. GitHub takes the union of the rulesets and the classic branch protection. It reads the
  protection from the branch, because `/protection` wants an admin. Forgejo's
  `status_check_contexts` are globs. A read that fails is an error, never an empty list.
- `UnmetRules` names each required check that matches no check of the head (`forge.NotRun`), on
  every forge. `gh pr checks --required` leaves out a required check with no run, so GitHub reads
  the rules too (contract case `UnmetRulesNameARequiredCheckThatHasNotRun`).
- `UnmetRules` never counts an approval by the starter that it is given. It wants at least one
  approval by someone else wherever reviews are required (`NeedsOtherApproval`). It cannot tell
  whether the starter alone met a code owner rule.
- The `read` of GitHub is what anyone has on a public repository. Decide on `permission`, never on
  `role_name`, which can be the name of a custom role.
- The bot of Forgejo is no admin. Its adapter therefore never asks for
  `/collaborators/{login}/permission`, which only an admin can ask for.
- On Forgejo, whoever can be assigned issues can write code, except the members of teams that
  say otherwise (`TestPermissionToWriteIsToWriteCode`). A team that the adapter needs and cannot
  see into is an error that names the team
  (`TestPermissionFailsWhileATeamThatMattersIsHidden`).

### The label tracker

- The label tracker decides. A `Host` only reads and writes the issues of its forge.
- Who put a label on is the last label event, by account ID. It is empty whenever that is not
  certain (`TestAssignmentsSayWhoLastPutEachLabelOn`).
- The tracker logs once a claim or a status that the host does not take. It never returns an
  error for it (`TestStartLogsOnceWhatTheHostDoesNotTake`).
- The Forgejo adapter reads a list until a page comes back empty. A server that holds fewer items
  on a page than Jidoka asks for therefore never cuts a list short. A timeline longer than the
  adapter reads fails closed (`TestForgejoIssuesReadTheWholeTimelineInShortPages`).
- A `Host` says when its list of labelled issues is longer than it read (`more`). The tracker
  never takes a part of a list for the whole list:
  - `Assignments` then returns no issue from the update time of the first issue left out, in
    any repository. The next poll reads the rest
    (`TestAssignmentsPastTheHostsLimitComeInTheNextPoll`,
    `TestAssignmentsStopAtTheFirstIssueAnyRepositoryLeftOut`).
  - `Replies` then reads each issue with a comment that the list does not hold
    (`TestRepliesComeFromAnIssueTheHostsListLeftOut`).
- A list that a host serves by page number can move between two pages. An item is then on no page
  that the adapter gets. So `Labelled`, `Comments` and `LabelEvents` read through
  `forge.ReadPages`, with an ID for each item:
  - It reads each page again after the page that follows it, and compares the IDs. If they
    differ, it reads the list again from page 1
    (`TestReadPagesReturnsEveryItemThatStayed`).
  - A list that moves during each of three reads is a `Transient` error, never a part of the
    list. The cursor of the poller then stays
    (`TestReadPagesFailsWhenTheListMovesDuringEachRead`).
  - The ID of an item does not change with an edit, so an edit does not start the read again.
- GitHub lists the issues that were updated first, so a part of its list holds the oldest ones.
  Forgejo lists the issues that were created last first, and only a newer Forgejo takes a
  sort. So the Forgejo adapter reads the issues updated after a time to the end of the list
  (`TestForgejoIssuesPastEightPagesAreAllRead`).
- The timeline of Forgejo shows a label by its current name, so the Forgejo tracker matches label
  events by label ID. A label that was put on before it took its current name counts for no one
  under that name (`TestForgejoIssuesIgnoreALabelRenamedAfterItWentOn`).

## Tests

- `go test ./internal/forge` (unit)
- `go test ./internal/forge/labeltracker` (unit, on an in-memory host)
- `go test ./internal/forge/github` (contract, on [fakegh](../fakegh/AGENTS.md)). Its
  `TestContract` runs [the Forge contract](forgetest/contract.go).
- `go test ./internal/forge/github/internal/ghclient` (contract, on fakegh)
- `go test ./internal/forge/forgejo` (contract, on [fakeforgejo](../fakeforgejo/AGENTS.md)). Its
  `TestContract` runs the Forge contract too.
- The cases of the contract and the step tests make commits. They set
  `GIT_CONFIG_GLOBAL=/dev/null` themselves.
