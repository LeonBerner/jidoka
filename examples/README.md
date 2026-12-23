# Examples

These files are a working control plane, runner and factory to start from.
`jidoka init [directory]` copies them to the current directory, or to the directory that you
name. The `merge-policies/` and `pipelines/` folders hold templates and recipes that you copy by
hand.

## Files that `jidoka init` installs

| Path | What it holds |
| --- | --- |
| `config.yaml` | The configuration of the control plane. |
| `runner.yaml` | The configuration of a local runner. |
| `factory/agents/` | The agents: `implement`, `fix-checks`, `review`, `revise`, `publish`, and `merge-gate`. Each file names its harness (`agy`, `claude`, `codex`, or `pi`), an optional model, and the agent's prompt. |
| `factory/prompts/` | Shared prompts: `rules.md` for every agent, and `merge-policy.md` for `merge-gate`. |
| `factory/scripts/` | Shell scripts that steps find on `PATH`. |
| `factory/pipelines/default.yaml` | The default pipeline: `checkout`, `implement`, `check`, `publish`, `merge-gate`, and `merge`. |
| `factory/pipelines/formal-verify.yaml` | The default pipeline with a `verify` step before `merge`. |
| `factory/pipelines/lessons.yaml` | The lessons pass, with its agents `lessons-group` and `lessons-write` and `scripts/lessons-write.sh`. |
| `factory/pipelines/score.yaml` | The pipeline that scores a merged change, with its agent `score`. |

`review`, `revise`, and their scripts also ship in `factory/`. Review pipelines that you opt in
to use them, such as `pipelines/cross-model-review.yaml`.

## Files that you copy by hand

| Path | What it holds |
| --- | --- |
| `automations/lessons.md` | An automation that runs the lessons pass weekly, once you set its `repo`. |
| `automations/review-lessons.md` | An automation that runs the `review-lessons` recipe monthly, once you set its `repo` and `repositories`. |
| `merge-policies/` | Starter `.jidoka/merge-policy.md` templates: `conservative`, `balanced`, `fast-startup`, and `strict-fintech`. See [Merge policies](../docs/merging.md#choose-a-merge-policy). |
| `pipelines/` | Pipeline recipes to copy: cross-model review, spec with approval gate, `on_merge` staged deploy, parameterized `inputs` with `trigger`, PR-only observe mode, and lessons from review comments. See [Pipeline recipes](../docs/recipes.md). |

`jidoka init` does not install the recipes in `pipelines/`. Copy the ones that you want into
`factory/pipelines/`, and run `jidoka reload`.

## Run the default steps on another harness

To run the same steps on another harness or model, add a pipeline with `extends: default`. Give it
`harness:` and `model:` overrides for the pipeline or for each step. You copy no agent or script:

```yaml
description: Default steps on Antigravity (Gemini 4 Neon).
extends: default
harness: agy
model: gemini-4-neon-high
```

## How the shipped pipelines work

- **`default`**: The `check` step runs the [repository checks](../docs/checks.md#repository-checks)
  in `.jidoka/checks.yaml` before the pipeline pushes anything. When the project's `auto_merge` is
  on, approved pull requests of low risk merge once their checks pass.
- **`formal-verify`**: The `verify` step runs the repository's
  [formal checks](../docs/checks.md#formal-checks) in `.jidoka/verify/` that the change touches.
  When one fails or drifted, the pipeline leaves the pull request open for a person. In a
  repository with no formal checks, the pipeline merges as `default` does.
- **`lessons`**: The lessons pass groups the corrections that people made on merged jobs into
  lessons. It proposes the lessons that qualify in one pull request on the factory, and a person
  merges or closes that pull request. It runs only when an automation starts it. See
  [Lessons from corrections](../docs/lessons.md).
- **`score`**: One agent scores a merged change from 1 to 5 against its request. It changes nothing.
  It runs only when a pipeline names it under `on_merge`. See
  [Score merged changes](../docs/factory.md#score-merged-changes).
