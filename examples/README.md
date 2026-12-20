# Examples

`jidoka init [directory]` copies these files to the current directory, or the one named:

- `config.yaml` configures the control plane.
- `runner.yaml` configures a local runner.
- `factory/agents/` holds the agents (`implement`, `fix-checks`, `review`, `revise`,
  `publish`, and `merge-gate`). Each file names its harness (`agy`, `claude`, `codex`, or `pi`),
  an optional model, and the agent's prompt.
- `factory/prompts/` holds shared prompts (`rules.md` for every agent, and `merge-policy.md`
  for `merge-gate`).
- `factory/scripts/` holds shell scripts on `PATH`.
- `factory/pipelines/default.yaml` is the default pipeline: `checkout`, `implement`, `check`,
  `publish`, `merge-gate`, and `merge`. `check` runs the
  [repository checks](../docs/factory.md#repository-checks) in `.jidoka/checks.yaml` before the
  pipeline pushes anything. When the project's `auto_merge` is on, low-risk approved pull requests
  merge once their checks pass. (`review`, `revise`, and their scripts also ship in `factory/` for
  opt-in review pipelines such as `pipelines/cross-model-review.yaml`.) You can run the same steps
  on another harness or model without copying agents or scripts. To do this, add a pipeline with
  `extends: default` and pipeline-level or per-step `harness:` and `model:` overrides:

  ```yaml
  description: Default steps on Antigravity (Gemini 4 Neon).
  extends: default
  harness: agy
  model: gemini-4-neon-high
  ```

- `factory/pipelines/formal-verify.yaml` is the default pipeline with a `verify` step before
  `merge`. It runs the repository's [formal checks](../docs/factory.md#formal-checks) in
  `.jidoka/verify/` that the change touches. When one fails or drifted, it leaves the pull request
  open for a person. In a repository with no formal checks, it merges as `default` does.

- `factory/pipelines/lessons.yaml` is the lessons pass, with its agents `lessons-group` and
  `lessons-write` and `scripts/lessons-write.sh`. It groups the corrections people made on merged
  jobs into lessons. It proposes the ones that qualify in one pull request on the factory, and a
  person merges or closes that pull request. It runs only when an automation starts it:
  [`automations/lessons.md`](automations/lessons.md) runs it weekly once you set its `repo`. See
  [Lessons from corrections](../docs/factory.md#lessons-from-corrections).

`merge-policies/` holds starter `.jidoka/merge-policy.md` templates (`conservative`,
`balanced`, `fast-startup`, and `strict-fintech`). See [Merge policies](../docs/merge-policies.md).

`pipelines/` holds copy-paste pipeline recipes (cross-model review, spec with approval gate,
`on_merge` staged deploy, parameterized `inputs` with `trigger`, and PR-only observe mode).
`jidoka init` does not install them. Copy the ones you want into `factory/pipelines/` and run
`jidoka reload`. See [Pipeline recipes](../docs/pipelines.md).
