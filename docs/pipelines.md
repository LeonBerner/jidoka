# Pipeline recipes

`jidoka init` ships one starter pipeline, [`default.yaml`](../examples/factory/pipelines/default.yaml),
so every new install starts simple. When a workflow needs different models, human approval
gates, parameterized inputs, linked deploys, or human-only pull requests, copy a recipe into
`factory/pipelines/` and run `jidoka reload`.

Every recipe in [`examples/pipelines/`](../examples/pipelines/) is automatically validated against
`factory.Load` in `go test ./examples/...`.

## Recipe gallery

Pick the closest match and copy it into `factory/pipelines/`:

| Recipe | Best for | Features used | Extra files needed |
| --- | --- | --- | --- |
| [`cross-model-review.yaml`](../examples/pipelines/cross-model-review.yaml) | Catching blind spots with a second model family | `extends: default`, `after:`, step `harness` / `model` and `run:` override | None (requires `codex` or `agy` on runners) |
| [`plan-and-build.yaml`](../examples/pipelines/plan-and-build.yaml) | Larger features a person reviews commit by commit | `extends: default`, `before:`, agent `model:` | Copy [`agents/plan.md`](../examples/pipelines/agents/plan.md) to `factory/agents/plan.md` |
| [`ship-and-deploy.yaml`](../examples/pipelines/ship-and-deploy.yaml) | Automatically deploying once a PR merges | `extends: default`, `on_merge:` with `vars` | Copy [`staged-deploy.yaml`](../examples/pipelines/staged-deploy.yaml) too |
| [`staged-deploy.yaml`](../examples/pipelines/staged-deploy.yaml) | Staged rollouts with isolated deploy credentials | `runs_on: [deploy]`, `inputs:`, `JIDOKA_MERGE_SHA`, `gate:` | Your `deploy.sh` and `smoke-test.sh` in `factory/scripts/` |
| [`release-cut.yaml`](../examples/pipelines/release-cut.yaml) | Parameterized release cuts with downstream handoff | Required & optional `inputs:`, `gate:`, `trigger:` step | Copy [`staged-deploy.yaml`](../examples/pipelines/staged-deploy.yaml) too |
| [`pr-only-observe.yaml`](../examples/pipelines/pr-only-observe.yaml) | High-sensitivity repos or trial runs that never auto-merge | `extends: default`, step `run:` override (`JIDOKA_AUTO_MERGE=false`) | None |
| [`frontend.yaml`](../examples/pipelines/frontend.yaml) | Changing a web app's screens, where the agent takes screenshots with Playwright | `extends: default`, `runs_on: [browser]` | A [runner with a browser](runners.md#runners-with-a-browser) |
| [`plan-across-repos.yaml`](../examples/pipelines/plan-across-repos.yaml) | One request in a [home repository](home-repository.md) that changes several of its projects | `jidoka checkout --read --all`, `gate:`, `trigger:` with `from` | Copy [`agents/plan-across-repos.md`](../examples/pipelines/agents/plan-across-repos.md) to `factory/agents/plan-across-repos.md`, and set `home:` for each project |

See [Factory files](factory.md) for the full pipeline syntax and rules, and
[Merge policies](merge-policies.md) for tuning `.jidoka/merge-policy.md`.

## Cross-model review

**File:** [`examples/pipelines/cross-model-review.yaml`](../examples/pipelines/cross-model-review.yaml)

