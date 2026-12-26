# <picture><source media="(prefers-color-scheme: dark)" srcset=".github/assets/tsune-mark-dark.svg"><img src=".github/assets/tsune-mark-light.svg" alt="" width="32" align="top"></picture> Tsune

Tsune is a job runner for coding agents. Your team assigns work in one place. Every job runs the
same steps on machines that you control: a laptop, a VM, Docker with optional gVisor, or
Kubernetes. Everyone sees what each job does, and which jobs wait on a person. Tsune is
early-access, open-source software.

Read the [guides](docs/README.md).

<picture><source media="(prefers-color-scheme: dark)" srcset=".github/assets/jobs-dark.png"><img src=".github/assets/jobs-light.png" alt="The list of jobs in the web app, with sample data. It has the groups Needs a person, Failed, On the line and Finished." width="640"></picture>

- **One place for the team.** One control plane holds every job. Anyone who is signed in sees each
  job step by step, with live output, and opens its pull request from there.
- **Steps you define.** A pipeline is a list of steps in a YAML file in your repository. Each step
  runs an agent (`claude`, `codex`, `pi` or `agy`, with its own model and prompt) or a shell
  command. A test step is a check that an agent cannot skip.
- **Jobs that finish.** Each job is a durable workflow, so the control plane does not lose it when
  it restarts or deploys. A lost runner, a failed run and failed checks start a new run, as the
  pipeline's `retry:` block says.
- **Runs anywhere.** A runner is a small daemon that dials out to the control plane, so it needs no
  inbound route. Start one on a Mac or a Linux VM (in a sandbox if you like), Docker or Kubernetes.
- **Any trigger.** A job starts from the web app, a schedule, an issue tracker, or `curl`
  against the run API.
- **Code that you can trace.** `tsune blame` says which job each line of a file came from, and why
  that job ran.
- **Changes you can measure.** **Insights** compares harnesses and models by success rate, time to
  merge and cost. `tsune eval` replays past jobs with a changed prompt, model or pipeline before
  you ship the change. Tsune can send each job to your OpenTelemetry collector as one trace.

**Supported harnesses:** <picture><source media="(prefers-color-scheme: dark)" srcset=".github/assets/harness-claude-dark.svg"><img src=".github/assets/harness-claude-light.svg" alt="Claude logo" height="20" align="top"></picture> Claude Code by Anthropic, <picture><source media="(prefers-color-scheme: dark)" srcset=".github/assets/harness-openai-dark.svg"><img src=".github/assets/harness-openai-light.svg" alt="OpenAI logo" height="20" align="top"></picture> Codex by OpenAI, <picture><source media="(prefers-color-scheme: dark)" srcset=".github/assets/harness-google-dark.svg"><img src=".github/assets/harness-google-light.svg" alt="Google logo" height="20" align="top"></picture> Antigravity by Google, and Pi. Logos belong to their owners. Tsune is not made by or tied to these companies.

[Vision](VISION.md) says what Tsune is for, where it goes, and what is built.

## Install

> **Note:** No release of Tsune exists yet. The install script and `tsune update` cannot install
> one, and the images in the guides do not exist. The version `v0.9.0` in the commands below is not
> a release of Tsune.

