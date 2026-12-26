# Pipeline recipes

A recipe is a whole pipeline that you copy into your factory. Tsune has one built-in pipeline,
[`default`](../examples/factory/pipelines/default.yaml). Copy a recipe when a job needs other steps, or
read one to see how the parts of a pipeline fit together. [Pipelines](pipelines.md) gives the full
syntax and its rules.

| Recipe | Use it for | Parts that it shows |
| --- | --- | --- |
| [Cross-model review](#cross-model-review) | A second model family that finds what the first one missed | `extends: default`, `after:`, a harness and a model for one step, a changed command, `merge_gate_run:` |
| [Plan a change across repositories](#plan-a-change-across-repositories) | One request in a [home repository](home-repository.md) that changes several of its projects | An agent of its own, a `gate:` with details, a `trigger:` that starts jobs from a file |
| [Formal checks before the merge](#formal-checks-before-the-merge) | A change that breaks a checked property must not merge by itself | `extends: default`, a step in the merge gate run, `push_guard:` |

## Install a recipe

1. In the configuration directory, run the commands under the heading of the recipe.
   `<source>` is a checkout of the Tsune repository.
2. Run `tsune setup check`, then `tsune reload`.
   The reload does not interrupt a job.
3. Choose the pipeline on **New job**.
   To use `cross-model-review` or `formal-verify` for each job that names no pipeline, set it as
   `server.default_pipeline` in `config.yaml`.

Each recipe needs only its own files, and the built-in files give the rest. A test installs each one
with the commands on this page, in an empty directory, and loads it as `tsune setup check` does.

## Cross-model review

```sh
mkdir -p factory/pipelines
cp <source>/examples/pipelines/cross-model-review.yaml factory/pipelines/
```

The recipe [`cross-model-review.yaml`](../examples/pipelines/cross-model-review.yaml) extends the
`default` pipeline with `extends: default`. It adds `review` and `revise` after `implement`.
`review` runs the built-in `review.sh` on a second model family: `harness: codex` and
`model: gpt-5-codex`. `revise` runs `revise.sh`. The recipe copies no script or agent prompt.

The recipe changes `merge` to `tsune merge --require-gate`, so the merge needs an accepted
`review.json`. The merge reads only what its own [merge gate run](merging.md#merge-gate-run)
wrote. For that reason the recipe adds `final-review` after `publish`, and starts the merge gate
run there with `merge_gate_run: final-review`.

The review that lets the pull request merge judges the head of the pull request, in a fresh
workspace. It gets what the [earlier reviews](pr-steward.md#repeat-reviews) found, and checks
it.

The recipe needs the `codex` CLI on your runners. To review with Google Antigravity in place of
Codex, set `harness: agy` and `model: gemini-4-neon-high` on the steps `review` and `final-review`.
[Extends](pipelines.md#extends) says how an override works.

## Plan a change across repositories

```sh
mkdir -p factory/pipelines factory/agents
cp <source>/examples/pipelines/plan-across-repos.yaml factory/pipelines/
cp <source>/examples/pipelines/agents/plan-across-repos.md factory/agents/
```

The recipe [`plan-across-repos.yaml`](../examples/pipelines/plan-across-repos.yaml) and its agent
[`agents/plan-across-repos.md`](../examples/pipelines/agents/plan-across-repos.md) are for jobs in
a [home repository](home-repository.md). The recipe does not extend `default`, because it opens no
pull request. It runs these steps, in this order:

- It clones the home and every project that names it.
- The `plan-across-repos` agent writes `jobs.json`, with one entry for each repository that the
  change touches.
- The pipeline stops at a [gate](gates.md) that shows each job with its whole prompt.
- After a person approves, a [trigger step with `from`](linked-jobs.md#linked-jobs-from-a-file)
  starts the jobs as linked jobs.

Each linked job runs `default` and opens its own pull request. When the request is unclear, the plan
starts nothing and writes its questions to `result.md`. [Home repositories](home-repository.md) says
how to set up the home and start work there.

The gate has no `timeout:`, so an automation cannot run this recipe.
[Automations](automations.md#limits) says why.

## Formal checks before the merge

```sh
mkdir -p factory/pipelines
cp <source>/examples/pipelines/formal-verify.yaml factory/pipelines/
```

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

A `pipeline` setting of a tracker comes before `server.default_pipeline`. If your tracker has one, set it
to `formal-verify` too.

## Write a recipe of your own

A page about one feature shows its part of a pipeline:

| To | See |
| --- | --- |
| Plan the work before `implement` | [Add steps to an inherited pipeline](pipelines.md#add-steps-to-an-inherited-pipeline) |
| Ask for values, such as a release tag | [Add inputs to a pipeline](pipelines.md#add-inputs-to-a-pipeline) |
| Run a failed run again | [Retry a job after a failure](pipelines.md#retry-a-job-after-a-failure) |
| Wait for a person | [Gates](gates.md#pause-a-job-for-approval) |
| Deploy after a merge, on runners that hold the deploy credentials | [Deploy the merged commit](linked-jobs.md#deploy-the-merged-commit) |
| Leave each pull request of one pipeline to a person | [Observe one pipeline](merging.md#observe-one-pipeline) |
| Take screenshots of a web app | [Runners with a browser](runners.md#runners-with-a-browser) |
| Start jobs on a schedule | [Automations](automations.md) |

Reach the forge of the job only through `tsune` in your scripts and agent prompts, as the recipes do.
Your pipeline then works on every forge that Tsune supports.
[Commands for steps](step-reference.md#commands-for-steps) describes `tsune checkout`, `tsune push`,
`tsune pr open` and `tsune merge`. [Variables](step-reference.md#variables) lists the tokens and the
variables that a step gets.
