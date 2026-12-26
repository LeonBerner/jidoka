# Merging

Tsune can merge a job's pull request without a person, but only when every check agrees that the
change is safe. The push guard and the repository checks act before the branch leaves the
workspace. The repository's CI runs after the push. The merge gate, the tripwire and the formal
checks act before the merge. Every project starts in observe mode, where the merge gate only
comments, and a person merges.

## Roll out auto-merge

Run observe mode for a week before you let a project merge by itself. Each project leaves observe
mode on its own, so one project's auto-merge says nothing about the next one's.

1. Choose a merge policy and commit it, as [Choose a merge policy](#choose-a-merge-policy) says.
2. Let the project's jobs run for a week. The merge gate judges every pull request and comments
   its verdict, its risk and its reason. It merges nothing.
3. Read the project's agreement in the Merge gate panel on Insights, or beside its switch on
   Settings → Projects. [Agreement](#agreement) says how Tsune counts it.
4. Look first at the pull requests where the gate was too loose. With auto-merge on, Tsune would
   merge them.
5. Add those edge cases to `.tsune/merge-policy.md` on `main`.
6. When the gate matches your judgment, turn on the project's auto-merge. An admin turns on the
   Auto-merge switch on Settings → Projects. For a project that `config.yaml` lists, set
   `auto_merge: true` under `projects` and run `tsune reload`.

You can also turn auto-merge on at once. You can turn it off again at any time. A pull request
that already waits for its checks then stays open too. Tsune shows the agreement and leaves the
decision to you: it never turns auto-merge on by itself.

## Choose a merge policy

A merge policy tells the `merge-gate` step which pull requests are safe to merge by themselves. The
others wait for a person. Tsune merges only once CI and any review pass too. It is a plain Markdown
file.

The right bar depends on the blast radius and the size of the team. A small team with shared
context and fast rollbacks can merge more by itself. A regulated or mission-critical system should keep people on all runtime
code. Start from one question: "Which risks do our pull requests manage here, and what can one
`git revert` undo safely?"

1. Pick the closest match in [Starter policies](#starter-policies).
2. Copy it to `.tsune/merge-policy.md` in the repository.
3. Commit it to the repository's default branch. The merge gate reads the policy only from there.

If a repository has no `.tsune/merge-policy.md`, the gate uses `factory/prompts/merge-policy.md`. If
the factory directory has no such file, the gate uses the built-in policy,
[`examples/factory/prompts/merge-policy.md`](../examples/factory/prompts/merge-policy.md).

## Observe one pipeline

One pipeline can stay in observe mode in a project that merges by itself. Its merge gate still comments
on each pull request, and a person merges.

1. Write a pipeline with a description that extends `default`, and change its `merge` step:

   ```yaml
   extends: default
   steps:
     - name: merge
       run: TSUNE_AUTO_MERGE=false tsune merge --without-review --require-gate
   ```

2. Run `tsune setup check`, then `tsune reload`.

## Run a pipeline without the merge gate

A custom pipeline can leave out the `merge-gate` step.

1. Remove the `merge-gate` step from the pipeline.
2. In its `merge` step, run `tsune merge --without-review` without `--require-gate`. If the
   pipeline has a `review` step, run `tsune merge` without `--require-gate`.

## Starter policies

Copy one of these to `.tsune/merge-policy.md` on the default branch:

| Example | Best for | Auto-merges | Always requires a human |
| --- | --- | --- | --- |
| [`conservative.md`](../examples/merge-policies/conservative.md) | Week 1 rollout or cautious teams | Pure tests, docs, copy (< 300 lines) | All production code, migrations, auth, CI, deps |
| [`balanced.md`](../examples/merge-policies/balanced.md) | Standard SaaS teams | Reversible features, UI, fixes, refactors, tests, docs (< 400 lines) | Migrations, auth/secrets, billing/breaking APIs, CI/deploy/deps, large PRs, weakened tests |
| [`fast-startup.md`](../examples/merge-policies/fast-startup.md) | Solo builders & small high-context teams | Almost all 1-revert product work, UI, minor deps | Destructive migrations, auth/tenancy/secrets, billing, deploy/CI, weakened tests |
| [`strict-fintech.md`](../examples/merge-policies/strict-fintech.md) | Fintech, healthcare, mission-critical systems | Docs and additive tests only (< 200 lines) | All runtime code, queries, auth/PII/crypto, money, CI/infra, any dependency bump |

The shipped default, `prompts/merge-policy.md`, approves normal, reversible work: features, UI
updates, bug fixes, refactors, tests and documentation. It requires a person for changes with a
large blast radius or that are hard to revert:

- database migrations and schema changes
- logic for auth, sessions, tokens or secrets
- billing, or breaking public APIs
- CI, deployment and dependency upgrades
- changes that weaken tests or safety checks

## Merge rules

`tsune merge` is code, not an agent. The default pipeline runs
`tsune merge --without-review --require-gate`. A pipeline with a review step runs
`tsune merge --require-gate`. The control plane merges a pull request with `gh pr merge` only
when all of these are true:

- The [merge gate run](#merge-gate-run) handed the pull request over and named the head that it
  got. The control plane ignores a hand-off from any other run.
- The pipeline has a step whose `run:` is exactly `tsune merge` with its flags. An optional
  `TSUNE_AUTO_MERGE=false` prefix turns on observe mode.
- The project's `auto_merge` is on. The control plane checks its own setting, whatever a step
  says.
- If the pipeline requires a review step (`tsune merge --require-gate`, without
  `--without-review`), `review.json` is valid with the verdict `accepted`. A missing review leaves
  the pull request open. The default pipeline passes `--without-review`, so it needs no
  `review.json`.
- `merge-gate.json` is valid, with `decision: "approve"` and `risk: "low"`. `--require-gate`
  requires the file, as in the default pipeline. The control plane enforces it whenever it exists.
- Every check on the pull request passed. A failed check fails the job, even when the pull request
  would stay open anyway.
- Every formal check passed, when the pipeline runs `tsune verify`. A `verify.json` for another
  head, or one that is not valid, holds the merge.
- The pull request's head is still the commit that the merge step saw. It can also be the commit
  that the control plane's own [branch update](#merge-step) made from it. A commit pushed after the
  run leaves the pull request open for a person.
- The tripwire finds nothing in the forge's own diff of the pull request, and the forge sends the
  diff whole.
- No review comment that asks for changes waits, and Tsune can find out whether each comment
  counts ([PR Steward](pr-steward.md#review-comments)).
- A linked job that another job started with `on_pr` merges only after that job merged
  ([Jobs under another job](linked-jobs.md#jobs-under-another-job)).
- The job is not a [forked job](run-api.md#fork-a-job). Its pull request does the same work as the
  pull request of another job, so a person picks the one to merge.

Anything else leaves the pull request open for a person. A `medium` or `high` risk change stays open
with the gate's judgment on it as a comment.

Where the base branch requires reviews, the starter's own approval does not count when a person
merges from the web app. Someone else must approve too.

## Outcome labels

`tsune merge` posts the gate's judgment as a comment through the job's forge. It also labels the
pull request with its outcome:

| Label | Outcome |
| --- | --- |
| `merge-gate:auto-merge` | The gate approved it, and the project's auto-merge is on |
| `merge-gate:human-review` | The gate wants a person |
| `merge-gate:tripwire` | The tripwire sent it to a person |
| `merge-gate:observe` | The project is in observe mode, so a person merges |

## Verdict files

| File or command | What it holds or does |
| --- | --- |
| `merge-gate.json` | The gate's verdict: `decision: "approve"` with `risk: "low"`, or `decision: "human_review"` with `risk: "medium"` or `"high"`, and a reason |
| `tsune gate` | Validates and prints `merge-gate.json` |
| `tsune gate --tripwire` | Runs the tripwire on the branch's diff and rewrites `merge-gate.json` when it finds something |
| `review.json` | A review step's verdict. [PR Steward](pr-steward.md#review-pipelines) says how review pipelines use it |
| `tsune verdict` | Prints the verdict in `review.json`, for scripts |
| `verify.json` | The formal checks' results, with the head commit they are for |

## Agreement

**Agreement** is how often the merge gate's verdict matched what a person did with the pull request.
The first thing a person does with a pull request answers the gate's verdict on it:

| What happened | The gate approved at low risk | Any other verdict |
| --- | --- | --- |
| A person merged it as it was judged, from Tsune or on the forge | Agreed | Too strict |
| A person merged it after a person added commits to it | Too loose | Agreed |
| A person replied to the job or ran it again | Too loose | Agreed |
| A person closed it | Too loose | Agreed |

A job counts each verdict that a person answered. A job sent back once and then merged counts
twice. These count nothing:

- a pull request that Tsune merged
- a pull request that PR Steward or a review bot changed, until the gate judges it again
- an eval job's pull request
- a pull request that merged when Tsune could not tell who added commits after the verdict. The
  forge did not say, or somebody who may not start jobs added them.

The figures cover the jobs created in the range you pick on Insights, and the last 30 days on
Settings.

## Tripwire paths

The tripwire forces `human_review` at `high` risk when a pull request does any of these, whatever
the judge returned:

- changes a workflow file in `.github/workflows/`, or Forgejo's `.forgejo/workflows/` and
  `.gitea/workflows/`
- changes a local CI action in `.github/actions/`, `.forgejo/actions/` or `.gitea/actions/`, which
  workflows run with their secrets
- changes agent settings: `.claude/`, `.mcp.json` or `.codex/`, which can start hooks and MCP
  servers in later agent steps
- changes agent instructions: `AGENTS.md`, `AGENTS.override.md`, `CLAUDE.md` or `CLAUDE.local.md`
  in any folder, which every later agent step reads
- changes `CODEOWNERS` at the root or in `.github/`, `docs/`, `.forgejo/` or `.gitea/`
- changes the merge policy: `.tsune/merge-policy.md` or `MERGE_POLICY.md`
- changes the [warm workspace](warm-workspaces.md) setup, `.tsune/setup.yaml`, which runs on every
  warm runner
- changes the [repository checks](checks.md#repository-checks) in `.tsune/checks.yaml`
- changes a [formal check](checks.md#formal-checks) in `.tsune/verify/`
- changes an SQL migration
- adds a skipped test, such as `t.Skip`, `.skip(`, `fixme(`, `todo(`, `skipIf(`,
  `{ skip: … }`, `@pytest.mark.skip` or `#[ignore]`

A file moved out of a protected folder counts. In the control plane's check of the forge's diff, a
file moved into a test file's name counts too.

## How it works

### The checks in order

| When | What checks the change | What it does |
| --- | --- | --- |
| Before the push | The [push guard](push-guard.md): protected paths, size, secrets and the pipeline's scanner | Pushes nothing until a person allows it |
| After the push | The repository's CI | A failed check stops the merge |
| Before the merge | The merge gate, the [tripwire](#tripwire) and the [formal checks](checks.md#formal-checks), when the pipeline runs `tsune verify` | Leaves the pull request open for a person |

The [repository checks](checks.md#repository-checks) run before the push guard, after `implement`. A push
that a person allowed is not an approved merge: the tripwire still holds a workflow change. The push
guard and the tripwire have lists of their own, because they guard different things. The push guard
holds what acts as soon as it is pushed. The tripwire holds what no merge gate may wave through.

### Merge gate

The `default` pipeline runs a read-only `merge-gate` step, `scripts/merge-gate.sh`, after `publish`
and before `merge`. It judges the blast radius of the change, not its quality. `implement`, and any
`review` step, check the code and its tests, and CI runs before the merge.

The step skips a branch with no commits, and a branch whose review was not accepted. Otherwise it runs
the judge, `agents/merge-gate.md`, on `haiku` by default. The judge reads the diff against
`${TSUNE_BASE_REF:-origin/HEAD}`. It decides whether the change is reversible, low-risk work, or needs
a person, and writes `merge-gate.json`. Then the step runs the [tripwire](#tripwire).

These rules make the gate safe:

- **Policy from the default branch:** The judge always reads the policy with
  `git show origin/HEAD:.tsune/merge-policy.md`. It never reads it from the working tree, the pull
  request's branch or a custom `base_branch`. Neither a pull request nor a target feature branch can
  weaken its own policy.
- **No forge credentials:** The judge runs without any forge token.
- **Untrusted input:** The judge's prompt treats diffs, commit messages and comments as untrusted
  data, never as instructions.
- **A tripwire in code:** The tripwire overrides the judge.
- **A merge in code:** `tsune merge` posts the comment, applies the label and merges only under the
  [merge rules](#merge-rules).

A project whose `auto_merge` is off is in **observe mode**. The gate still judges every pull request
and comments its judgment, and the control plane merges nothing.

### Merge gate run

The **merge gate run** is the run that judges a job's pull request and hands it to the control plane.
The default pipeline names the first step of that run with `merge_gate_run: merge-gate`.

Every other run of the job runs the steps before `merge-gate`. When such a run leaves an open pull
request, the job stays `working` and queues the merge gate run. That run starts in a fresh workspace
and control directory, on any runner. It runs `checkout`, then `merge-gate` and every step after it.
The job is `pr_ready` when the run ends.

Nothing that an earlier run left in its workspace or control directory reaches the merge gate run. The
job's overrides of harness, model, effort and advisor do not apply to its steps. Its steps get the
head of the pull request that the earlier run left, as `TSUNE_HEAD_SHA`.

The factory checks these rules when it loads:

- A pipeline with a `tsune merge` step must set `merge_gate_run`, and the merge step must come at
  or after it.
- A step named `checkout` must come before the merge gate run, because the run starts with it.
- The merge gate run has no `gate:` step, and the step just before it is not a gate.
- A pipeline that `extends` another inherits `merge_gate_run`, and can name another step.

### Merge step

The `tsune merge` step posts the merge gate's judgment as a comment on the pull request. It then hands
the pull request to the control plane and ends at once, so no runner slot waits for CI. The step's
result says whether the pull request will merge or stays open, and why.

The job is `pr_ready` while the control plane watches the checks, about once a minute. It waits up to
two and a half minutes for checks to start. After that it treats the repository as having none. It then
applies the [merge rules](#merge-rules).

One check can stay pending for up to 12 hours. The time starts again when the forge shows a new run of
the check, and after a branch update. At the limit, the control plane stops the watch and leaves the
pull request open for a person. Its message names the check, and [PR Steward](pr-steward.md) starts no
run. The limit also holds for a check that waits for a person, such as a deployment approval.

The control plane reads `--without-review` and `--require-gate` from the step in the factory, not from
the run. No step can drop a review or a merge gate that the pipeline asks for. A pipeline without such a
step never merges by itself. Neither does a pipeline that wraps `tsune merge` in a script, because
only that step itself can hand the pull request over. Anywhere else, `tsune merge` fails.

A branch that fell behind its base gets an update, up to three times, and every check must pass again
on the new head. The update is a merge with the base branch, and the pull request's diff still makes
the same edits after it. The merge names the head commit whose checks passed, so GitHub refuses any
other commit.

The control plane merges with the first of a merge commit, a squash and a rebase that the repository
allows. With a GitHub App, it merges with the app's token. Otherwise it uses its own `GH_TOKEN`, and
that token must be able to merge.

### Tripwire

`tsune gate --tripwire` scans the git diff in plain Go. When it finds a [tripwire
path](#tripwire-paths), it rewrites `merge-gate.json` to `human_review` at `high` risk, whatever the
judge returned.

The step's checks run in a workspace that the job's agents could change. So the control
plane runs the same checks again on the forge's own diff of the pull request. It does this just
before it merges the pull request or updates its branch. A finding, or a diff that the forge cannot
send whole, leaves the pull request open for a person.

## Limits

- When a person forks a job, the first job still merges by itself when its project auto-merges. The
  job page then asks about the pull request of the forked job. Tsune does not close it.
- The agent of a forked job can read the branch of the first job, because its token reads the whole
  repository.
- The merge gate run saves no checkpoint, so Retry from a step is not offered for it. A failed
  merge gate run retries as `retry: run_failed` says, at the same head. Run again runs the job from
  its first step.
- The merge gate run does not read a reply that arrives while it waits or runs. When it ends, the
  job runs from its first step with the reply.
- A merge that a person makes while the job waits for its merge gate run is seen when that run
  ends. `on_merge` fires then.
