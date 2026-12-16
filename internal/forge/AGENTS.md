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
  The in-memory forge does not run them: it answers from hooks and values a test sets, so it
  has no Git history to read or clone, no forks and no failures to inject.

## Invariants

- Every adapter passes `forgetest.Contract` on its fake, in its `TestContract`. What every forge
  does is a case there, and an adapter's own tests check only what its host does its own way.
- Only an adapter reads a host's states and error text. It maps states to the `forge` ones and
  wraps each failure with `forge.Classify`. Callers ask `forge.IsTransient`, `IsNotFound` and
  the like, never the message.
- The port imports nothing else in Jidoka. An adapter imports only `internal/forge/...`,
  `internal/tracker` and the shared kernel. `TestImportsFollowTheDependencyRule` in
  [archtest](../archtest/AGENTS.md) enforces both.
- `RepoRef.String` parses back to the same `RepoRef`: `owner/name` on github.com,
  `host/owner/name` elsewhere. Jobs, config and source keys store that form.
- `Blobs` names the commit a branch or commit names and reads every path's blob ID at that one
  commit, leaving out a path with no file there, such as a missing one or a directory. `File`
  reads a file at a commit, and a path with no file is `ErrNoFile`
  (contract case `BlobsAndFileReadTheRepositorysCommits`).
- `Merge` merges only while the pull request's head is the head it was given. `PullDiff` returns
  the whole diff or an error, never a truncated diff.
- `Close` reads the pull request first, closes it only while it is open and then deletes its
  branch, so a second call finds both done and is no error. It never touches a merged pull
  request or a fork's branch (contract case `CloseClosesThePullRequestAndDeletesItsBranchOnce`).
- `UpdateBranch` merges the base into the branch and never rebases it, so the new head's
  parents are the old head and a commit on the base, which `Parents` and `OnBase` read back
  (contract case `ParentsAndOnBaseReadTheRepositorysCommits`).
- `ReviewComments` returns what was written on a pull request, oldest first: review texts,
  comments on its diff and comments on the pull request, each with its author, a link, and
  `Bot` set for a bot's account (GitHub's `Bot` type or `[bot]` login, Forgejo's handle).
  `PullCommits` names each commit's forge account, or none when the forge matched no account
  to its author (contract cases `ReviewCommentsReadReviewsTheDiffAndTheConversationOldestFirst`
  and `PullCommitsNameTheirAuthors`). Both read every page: Forgejo's `TestContract` runs on a
  fake that holds two items to a page.
- `Account` finds the account that has a login now, and `AccountByID` the account with an ID
  under the login it has now, so a rename is followed by ID. A login or ID that could change
  the path an adapter asks for names no account (`ValidLogin`, `ValidAccountID`). Only the
  forge's answer that it has no such account is `ErrNoAccount`; any other failure keeps its
  kind (contract case `AccountByIDFollowsARename`). GitHub's lookups name no repository, so they run on
  the process's own `gh` credentials, not an installation token.
- `ghclient` runs `gh` with no shell and redacts tokens from its errors
  (`TestErrorsAreClassifiedAndRedacted`).
- The label tracker decides; a `Host` only reads and writes its forge's issues. Every comment it
  posts ends with `<!-- jidoka -->`, so its own comments never read as a person's reply. Who put
  a label on is the last label event by account ID, and is empty whenever that is not certain: no
  event, an account that is gone, a label that came off last, a timeline longer than the host
  reads (`ErrLongTimeline`) or a label renamed after it went on
  (`TestAssignmentsSayWhoLastPutEachLabelOn`). A claim or a status the host does not take is
  logged once, never an error (`TestStartLogsOnceWhatTheHostDoesNotTake`).
- The label tracker imports only `internal/forge` and `internal/tracker`.
- The Forgejo adapter reads a list until a page comes back empty, so a server that holds fewer
  items to a page than Jidoka asks for never cuts a list short. A list longer than its caller
  reads says so, and the timeline then fails closed
  (`TestForgejoIssuesReadTheWholeTimelineInShortPages`).
- Forgejo's timeline shows a label by its current name, so the Forgejo tracker matches label
  events by label ID, and a label put on before it took its current name, as
  `tracker.LabelNames` saw it, counts for no one under that name
  (`TestForgejoIssuesIgnoreALabelRenamedAfterItWentOn`).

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