Until the first release, build Tsune from source, as
[Set up and contribute](docs/dev/setup.md#build-and-run-tsune) says.

Install the latest stable release for Linux or macOS (`amd64` or `arm64`):

```sh
curl -fsSL https://raw.githubusercontent.com/LeonBerner/tsune/main/install.sh | sh
```

The script checks the download against the release's SHA-256 checksums. When the GitHub CLI is
signed in, it also checks the build provenance attestation.

### Check a download

Every release archive and container image carries a signed build provenance attestation. To check
that this repository's release workflow built a download, run:

<!-- x-release-please-start-version -->
```sh
gh attestation verify tsune_0.9.0_linux_amd64.tar.gz --repo LeonBerner/tsune
gh attestation verify oci://ghcr.io/leonberner/tsune:v0.9.0 --repo LeonBerner/tsune
```
<!-- x-release-please-end -->

### Upgrade

Upgrade an install in place:

<!-- x-release-please-start-version -->
```sh
tsune update                   # latest release
tsune update --version=v0.9.0  # a specific release
```
<!-- x-release-please-end -->

`tsune update` installs a release only when Tsune's release key signed its checksums. It refuses
an older release unless you pass `--allow-downgrade`.

## Quick start

These steps run the control plane and one local runner on your machine. You need Git, the GitHub
CLI, signed in with `gh auth login`, and a supported coding agent CLI on your `PATH`: `claude`,
`codex`, `pi` or `agy`.

The agents run with your own logins. To keep them away from your home folder, run Tsune in one
container instead, as [Docker](docs/docker.md) says.

1. Make a directory for Tsune's configuration, and run `tsune init` in it. Replace `owner/name`
   with a repository that you control.

   ```sh
   gh auth refresh -s workflow
   mkdir my-tsune && cd my-tsune
   git init
   tsune init --repo owner/name --handle "$(gh api user --jq .login)" --login
   ```

2. Print a token, and start the control plane.

   ```sh
   tsune token create "$USER"
   GH_TOKEN=$(gh auth token) tsune start
   ```

3. Start the local runner in another terminal, in the same directory.

   ```sh
   GH_TOKEN=$(gh auth token) tsune runner start
   ```

4. Open `http://127.0.0.1:7331`, sign in with the token, and select **New job**.

The [quick start](docs/quick-start.md) explains each step. It also says what `tsune init` writes,
how to use API keys, and what to set up for a team.

## Use Tsune

Jobs start from these places:

- the web app: **New job** or **Automations**
- the [run API](docs/run-api.md)
- a schedule
- [GitHub Issues](docs/github-issues.md),
  [Forgejo issues](docs/forgejo.md#5-take-work-from-issues-optional) or [Linear](docs/linear.md)
- a [`trigger:` or `on_merge:`](docs/linked-jobs.md#triggers-and-on_merge) step in another job's
  pipeline

Each job works on its own branch, and the default pipeline opens one pull request. Steps run
headless and never stop to ask a question. When an agent has to guess, it lists each guess under
**Assumptions** in the pull request. To have a job wait for a person between steps, add a
[`gate:` step](docs/gates.md#pause-a-job-for-approval) to its pipeline.

### Control a job

- **Stop a job.** Call `JobService/CancelJob`.
- **Run an ended job again.** Call `JobService/RerunJob`, as the [run API](docs/run-api.md) says.
- **Apply a change.** After you edit `config.yaml` or `factory/`, run `tsune reload`. The change
  applies without a restart.
- **Get alerts.** To send a Slack-compatible webhook when a job needs a person or fails, set
  `notify.webhook` and `server.public_url` in `config.yaml`.

### Web app pages

Press <kbd>⌘</kbd> <kbd>K</kbd> (<kbd>Ctrl</kbd> <kbd>K</kbd> on Linux) anywhere in the web app to
open a job or a page, or to approve a gate.

| Page | What it shows |
| --- | --- |
| Home | What waits on you. For an admin, what setup still needs. Every job paused at a gate you can decide. Then every job you started that failed in the last week |
| Insights | Three views (**Overview**, **Models**, and **Spending**) over 7, 30, or 90 days: time to merge, human touches, waiting gates, pull requests opened and merged, success rate, run and wait times, a comparison of each harness and model, daily spend, cost per merged pull request, tokens, and the context a run starts with |
| Jobs | Every job in one list, grouped as **Needs a person**, **Failed**, **On the line**, and **Finished**, beside a preview of the job selected. Views (**All**, **Started by me**, **Needs a person**, **On the line**, **Failed**, **From automations**, and any you save) and filters by project, pipeline, source, harness, starter, and state narrow it. Each row shows the job's state, ID, project, pipeline, source, merge-gate risk, pull request, a lamp for each step while it is live, and its age. `J` and `K` move through the list, and `Enter` opens a job |
| Job | One job: its result, a **Gate** panel with the change so far, and **Approve**, **Send back** and **Deny**, while it waits, the merge-gate verdict, parent and child jobs, the prompt, each step and its state, every run with live output, and deliveries to trackers that failed. **Run again** starts an ended job again. **Fork** tries its work with another prompt, harness or model, and the page compares the two jobs |
| Pipelines and Agents | The pipelines in `factory/pipelines/`, each step and the agent it runs, and every agent in `factory/agents/` |
| Evals | The eval that runs, comparing the live factory with the factory directory's changes on replayed jobs (jobs that succeeded, merge gate would allow, median run time, spend per job), each job beside its replay, and past evals. Start one with **Run eval** above any Factory page |
| Automations | Saved and scheduled jobs from the database or `factory/automations/`. Create, edit, and run them, as they are or with a one-off prompt, harness, model, `runs_on`, or pipeline inputs |
| New job | Pick a repository and a pipeline, fill in the pipeline's inputs, write a prompt, and start a job |
| Runners | Each runner (`local`, `docker`, `docker (runsc)` or `kubernetes`), its labels and harnesses, busy slots, and queue wait times |
| Settings | Projects, each with its auto-merge switch, cap and home repository. Integrations (GitHub with its App, Forgejo, Linear and OpenTelemetry). Team and invites. Tokens. Your account |

## How a job ships

Every job uses the `default` pipeline unless it names another.

| Step | What it does |
| --- | --- |
| `checkout` | Clones the repository onto the job's branch |
| `implement` | Plans briefly, writes tests, runs the repository's checks, and reviews its own diff |
| `check` | Runs the checks that the repository declares in `.tsune/checks.yaml`, if any. When one fails, an agent gets one round to fix it. Tsune never pushes a change that still fails ([repository checks](docs/checks.md#repository-checks)) |
| `publish` | Opens one pull request. The built-in agent file `agents/publish.md` says how to write it |
| `merge-gate` | Runs without GitHub credentials. It rates the risk of the change against `.tsune/merge-policy.md` on the default branch, or `prompts/merge-policy.md` of the factory when the repository has none |
| `merge` | Posts the merge-gate comment, and hands the pull request to the control plane so that the runner does not wait on CI |

- **Observe mode.** Every project starts in observe mode: the merge gate comments on every pull
  request, and a person merges it.
- **Auto-merge.** Turn on **Auto-merge** for a project on Settings → Projects. For a project that
  `config.yaml` lists, you can set `auto_merge: true` under
  [`projects`](docs/configuration.md#control-plane-configyaml) instead.
- **The merge rule.** With auto-merge on, the control plane merges a pull request once the merge
  gate rated it `low` risk and all checks pass. Go code applies that rule, not an agent. Branch
  protection still decides what can merge.
- **Review.** A pull request rated `medium` or `high` stays open in **Review** for a person. An
  auto-merging pull request that waits on checks shows `Waiting for CI`.
- **Fixes.** When CI fails or another merge causes a conflict, **PR Steward** starts a fix run on
  the same branch. It stops when a person pushed to the branch. It tries as often as the
  pipeline's `retry.checks_failed` says, or `github.steward_retries` times (`2` by default).
- **Reviewers.** Reviewers can send a job back to work from its pull request. They request
  changes, comment on the diff, or write `/tsune fix`, `/tsune stop` or `/tsune retry`
  ([PR Steward](docs/pr-steward.md#review-comments)).
- **Second model.** Opt-in pipelines such as
  [`cross-model-review.yaml`](examples/pipelines/cross-model-review.yaml) add `review` and
  `revise` steps on a second model family.

[Merging](docs/merging.md), [Retries](docs/pipelines.md#retries) and [Security](SECURITY.md) say
more. To check a change to a prompt, a model or a pipeline on past jobs before you reload, see
[Evals](docs/evals.md).

## How it fits together

One control plane holds jobs, runs and pipelines in SQLite or PostgreSQL, and it never runs a step.
Each job is a [DBOS](docs/adr/0013-durable-execution-with-dbos.md) workflow, and every change to a
job appends an event to that job's log. Runners on Macs, VMs, Docker or Kubernetes each hold one
stream open to the control plane, and take runs from it
([runner protocol](docs/runner-protocol.md)). To run steps somewhere else, write your own runner
with the Go runner SDK, and check it with the conformance suite. On PostgreSQL, the API, the job
workflows and the live updates can run as separate processes from one binary, with
`tsune start --role`. [Architecture](ARCHITECTURE.md) says more.

## Guides

| Guide | What it covers |
| --- | --- |
| [Documentation](docs/README.md) | Every guide |
| [Quick start](docs/quick-start.md) | Running a first job on your machine |
| [Factory](docs/factory.md) | The factory's files, and how to change, check and reload them |
| [Pipelines](docs/pipelines.md) | Steps, inputs, retries and timeouts |
| [Gates](docs/gates.md) | Steps that pause a job until a person approves it |
| [Linked jobs](docs/linked-jobs.md) | Jobs that start other jobs, such as a deploy after a merge |
| [Recipes](docs/recipes.md) | Pipelines to copy for cross-model review, a change in several repositories, and formal checks |
| [Merging](docs/merging.md) | The merge gate, merge policies and the tripwire |
| [Push guard](docs/push-guard.md) | The changes that Tsune holds before a push |
| [Checks](docs/checks.md) | Repository checks and formal checks |
| [Runners](docs/runners.md) | Local runners, Docker (with optional gVisor) and Kubernetes |
| [Configuration](docs/configuration.md) | Every setting |
| [Run API](docs/run-api.md) | Starting and following jobs from any system |
| [Credentials](docs/credentials.md) | Which credential to use, and why |
| [Docker](docs/docker.md) | Running the control plane and a runner in one container with one `docker run` |
| [VM deployment](docs/vm-deployment.md) | Running and upgrading on a Linux VM |
| [Runner protocol](docs/runner-protocol.md) | Writing your own runner with the Go SDK and the conformance suite |
| [Skills](skills/README.md) | The router skill, playbooks and principles. Every factory ships them |

## Work on Tsune

```sh
just test-unit   # seconds
just check       # most of what CI runs
```

The Go tests run whole jobs end to end, with fake `claude` and `gh` commands and a local Git
remote. See [Set up and contribute](docs/dev/setup.md).

Tsune does not accept outside contributions yet. Bug reports are welcome. Report a vulnerability
through [SECURITY.md](SECURITY.md), not a public issue.

Tsune uses the [MIT License](LICENSE).
