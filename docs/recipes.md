# Pipeline recipes

A recipe is a ready pipeline that you copy into `factory/pipelines/` when the starter pipeline is
not enough. `tsune init` ships one starter pipeline,
[`default.yaml`](../examples/factory/pipelines/default.yaml), so every new install starts simple.
Use a recipe when a workflow needs other models, approval gates, inputs, linked deploys or pull
requests that only a person merges. [Pipelines](pipelines.md) gives the full pipeline syntax and
its rules.

## Install a recipe

1. Find the closest match in the [recipe gallery](#recipe-gallery).
2. Copy the extra files that the gallery names for the recipe.
3. Copy the recipe into `factory/pipelines/` and reload the factory. `<source>` is a checkout of the
   Tsune repository, because `tsune init` does not install the recipes:

   ```sh
   cp <source>/examples/pipelines/cross-model-review.yaml factory/pipelines/
   tsune reload
   ```

   `tsune reload` checks the updated factory and activates the new pipeline at once. It does
   not restart the control plane or interrupt running jobs.

## Retry a flaky run

Some steps fail for reasons outside the change, such as a flaky test suite or an API with a rate
limit. A pipeline can then run a failed run again by itself before it asks a person.

1. Add a `retry:` block to the pipeline:

   ```yaml
   # factory/pipelines/default.yaml, added to the shipped pipeline
   retry:
     run_failed: { retries: 2, backoff: 1m }   # a step failed or the run timed out
     runner_lost: { retries: 3, backoff: 30s } # the runner disappeared
     checks_failed: { retries: 1 }             # PR Steward fixes a failed check once
     review_requested: { retries: 1 }          # a review bot gets one round of fixes
   ```

2. Run `tsune reload`.

With this block, the first retry after a failed run waits a minute and the second waits two. The
job stays `working` while it waits. A kind that the block leaves out keeps its default:

- two retries after a lost runner
- no retry after a failed run
- `github.steward_retries` for failed checks
- two retries for review bots

A pipeline that `extends: default` inherits the block. [Retries](pipelines.md#retries) gives
every rule.

## Recipe gallery

Every recipe is in [`examples/pipelines/`](../examples/pipelines/).

| Recipe | Use it for | What it uses | Extra files |
| --- | --- | --- | --- |
| [`cross-model-review.yaml`](../examples/pipelines/cross-model-review.yaml) | A second model family that finds what the first one missed | `extends: default`, `after:`, step `harness` / `model` and `run:` override | None. `codex` or `agy` must be on the runners |
| [`plan-and-build.yaml`](../examples/pipelines/plan-and-build.yaml) | Larger features that a person reviews commit by commit | `extends: default`, `before:`, agent `model:` | Copy [`agents/plan.md`](../examples/pipelines/agents/plan.md) to `factory/agents/plan.md` |
| [`ship-and-deploy.yaml`](../examples/pipelines/ship-and-deploy.yaml) | A deploy that starts when a pull request merges | `extends: default`, `on_merge:` with `vars` | Copy [`staged-deploy.yaml`](../examples/pipelines/staged-deploy.yaml) too |
| [`staged-deploy.yaml`](../examples/pipelines/staged-deploy.yaml) | Staged rollouts with deploy credentials on their own runners | `runs_on: [deploy]`, `inputs:`, `TSUNE_MERGE_SHA`, `gate:` | Your `deploy.sh` and `smoke-test.sh` in `factory/scripts/` |
| [`release-cut.yaml`](../examples/pipelines/release-cut.yaml) | Release cuts with inputs, which then start a deploy | Required and optional `inputs:`, `gate:`, `trigger:` step | Copy [`staged-deploy.yaml`](../examples/pipelines/staged-deploy.yaml) too |
| [`formal-verify.yaml`](../examples/pipelines/formal-verify.yaml) | A change that breaks a checked property must not merge by itself | `extends: default`, `push_guard:`, a `verify` step after `merge-gate` | None. The repository needs [formal checks](checks.md#formal-checks) |
| [`pr-only-observe.yaml`](../examples/pipelines/pr-only-observe.yaml) | Sensitive repositories, or trial runs that never merge by themselves | `extends: default`, step `run:` override (`TSUNE_AUTO_MERGE=false`) | None |
| [`frontend.yaml`](../examples/pipelines/frontend.yaml) | Changes to a web app's screens, where the agent takes screenshots with Playwright | `extends: default`, `runs_on: [browser]` | A [runner with a browser](runners.md#runners-with-a-browser) |
| [`plan-across-repos.yaml`](../examples/pipelines/plan-across-repos.yaml) | One request in a [home repository](home-repository.md) that changes several of its projects | `tsune checkout --read --all`, `gate:`, `trigger:` with `from` | Copy [`agents/plan-across-repos.md`](../examples/pipelines/agents/plan-across-repos.md) to `factory/agents/plan-across-repos.md`, and set `home:` for each project |
| [`review-lessons.yaml`](../examples/pipelines/review-lessons.yaml) | Rules that people asked for more than once in review, proposed to the factory | `inputs:`, a script before and after an agent, an automation | Its agent and its script. [Lessons](lessons.md) has the steps |

[Merging](merging.md) says how to tune `.tsune/merge-policy.md`.

## How each recipe works

`go test ./examples/...` loads every recipe in `examples/pipelines/` with `factory.Load`, so each
recipe is a valid pipeline.

### Cross-model review

The recipe [`cross-model-review.yaml`](../examples/pipelines/cross-model-review.yaml) extends the
`default` pipeline with `extends: default`. It adds `review` and `revise` after `implement`.
`review` runs the shipped `review.sh` on a second model family: `harness: codex` and
`model: gpt-5-codex`. `revise` runs `revise.sh`. The recipe copies no script or agent prompt.

The recipe changes `merge` to `tsune merge --require-gate`, so the merge needs an accepted
`review.json`. The merge reads only what its own [merge gate run](merging.md#merge-gate-run)
wrote. For that reason the recipe adds `final-review` after `publish`, and starts the merge gate
run there with `merge_gate_run: final-review`.

The review that lets the pull request merge judges the head of the pull request, in a fresh
workspace. It gets what the [earlier reviews](pr-steward.md#repeat-reviews) found, and checks
it.

To review with Google Antigravity in place of Codex, set `harness: agy` and
`model: gemini-4-neon-high` on the `review` step.
[Extending pipelines](pipelines.md#extends)
says how an override works.

### Plan and build

The recipe [`plan-and-build.yaml`](../examples/pipelines/plan-and-build.yaml) and its agent
[`agents/plan.md`](../examples/pipelines/agents/plan.md) plan the job before any code is
written. The recipe uses `extends: default` and `before: implement`. Its steps do this work:

- **`plan`** runs `factory/agents/plan.md`. The agent reads the prompt and the repository and
  changes no file. It writes `$TSUNE_DIR/plan.md`: the pieces, `## T1: …`, `## T2: …`, in
  build order. Each piece says what it changes, the files, and the check that proves it.
- **`implement`** builds the pieces in order, with one commit for each piece. It runs the checks
  before each commit, and each commit ends with a `Piece: T<n>` trailer. When the work shows
  that the plan is wrong, the agent changes `plan.md` and says why in `assumptions.md`.
- **`publish`** adds a Pieces section to the pull request. It lists each piece with the short
  SHA of its commit and what to look at in it.

Review the pull request commit by commit, because each commit is one piece. The plan keeps a
piece small enough to read in a few minutes. The code builds and passes its checks after each
piece. You can squash the commits when you merge.

The plan can run on a stronger model than the build. `factory/agents/plan.md` sets
`model: fable`, and `implement` keeps its own model. The plan decides how to cut the work, and a
stronger model pays off there.

The plan is for the agent, not for a person to approve. The request of the job is its spec, so
the plan only decides how to cut the work. A person reviews the work in the pull request.

### Staged deploy after a merge

The recipes [`ship-and-deploy.yaml`](../examples/pipelines/ship-and-deploy.yaml) and
[`staged-deploy.yaml`](../examples/pipelines/staged-deploy.yaml) put the code change and the
deploy in two pipelines. Only the deploy pipeline gets the deploy credentials.

`ship-and-deploy` extends `default` and declares
`on_merge: { pipeline: staged-deploy, vars: { environment: staging } }`. The pull request can
merge by itself or by a person. After it merges, Tsune starts one linked `staged-deploy` child
job, and only one. The child job gets `TSUNE_PARENT_JOB_ID` and `TSUNE_MERGE_SHA`.

`staged-deploy` sets `runs_on: [deploy]`. Only deploy runners, which hold the deploy credentials,
can take its jobs. The pipeline runs these steps, in this order:

- It checks out `${TSUNE_MERGE_SHA:-origin/HEAD}`.
- It deploys `$TSUNE_INPUT_ENVIRONMENT` and runs the smoke tests there.
- It stops at `approve-production` and shows `smoke.md`.
- After a person approves, it promotes that same commit to production.

`staged-deploy` declares only an optional `environment` input, with `default: staging`. For this
reason you can also run it alone, from New job, the [run API](run-api.md) or an automation.
[Triggers and `on_merge`](linked-jobs.md#triggers-and-on_merge) gives the rules.

### Release cut with inputs and a trigger

The recipe [`release-cut.yaml`](../examples/pipelines/release-cut.yaml) shows a pipeline with a
required and an optional input. It also starts
[`staged-deploy.yaml`](../examples/pipelines/staged-deploy.yaml) with a `trigger:` step in the
middle of the pipeline.

- `release_tag` has no `default:`, so it is required. A caller must give it in New job, in
  `inputs` of `JobService/CreateJob` or in the `vars:` of an automation.
  A request without it fails with `invalid_argument`.
- `environment` has the default `staging`.
- The steps read the inputs as `$TSUNE_INPUT_RELEASE_TAG` and `$TSUNE_INPUT_ENVIRONMENT`.
- After a person approves `approve-release`, the `start-deploy` step runs
  `trigger: staged-deploy`. It passes on the parent inputs that match, here `environment`. The
  runner sandbox needs no network access for this.

[Pipeline inputs](pipelines.md#pipeline-inputs) gives the rules for inputs.

### Formal checks before the merge

The recipe [`formal-verify.yaml`](../examples/pipelines/formal-verify.yaml) extends `default` and
adds a `verify` step to its merge gate run, after `merge-gate` and last before `merge`. The step
runs `tsune verify`, which runs each [formal check](checks.md#formal-checks) in `.tsune/verify/`
that the change touches. It reads the checks from the base branch, never from the change. No agent
runs between the checks and the merge.

When a check fails or drifted, the pipeline leaves the pull request open for a person. In a
repository with no formal checks, the pipeline merges as `default` does.

The recipe lets changes to `.tsune/verify/` through the [push guard](push-guard.md), because a
change to the code updates its checks. The [tripwire](merging.md#tripwire) still leaves such a
pull request to a person.

To run the checks on every job that names no pipeline, set `server.default_pipeline: formal-verify` in
`config.yaml`. The `pipeline` setting of a tracker comes before it.

### Observe mode for one pipeline

The recipe [`pr-only-observe.yaml`](../examples/pipelines/pr-only-observe.yaml) extends `default`
and changes the `merge` step to
`TSUNE_AUTO_MERGE=false tsune merge --without-review --require-gate`. A job on this pipeline
never merges by itself, even in a project whose auto-merge is on. The job does this work:

- It runs `implement`, `check`, `publish` and `merge-gate` as usual.
- It posts the judgment of the merge gate as a comment on the pull request, with an outcome
  label: `merge-gate:observe`, `merge-gate:human-review` or `merge-gate:tripwire`.
- It always leaves the pull request open in Review (`Needs you`) for a person to merge.

Use this recipe for observe mode on some jobs of a project that merges by itself. To keep a whole
project in observe mode, leave its `auto_merge` off. If you want no merge gate and no comments,
write a pipeline whose steps end at `publish`.

### Frontend work on a runner with a browser

The recipe [`frontend.yaml`](../examples/pipelines/frontend.yaml) extends `default` and adds
`runs_on: [browser]`. Only a runner that advertises the `browser` label takes its jobs. Such a
runner has Chromium for Playwright, so the agent can take screenshots of the screens it changes.
[Runners with a browser](runners.md#runners-with-a-browser) says how to run one.

### Plan a change across repositories

The recipe [`plan-across-repos.yaml`](../examples/pipelines/plan-across-repos.yaml) and its agent
[`agents/plan-across-repos.md`](../examples/pipelines/agents/plan-across-repos.md) are for jobs in
a [home repository](home-repository.md). The pipeline runs these steps, in this order:

- It clones the home and every project that names it.
- The `plan-across-repos` agent writes `jobs.json`, with one entry for each repository that the
  change touches.
- The pipeline stops at a gate that shows each job with its whole prompt.
- After a person approves, a [trigger step with `from`](linked-jobs.md#linked-jobs-from-a-file)
  starts the jobs as linked jobs.

Each linked job runs `default` and opens its own pull request. The job of the plan opens none.
When the request is unclear, the plan starts nothing and writes its questions to `result.md`.
[Home repositories](home-repository.md) says how to set up the home and start work there.

### Lessons from review comments

The recipe [`review-lessons.yaml`](../examples/pipelines/review-lessons.yaml) reads the review
comments on merged pull requests. It proposes what people asked for more than once as a change to
the factory. [Lessons](lessons.md) says how to install it.

### Reaching the forge

Recipes reach the forge of the job only through `tsune`, so they work on every forge that Tsune
supports. The exception is `review-lessons.yaml`, which reads pull requests with `gh` and works only
on GitHub. Use the same commands in your own scripts and agent prompts: `tsune checkout`,
`tsune push`, `tsune pr open --title T --body-file F` and `tsune merge`.
[Reaching the forge from a step](step-reference.md#commands-for-steps) describes each
command. [What a step gets](step-reference.md#variables) lists the tokens and the variables,
such as `TSUNE_REPO`, `TSUNE_FORGE_HOST`, `TSUNE_FORGE_KIND` and `TSUNE_FORGE_TOKEN`, and
`TSUNE_FORGE_API_URL` on [Forgejo](forgejo.md). On GitHub, `GH_TOKEN`, `GITHUB_TOKEN` and
`GH_HOST` are set too, so steps that call `gh` keep working.

## Limits

- A pipeline with a required input (an input with no `default:`) cannot be
  `server.default_pipeline`, `linear.pipeline` or `github_issues.pipeline`. An issue tracker
  cannot ask for custom inputs.
- A job on `frontend.yaml` waits in the queue until a runner with a browser is online. The
  Runners page says which label the job waits for.
- `cross-model-review.yaml` needs the `codex` CLI on your runners, or `agy` when you switch the
  review to Antigravity.
- If a recipe has a `gate:` with no `timeout:`, an automation cannot run it.
  `plan-across-repos.yaml` has such a gate. [Automations](automations.md#limits) says why.
