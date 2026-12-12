---
name: merge-rule
description: Use when changing what lets Jidoka merge a pull request or offer PR Steward a fix run, in Blocker, NewWatch and LookOnce, the hand-off Complete takes from a merge gate run, or the looks lookAt takes.
tool: go
command: just verify-merge-rule
covers:
  - internal/ship/watch.go
  - internal/ship/merge.go#Blocker
  - internal/ship/gate.go#Gate.Allows
  - internal/ship/gate.go#gateBlocker
  - internal/ship/review.go#mergeBlocker
  - internal/ship/tripwire.go#TripwireFindings
  - internal/ship/tripwire.go#diffLines
  - internal/ship/push.go#Push
  - internal/engine/merge_gate.go
  - internal/engine/engine.go#Engine.Complete
  - internal/engine/pulls.go
  - internal/factory/merge.go
  - internal/jobs/decide.go#outcome
sync_commit: 83b1fef2c4d162facf1f4d872f61f576988471ee
---

# Merge rule

The `TestMergeRule` tests check when Jidoka merges a pull request and when it offers PR Steward a
fix run. The two in `internal/ship/merge_rule_test.go` search every hand-off and every history of
its pull request they can reach, and call the real `NewWatch` and `LookOnce` at each look. The
three in `internal/engine/merge_rule_test.go` run short job histories through the real `Complete`
and `lookAt`, with the job store, the factory and the live settings. The check is in Go, not
TLA+, because the rule is a decision over one pull request's observed states, with no concurrent
actors to model. A search that calls the real functions cannot drift from them.

## Properties

- **A merge needs auto-merge, a low-risk gate and passing checks at the head.** `LookOnce` calls
  `Merge` only for a hand-off with `github.auto_merge` on, no hold, a merge gate that approved at
  low risk, and an accepted review or none in a pipeline that merges without one. A hand-off with
  no merge gate verdict merges only when its merge step has no `--require-gate`. The merge names
  the head the review saw or the one Jidoka's own branch update made, and that head is the pull
  request's head. A new head after a branch update is the update's only when its parents are the
  old head and a commit on the base branch, as the forge reports them, and the pull request's diff
  makes the edits it made at the old head. Every check on it passed, every check seen before a
  branch update came back on it, and the tripwire found nothing in the forge's diff. The control plane reads the merge step's
  flags from the factory, never from the run, and applies its own `github.auto_merge` at the
  hand-off and at every look. Harm if broken: a change that no review or merge gate approved, or
  whose checks failed or never ran, lands on the base branch.
- **Only a merge gate run hands a pull request over.** `Complete` starts a wait to merge
  (`Job.Shipping`) only for the merge gate run's hand-off. It ignores a hand-off from PR Steward's
  fix run, and from the run that opened the pull request in every pipeline, even one whose merge
  step has no merge gate run. Only the merge gate run carries the merge step (`runPart`). A
  hand-off that names another head than the run was given, or none, is held. Harm if broken: a
  run whose agents could change the files the merge step reads decides what merges.
- **PR Steward never overwrites a commit a person pushed.** A look offers PR Steward a fix run
  (`Look.Steward`) only while the pull request's head is one Jidoka may merge: the head the merge
  gate run judged, or one Jidoka's branch update made from it. A commit a person pushed, during
  the merge gate run or after it, leaves the pull request for them with no fix run, whether its
  checks failed or it conflicts. The watch a hand-off starts names the merge gate run's head,
  whatever head the run reported. The fix run pushes with `jidoka push`, which never forces, so a
  commit pushed after its checkout makes its push fail. Harm if broken: an agent rewrites or
  builds on a person's work, and the result merges as Jidoka's.

## Bounds

The ship search tries 448 hand-offs: `github.auto_merge` on and off, a hold or none, no merge gate
verdict or each decision at each risk, each review verdict or none, with and without
`--without-review`, and a head or none. They start 18 distinct watches, and the search runs each to
a fixed point. Between two looks it tries each change a forge can show: one or three minutes
passing, a check registering, passing or failing, each merge state, a person's push with or without
its checks or a conflict, at any time and so also while a branch update lands, a branch update's
head showing as a merge of the old head and the base with the same edits at other lines, and, while
an update lands, a person's merge of the old head and the base with edits of their own. Within a
look it tries every answer to each call the look makes: the head's diff, a tripwire hit or a diff it
cannot read; a merge, or a refusal followed by each merge state or a person's push; and a branch
update, a conflict, a conflict after a person's push or another refusal. States are compared with
each wait reduced to how long it has run, capped at `StartGrace`, the longest any wait lasts.
Branch updates stop at three, as `LookOnce` stops them, and a person pushes twice at most, because a
watch that names a head leaves the pull request open after one push. The search takes about 34,700
looks in under a tenth of a second.

