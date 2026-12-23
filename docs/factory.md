# Factory files

The factory is the set of plain files that say how Jidoka does work: pipelines, agents,
prompts, scripts, skills and automations. It is normally the directory `factory/` beside
`config.yaml`, in the same git repository. Change these files to change what every job does,
then check them and reload the control plane.

```text
factory/
  pipelines/<name>.yaml     a list of steps
  agents/<name>.md          an agent: its harness, model, effort, advisor and prompt
  prompts/<name>.md         text every agent shares, such as rules.md
  scripts/<name>            shell scripts that steps run
  skills/<name>/SKILL.md    a skill: how an agent works, with the files it links to
  projects/<repo>/          a project overlay: prompts/ and skills/ for one project's jobs
  automations/<name>.md     YAML front matter and a prompt
  prices.yaml               what each model's tokens cost, for an agent that reports no cost
  manifest.yaml             hashes of the shipped files as last installed
```

Keep what an agent is told in `agents/`, and shell in `scripts/`. Keep a pipeline to a short list
of steps that call them.

## Check the factory

Check the factory before each restart or reload, and in CI on each change to `factory/`.

1. In the configuration directory, run `jidoka factory check`.

   ```sh
   $ jidoka factory check
   factory loads: 4 pipelines, 9 agents, 0 automations
   ```

   The command runs the checks that `jidoka start` and `jidoka reload` run on the factory
   directory and `config.yaml`. It needs no server, no database and no network.
2. If the factory does not load, fix each problem that the command prints, and run it again.
   The command prints one problem a line, with the path of the file inside the factory, and
   exits 1.
3. To check another `config.yaml`, add `--config <file>`.
4. To check another factory directory against that `config.yaml`, add `--dir <directory>`. In CI,
   use it to check the `factory/` of a pull request.

The web app shows the same problems for a change to the factory on Pipelines, Agents, Automations
and Evals, before you press **Reload**.

## Reload the factory

1. Run `jidoka factory check`.
2. Run `jidoka reload`.
   If the new factory is valid, the control plane uses it for each run queued after the reload.
   If it is not valid, the control plane keeps the factory that it has and reports the problem.
3. If `jidoka reload` names a setting that needs a restart, restart the control plane.

A control plane that runs as separate processes, one for each role, cannot reload. Check its
factory, then restart it.

## Upgrade shipped factory files

A newer Jidoka binary can ship new versions of the factory files that `jidoka init` installed. The
control plane then lists the files that are out of date in a warning at startup and on the
Settings page.

1. In the configuration directory, run `jidoka factory upgrade`.
   The command updates the files that your team did not edit, and creates shipped files that are
   missing. For each file that your team edited, it prints a diff against the shipped version and
   changes nothing.
2. If you want the shipped version of an edited file, run `jidoka factory upgrade --force`.
   This overwrites every edited file with its shipped copy.
3. Commit the changed files and `factory/manifest.yaml`.
4. Run `jidoka reload`. You do not need to restart the control plane.

## Score merged changes

The shipped `score` pipeline gives a merged change a score from 1 to 5, with a short summary. No
job runs it until you opt in. Score a share of the merges to compare pipelines and models over time.

1. Add a pipeline that extends `default` and starts `score` when its pull request merges:

   ```yaml
   # pipelines/scored.yaml
   description: Run the default pipeline, and score one in five of the merged changes.
   extends: default
   on_merge:
     - pipeline: score
       sample: 0.2
   ```

2. Set `default_pipeline: scored` in `config.yaml`, or name `scored` in a job.
3. To score with another harness or model, change the front matter of `agents/score.md`.
4. Run `jidoka reload`.
5. After some merges, read the scores with `ListScores` of the `InsightsService` API. It can keep
   the scores of one repository, one pipeline or one span of time.

The scorer job is a linked job of the job that it scores. The `score` agent reads the request and
the diff of the merge commit, changes nothing and writes
[`score.json`](step-reference.md#control-files). The score blocks nothing, and never changes the job that
it is about. The pipeline has a [budget](budgets.md) of its own.

After a rebase merge of more than one commit, the merge commit is the last of them. The agent then
sees only that commit's diff. A squash merge or a merge commit gives it the whole change.

## Settings that need a restart

`jidoka reload` applies the factory and the reloadable settings in `config.yaml`. These settings
apply only when the control plane starts again:

| Setting | Where |
| --- | --- |
| `server.listen`, `server.public_url`, `server.trusted_proxies` | `config.yaml` |
| `server.database` | `config.yaml` |
| `server.tls_cert`, `server.tls_key` | `config.yaml` |
| `auth.*` | `config.yaml` |
| `notify.webhook` | `config.yaml` |
| Environment variables of the process, such as `GH_TOKEN` and `LINEAR_*` | the environment |

If one of these settings is different in the file, `jidoka reload` names it and does not apply
it. [Configuration](configuration.md) describes every setting.

## Factory topics

| Topic | Page |
| --- | --- |
| Steps, inputs, retries and timeouts | [Pipelines](pipelines.md) |
| Gates | [Gates](gates.md) |
| Triggers and linked jobs | [Linked jobs](linked-jobs.md) |
| The commands, variables and files of a step | [Step reference](step-reference.md) |
| Pipelines to copy | [Pipeline recipes](recipes.md) |
| Agents, harnesses, skills and project overlays | [Agents](agents-and-skills.md) |
| Jobs that start on a schedule or by hand | [Automations](automations.md) |
| The merge gate, merge policies and the tripwire | [Merging](merging.md) |
| The changes that Jidoka holds before a push | [Push guard](push-guard.md) |
| Repository checks and formal checks | [Checks](checks.md) |
| Failed checks and review comments on an open pull request | [PR Steward](pr-steward.md) |
| Lessons that Jidoka learns from corrections | [Lessons](lessons.md) |
| Prices and budgets | [Budgets](budgets.md) |
| Workspaces that stay ready between jobs | [Warm workspaces](warm-workspaces.md) |
| Work across the projects of a home repository | [Home repository](home-repository.md) |

## How it works

The control plane reads the factory when it starts. If the factory does not load, the start
stops: the process prints every problem and exits, and nothing else runs.

`jidoka reload` reads the factory and `config.yaml` again, so a change to pipelines, agents,
prompts, scripts, skills, automations or a reloadable setting needs no restart. If the new
factory is not valid, the running control plane stays as it was.

Each run keeps the factory that it was queued with. A run that is queued or running when you
reload does not change.

`jidoka init` records the SHA-256 hash of each file that it installs in `factory/manifest.yaml`.
`jidoka factory upgrade` compares each file with this hash. A file that matches an older shipped
hash is unedited, so the command can replace it.
