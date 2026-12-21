# 0019: The merge gate runs as a run of its own

*   **Status:** Accepted
*   **Date:** 2026-12-09

## Context

The shipped default pipeline is `checkout`, `implement`, `publish`, `merge-gate` and `merge`.
Every step of it ran in one run: one workspace, one control directory (`$JIDOKA_DIR`) and one
runner. `merge-gate.sh` diffs the branch and has `agents/merge-gate.md` write `merge-gate.json`.
`jidoka merge` reads that file and `review.json` from the control directory. It then hands the
pull request to the control plane through a pipe that only it gets.

The control plane already trusts little of what a run says about merging. It takes the merge
rules from the factory's own `jidoka merge` step. It holds a hand-off that names no head. It runs
the tripwire on the diff the forge sends, and it merges only the head that it gave the run.

The merge gate must judge the agent's work from outside that work, and within one run it cannot.
The run that the merge step ends still writes what the merge step hands over. Every earlier
step shares these with the merge gate, and so does anything that an earlier step left running
until the run ends:

- the workspace that the merge gate diffs
- the git refs that it diffs against
- the control directory that it writes its verdict to
- the files that the merge step reads.

[ADR 0014](0014-pipelines-stay-a-straight-list.md) keeps pipelines a straight list of steps,
and a job one branch with at most one pull request.

## Options

| | A merge gate run (chosen) | A second list of steps | One run, stricter process cleanup | A linked job that merges | Split implied by the merge step |
| --- | --- | --- | --- | --- | --- |
| What it is | `merge_gate_run: <step>` names where a second run of the same job starts | A `merge_gate:` list beside `steps:` | Kill every process a step leaves, or a fresh OS user per step | `on_pr:` starts a job that judges and merges the parent's pull request | The steps after the last one before `jidoka merge` |
| Pipelines | Still one straight list ([ADR 0014](0014-pipelines-stay-a-straight-list.md)) | Two lists, and `extends` needs rules for both | Unchanged | Two pipelines for one change | One list, but no way to put a review in the merge gate run |
| Fresh workspace and control directory | Yes | Yes | No | Yes | Yes |
| Every runner kind | Yes: an ordinary run | Yes | Each runner and sandbox its own way | Yes | Yes |
| Job and branch | One of each | One of each | One of each | Two jobs, one branch, which breaks "a job is one branch" | One of each |
| New moving parts | A job field, a run field, a request field | A run kind and its queue | Per-runner process tracking | A trigger kind and cross-job merging | Same as the first, plus a rule people must guess |

A cleanup of processes within one run is worth having. The workspace and the control directory
stay shared, though, and each runner kind would clean up its own way. A linked job crosses the
line between jobs that [ADR 0014](0014-pipelines-stay-a-straight-list.md) draws. A split that
the merge step implies cannot express a review in the merge gate run, and `cross-model-review`
needs one.

## Decision

The merge gate steps of a pipeline run as a run of their own. This run starts after the runs
before it opened a pull request.

- **The pipeline says where the run starts.** `merge_gate_run: <step>` names the first step of
  the merge gate run. Every other run of the job carries out the steps before it. The merge gate
  run carries out the `checkout` step, then every step from `<step>` on.
- **`extends` inherits the key.** A child pipeline can name another step. The shipped default
  sets `merge_gate_run: merge-gate`. `cross-model-review` sets `final-review`, a review of the
  pull request's head, because the merge reads only a review that its own run wrote.
- **The factory checks the key at load.** A pipeline with a `jidoka merge` step must have a merge
  gate run, and the merge step must be in it. A step named `checkout` comes before it. No
  `gate:` step is in it. The step just before it is not a `gate:` step either, because an
  approval resumes the run that paused.
- **The job stays `working` until the merge gate run ends.** In a pipeline with a merge gate
  run, a run that is not the merge gate run can end with an open pull request. That run leaves
  the job `working`. The job records the pull request and `merge_gate_head`, the head that the
  forge reports for the pull request at that time.
- **The merge gate run is the next run.** The job reaches `pr_ready` when the merge gate run
  ends. The job's log records the head on the `run.ended` event. `jobs.Decide` has a row for it:
  `working | run ended: pull request for the merge gate run | working`.
- **The merge gate run starts clean at that head.** The run's `RunRequest.HeadSHA` is the head,
  and its steps get it as `JIDOKA_HEAD_SHA`. The shipped `checkout.sh` switches the job's branch
  to it. The run restores no checkpoint and saves none, and the control plane drops a checkpoint
  that a runner sends for it.
- **The factory alone says which agent judges.** The job's harness and model overrides do not
  apply to the steps of the merge gate run. Like any run that starts afresh, the run gets the
  pipeline's whole `timeout`.
- **Only the merge gate run hands a pull request over.** The control plane ignores a hand-off
  from any other run. It holds a hand-off whose head is not the head that the run got, so a
  commit pushed after the first run never merges.

How it meets the rest of Jidoka:

| | Behaviour |
| --- | --- |
| Runner kinds | Every kind runs it, because it is an ordinary run with an ordinary request. Each kind already starts every run in a fresh workspace and control directory. The local sandbox lets a step write only inside its own run, so nothing an earlier run left behind can write the merge gate run's files. A Docker or Kubernetes runner gives each run its own container or pod, and nothing of an earlier run survives it. A local runner without the sandbox gives fresh directories, but no boundary between processes of the same user. |
| Gates | A `gate:` step before the merge gate run pauses and resumes as before, and the resumed run is not the merge gate run. The factory allows none in it. |
| Checkpoints and resume | "Retry from a step" resumes the runs before the merge gate run only. A failed merge gate run retries as its pipeline's `retry:` block says, as a merge gate run at the same head. After that, "Run again" starts the job from its first step. |
| Input | The merge gate run does not read a reply that comes while it waits or runs. When it ends, the job runs from its first step with the reply, and that run's pull request gets a merge gate run of its own. |
| PR Steward, Run again | Each runs the job from its first step, so the pull request it leaves gets a merge gate run. |
| `on_merge:` | Unchanged. It fires once when the pull request merges: through the merge gate run's hand-off, by a person, or before a run ends. The control plane sees a merge made while the job waits for its merge gate run when that run ends. |
| Evals | An eval job gets a merge gate run too. Jidoka never merges it. |
| A reload | The merge gate run uses the factory that is current when the run enters the queue. If that pipeline has no merge gate run, the control plane refuses the run, and the job fails with a message that says so. |

## Consequences

- A job that opens a pull request takes two runs before it is ready for review. It waits for a
  second checkout and for a second runner slot.
- One run makes the merge gate's verdict and the review that the merge reads, and judges one
  head. That run started with none of the agent's workspace. The control plane merges that head
  or nothing.
- A pipeline is still one straight list, and the job page shows the two runs as one attempt.
- The merge gate run is a run boundary, not a sandbox. On a local runner without the sandbox, it
  separates directories, not processes.
- Jidoka cannot yet retry only the merge gate run after it failed for good. If people need it,
  "Retry from the merge gate" can queue a merge gate run at the head that the failed one judged.