The engine tests run 153 cases, each a fresh engine on SQLite, in about a second. They try each run
kind, three pipelines, four hand-offs and three forge heads for the second property; the head the
merge step saw, the head at the look, a failed check or a conflict and `github.auto_merge` at the
look for the third; and five merge steps, three hand-offs and `github.auto_merge` at the hand-off
and at the look for the first.

The search leaves out transient forge errors, which return the watch for the next look, a pull
request a person merges or closes, which ends the watch, and a custom base branch, which changes
only messages. It checks the third property on watches that name a head, because the control plane
names the merge gate run's head in every watch it starts, which the engine test checks.

The search takes the forge's word for each head's parents and for which commits are on the base
branch, which `Parents` and `OnBase` read, and the adapters' tests check against real commits. It
also takes the pull request's diff, which `Diff` reads, for the diff at the head the forge reports.
A person's push is a commit on top of the branch that leaves the diff as it was, as an empty commit
does, so only its parents show it, or a merge of the old head and the base with edits of their own,
so only the diff shows it. A push that changes both is caught by either rule.

## Done when

- [x] CI runs it: `go test ./...` runs the tests, and the Formal checks job runs
  `just verify-mutants`, which runs `just verify-merge-rule` and then each mutant.
- [x] It fails on a deliberately broken merge rule. Each patch in `mutants/` breaks one property,
  and `just verify-mutants merge-rule` applies it to a copy of the tree and expects the check to
  fail with that property's name:
  - `mutants/blocker-accepts-a-medium-risk-gate.patch`: a merge gate that approves at medium risk
    passes `Blocker`. Caught by "a merge needs auto-merge, a low-risk gate and passing checks at
    the head".
  - `mutants/lookonce-merges-a-moved-head.patch`: `LookOnce` stops comparing the pull request's
    head with the watch's. Caught by "a merge needs auto-merge, a low-risk gate and passing checks
    at the head".
  - `mutants/lookonce-adopts-any-head-after-an-update.patch`: `LookOnce` takes the first new head
    after a branch update for the update's own without reading its parents. Caught by "a merge
    needs auto-merge, a low-risk gate and passing checks at the head".
  - `mutants/lookonce-adopts-an-update-that-changed-the-diff.patch`: `LookOnce` takes a merge of
    the old head and the base for the update's own without comparing the pull request's diff.
    Caught by "a merge needs auto-merge, a low-risk gate and passing checks at the head".
  - `mutants/lookonce-merges-past-the-tripwire.patch`: `LookOnce` holds a pull request only for
    more than one tripwire finding. Caught by "a merge needs auto-merge, a low-risk gate and
    passing checks at the head".
  - `mutants/lookonce-forgets-the-checks-seen-before-an-update.patch`: `LookOnce` stops waiting
    for the checks it saw before a branch update. Caught by "a merge needs auto-merge, a low-risk
    gate and passing checks at the head".
  - `mutants/lookat-ignores-auto-merge-turned-off.patch`: `lookAt` stops applying
    `github.auto_merge` at each look. Caught by "a merge needs auto-merge, a low-risk gate and
    passing checks at the head".
  - `mutants/complete-takes-a-hand-off-from-any-run.patch`: `Complete` takes a hand-off from a run
    that is not the merge gate run. Caught by "only a merge gate run hands a pull request over".
  - `mutants/a-hand-off-of-another-head-is-not-held.patch`: `handedOverShip` stops holding a
    hand-off of another head. Caught by "only a merge gate run hands a pull request over".
  - `mutants/every-run-carries-the-merge-step.patch`: `runPart` gives every run the whole pipeline.
    Caught by "only a merge gate run hands a pull request over".
  - `mutants/the-watch-names-the-reported-head.patch`: the watch names the head the run reported,
    as it did before this check found it. Caught by "PR Steward never overwrites a commit a person
    pushed".
  - `mutants/an-update-conflict-stewards-a-pushed-head.patch`: a branch update's conflict offers a
    fix run without reading whether a person pushed. Caught by "PR Steward never overwrites a
    commit a person pushed".
  - `mutants/a-conflict-is-stewarded-before-the-head-check.patch`: `LookOnce` offers a fix run for
    a conflict before it compares the head. Caught by "PR Steward never overwrites a commit a
    person pushed".
