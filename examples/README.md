# Examples

This folder has the configuration that `tsune init` writes, the built-in factory files, and templates
and recipes that you copy by hand.

## Files that `tsune init` writes

`tsune init [directory]` writes these files to the current directory, or to the directory that you
name.

| Path | What it holds |
| --- | --- |
| `config.yaml` | The configuration of the control plane. |
| `runner.yaml` | The configuration of a local runner. |

## Built-in factory files

The `tsune` program holds the files in `factory/`, so an update of Tsune updates them. To change one,
copy it with [`tsune setup eject`](../docs/factory.md#change-a-built-in-file).

| Path | What it holds |
| --- | --- |
| `factory/agents/` | The agents: `implement`, `fix-checks`, `review`, `revise`, `publish`, and `merge-gate`. Each file names its harness (`agy`, `claude`, `codex`, or `pi`), an optional model, and the agent's prompt. |
| `factory/prompts/` | Shared prompts: `rules.md` for every agent, and `merge-policy.md` for `merge-gate`. |
| `factory/scripts/` | Shell scripts that steps find on `PATH`. |
| `factory/pipelines/default.yaml` | The default pipeline: `checkout`, `implement`, `check`, `publish`, `merge-gate`, and `merge`. |

`default` does not use `review`, `revise` and their scripts. The review pipelines that you add use
them, such as `pipelines/cross-model-review.yaml`.

## Files that you copy by hand

| Path | What it holds |
| --- | --- |
| `merge-policies/` | Starter `.tsune/merge-policy.md` templates: `conservative`, `balanced`, `fast-startup`, and `strict-fintech`. See [Merge policies](../docs/merging.md#choose-a-merge-policy). |
| `pipelines/` | Pipeline recipes to copy: cross-model review, a plan for a change in several repositories, and formal checks before the merge. See [Pipeline recipes](../docs/recipes.md). |

`tsune init` does not install the recipes in `pipelines/`. [Install a
recipe](../docs/recipes.md#install-a-recipe) has the commands.

## Run the default steps on another harness

To run the same steps on another harness or model, add a pipeline with `extends: default`. Give it
`harness:` and `model:` overrides for the pipeline or for each step. You copy no agent or script:

```yaml
description: Default steps on Antigravity (Gemini 4 Neon).
extends: default
harness: agy
model: gemini-4-neon-high
```

## How the shipped pipeline works

- **`default`**: The `check` step runs the [repository checks](../docs/checks.md#repository-checks)
  in `.tsune/checks.yaml` before the pipeline pushes anything. When the project's `auto_merge` is
  on, approved pull requests of low risk merge once their checks pass.
