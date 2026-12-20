# 0025: A review is told what earlier reviews found

*   **Status:** Accepted
*   **Date:** 2026-12-17

## Context

A job can get many reviews:

- by `review`, and again after `revise`
- by `final-review` in the merge gate run
- in every fix run that PR Steward or a comment starts.

Each review began from nothing. It raised settled findings again in other words, and did not know
which fixes to check.

[ADR 0019](0019-the-merge-gate-runs-as-a-run-of-its-own.md) starts the merge gate run in a fresh
workspace and control directory, so that nothing an earlier step wrote decides a merge. A history of
reviews is something an earlier step wrote.

## Options

| | The merge gate run gets the history (chosen) | Only the runs before it do | Read the reviews from the pull request |
| --- | --- | --- | --- |
| `final-review` checks earlier findings | Yes | No, and it is the review whose repeats hold a pull request | Yes |
| What an earlier step can reach in the merge gate run | Text its review agent reads, besides the diff and the prompt | Nothing new | The same text |
| Where it works | Every forge and runner | Every forge and runner | Only with a pull request, and it needs the forge token |

## Decision

- **A run reports its reviews.** After each step, the runner looks at `review.json` and
  `first-review.json`, with the head that was checked out. It reports each review once, with the
  reviser's last marks. It masks secrets, then cuts. The control plane checks the bounds and keeps
  the reviews with the run.
- **Every later run of the job gets them** as `prompts/review-history.json`, oldest first, the
  newest 64 KiB. The file comes with the factory's files, so every runner kind delivers it and a
  sandboxed step cannot change it. A job with no earlier review gets no file.
- **The merge gate run gets them too.** This fits ADR 0019 because the history has no path to the
  merge:
  - `jidoka merge` and `jidoka verdict` read only `review.json` in the run's own control
    directory, and `review.sh` removes that file before it reviews. A missing review still holds
    the pull request.
  - The control plane takes the verdict only from the merge gate run's hand-off, never from a
    run's reported reviews.
- **The history is a claim.** `agents/review.md` tells the reviewer to read the diff first. Then the
  reviewer checks every fix marked addressed, and the reason for each declined finding. A declined
  finding stays settled only when the reason holds in the code.

## Consequences

- An agent that can write `review.json` can put text in front of the final reviewer, such as a
  false reason to drop a finding. It could already do that in the diff that the reviewer reads.
  The checks that hold whatever the reviewer says are unchanged: the tripwire, the forge's checks
  and the head check.
- A finding left for a good reason stops coming back, so fewer pull requests wait on one that was
  answered.
- A factory with its own review agent gets the file, but it must tell its agent to read it.

- A job's oldest reviews drop out once the newest fill the limit.