Extends the single-agent `default` pipeline with `extends: default`, inserts `review` (running
the shipped `review.sh` on a second model family: `harness: codex`, `model: gpt-5-codex`) and
`revise` (`revise.sh`) after `implement`, and overrides `merge` to `jidoka merge --require-gate`
so `review.json` is enforced — without duplicating any scripts or agent prompts. The merge reads
only what its own [merge gate run](factory.md#merge-gate-and-policy) wrote, so the recipe adds
`final-review` after `publish` and starts the merge gate run there with
`merge_gate_run: final-review`. The review that lets the pull request merge judges its head, in
a fresh workspace. It is told what the [earlier reviews](factory.md#repeat-reviews) found, and
checks it.

To review with Google Antigravity instead of Codex, change the `review` step to
`harness: agy` and `model: gemini-4-neon-high`. See
[Extending pipelines and overriding harness, model, effort or advisor](factory.md#extending-pipelines-and-overriding-harness-model-effort-or-advisor).

## Plan and build

**Files:** [`examples/pipelines/plan-and-build.yaml`](../examples/pipelines/plan-and-build.yaml) and
[`examples/pipelines/agents/plan.md`](../examples/pipelines/agents/plan.md)

Uses `extends: default` and `before: implement` to plan the job before any code is written:

1. `plan` runs `factory/agents/plan.md`. It reads the prompt and the repository, changes no
   file, and writes `$JIDOKA_DIR/plan.md`: the pieces, `## T1: …`, `## T2: …`, in build order. Each piece says what it changes, the files and the
   check that proves it.
2. `implement` builds the pieces in order, one commit per piece, and runs the checks before each
   commit. Each commit ends with a `Piece: T<n>` trailer. When the work shows the plan is wrong,
   it changes `plan.md` and says why in `assumptions.md`.
3. `publish` adds a **Pieces** section to the pull request: each piece with its commit's short
   SHA and what to look at in it.

Review the pull request commit by commit. Each commit is one piece. The plan keeps a piece small
enough to read in a few minutes, and the code builds and passes its checks after each one.
Squash-merging afterwards is fine.

The plan can run on a stronger model than the build. `factory/agents/plan.md` sets
`model: fable`, and `implement` keeps its own model. The plan decides how the work is cut, so a
stronger model pays off there.

The plan is for the agent, not for a person to approve. The job's request is its spec, so the plan
only decides how to cut the work, and the pull request is where a person reviews it.

## `on_merge` staged deploy with `runs_on`

**Files:** [`examples/pipelines/ship-and-deploy.yaml`](../examples/pipelines/ship-and-deploy.yaml)
and [`examples/pipelines/staged-deploy.yaml`](../examples/pipelines/staged-deploy.yaml)

Splits coding and deployment across two pipelines for credential isolation:

- `ship-and-deploy` extends `default` and declares `on_merge: { pipeline: staged-deploy, vars: { environment: staging } }`. Once the pull request merges (auto-merged or merged by a person), Jidoka idempotently starts a linked `staged-deploy` child job with `JIDOKA_PARENT_JOB_ID` and `JIDOKA_MERGE_SHA` set.
- `staged-deploy` pins `runs_on: [deploy]` so only dedicated deploy runners holding deployment credentials can claim it. It checks out `${JIDOKA_MERGE_SHA:-origin/HEAD}`, deploys and smoke-tests `$JIDOKA_INPUT_ENVIRONMENT`, pauses at `approve-production` showing `smoke.md`, and promotes that exact pinned commit to production once approved.

Because `staged-deploy` only declares an optional `environment` input (`default: staging`), it
can also be run standalone from **New job**, the [run API](run-api.md), or an automation. See
[Triggers and `on_merge`](factory.md#triggers-and-on_merge).

## Parameterized `inputs` workflow with `trigger`

**Files:** [`examples/pipelines/release-cut.yaml`](../examples/pipelines/release-cut.yaml) and
[`examples/pipelines/staged-deploy.yaml`](../examples/pipelines/staged-deploy.yaml)

Shows how to parameterize a pipeline with both required and optional `inputs:` and chain a
mid-pipeline `trigger:` step:

- `release_tag` has no `default:`, making it **required** (callers must supply it in **New job**, `inputs` in `JobService/CreateJob`, MCP `create_job`, or an automation's `vars:`; omitting it is `invalid_argument`).
- `environment` defaults to `staging`.
- Steps read inputs as `$JIDOKA_INPUT_RELEASE_TAG` and `$JIDOKA_INPUT_ENVIRONMENT`.
- After `approve-release` passes, the `start-deploy` step runs `trigger: staged-deploy`, forwarding matching parent inputs (`environment`) without needing network access from the runner sandbox.

> [!NOTE]
> Pipelines that declare required inputs (inputs with no `default:`) cannot be assigned to
> `server.default_pipeline`, `linear.pipeline`, or `github_issues.pipeline`, because issue
> trackers cannot prompt for custom inputs.

See [Pipeline inputs](factory.md#pipeline-inputs).

## PR-only / observe workflow

**File:** [`examples/pipelines/pr-only-observe.yaml`](../examples/pipelines/pr-only-observe.yaml)

Extends `default` and overrides the `merge` step with
`JIDOKA_AUTO_MERGE=false jidoka merge --without-review --require-gate`. Even in a
project whose auto-merge is on, jobs on this pipeline:

1. Run `implement`, `check`, `publish`, and `merge-gate` as usual.
2. Post the merge-gate judgment comment and outcome label (`merge-gate:observe`,
   `merge-gate:human-review`, or `merge-gate:tripwire`) on the pull request.
3. Always leave the pull request open in **Review** (`Needs you`) for a person to merge.

Use this recipe when you want observe mode for some jobs of a project that auto-merges. To keep a
whole project in observe mode, leave its `auto_merge` off. If you do not want merge-gate
evaluation or comments at all, define a pipeline whose steps end at `publish`.

## Frontend work on a runner with a browser

**File:** [`examples/pipelines/frontend.yaml`](../examples/pipelines/frontend.yaml)

Extends `default` and adds `runs_on: [browser]`, so only a runner that advertises the `browser`
label takes its jobs. Such a runner has Chromium for Playwright, so the agent can take
screenshots of the screens it changes. [Runners with a browser](runners.md#runners-with-a-browser)
says how to run one. Until one is online, the jobs wait in the queue, and the Runners page says
which label they wait for.

## Plan a change across repositories

**Files:** [`examples/pipelines/plan-across-repos.yaml`](../examples/pipelines/plan-across-repos.yaml)
and [`examples/pipelines/agents/plan-across-repos.md`](../examples/pipelines/agents/plan-across-repos.md)

For jobs in a [home repository](home-repository.md). It clones the home and every project that
names it, lets the `plan-across-repos` agent write `jobs.json`, one entry for each repository the
change touches, pauses at a gate that shows each job with its whole prompt, and then starts them
as linked jobs with a [trigger step with `from`](factory.md#linked-jobs-from-a-file). Each linked
job runs `default` and opens its own pull request. The plan's job opens none.

When the request is unclear, the plan starts nothing and writes its questions to `result.md`.
[Home repositories](home-repository.md) says how to set up the home and start work there.

## Reaching the forge from your own steps

Recipes reach the job's forge only through `jidoka`, so they work on any forge Jidoka
supports. Use the same commands in your own scripts and agent prompts:

| Command | What it does |
| --- | --- |
| `jidoka checkout` | Clone `$JIDOKA_REPO` into the workspace, or fetch into the clone a [warm workspace](runners.md#warm-workspaces) holds. An [eval job](configuration.md#trying-a-factory-change-on-past-jobs)'s clone ends at `$JIDOKA_BASE_SHA`, with no history after it |
| `jidoka push` | Push the job's branch |
| `jidoka pr open --title T --body-file F` | Open the branch's pull request against `$JIDOKA_BASE_BRANCH`, or update the open one, and print its URL |
| `jidoka merge` | Comment and label the merge gate's judgment, and hand the pull request to the control plane |

Every step gets `JIDOKA_REPO`, `JIDOKA_FORGE_HOST`, `JIDOKA_FORGE_KIND` and
`JIDOKA_FORGE_TOKEN` (and, on [Forgejo](forgejo.md), `JIDOKA_FORGE_API_URL`), and `git` gets the
token for the job's repository only. On GitHub,
`GH_TOKEN`, `GITHUB_TOKEN` and `GH_HOST` are set too, so steps that call `gh` keep working.
See [What a step gets](factory.md#what-a-step-gets).

## Retrying a flaky run

A pipeline whose steps sometimes fail for reasons outside the change, such as a flaky test
suite or a rate-limited API, can run a failed run again by itself before it asks a person:

```yaml
# factory/pipelines/default.yaml, added to the shipped pipeline
retry:
  run_failed: { retries: 2, backoff: 1m }   # a step failed or the run timed out
  runner_lost: { retries: 3, backoff: 30s } # the runner disappeared
  checks_failed: { retries: 1 }             # PR Steward fixes a failed check once
  review_requested: { retries: 1 }          # a review bot gets one round of fixes
```

The first retry after a failed run waits a minute and the second two, and the job stays
`working` meanwhile. A kind the block leaves out keeps its default: two retries after a lost
runner, none after a failed run, `github.steward_retries` for checks and two for review bots. A
pipeline that `extends: default` inherits the block. See [Retries](factory.md#retries) for every rule.

## Installing and reloading recipes

```sh
cp examples/pipelines/cross-model-review.yaml factory/pipelines/
jidoka reload
```

`jidoka reload` validates the updated factory and activates the new pipeline immediately
without restarting the control plane or interrupting running jobs.
