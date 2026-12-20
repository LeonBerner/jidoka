# <picture><source media="(prefers-color-scheme: dark)" srcset=".github/assets/jidoka-mark-dark.svg"><img src=".github/assets/jidoka-mark-light.svg" alt="" width="32" align="top"></picture> Jidoka

A job runner for coding agents. Your team assigns work in one place, and every job runs the
same steps on machines you control (a laptop, a VM, Docker with optional gVisor, or
Kubernetes). Everyone sees what each job is doing and which jobs wait on a person. Jidoka is
early-access, open-source software.

Jidoka is the Toyota rule that a machine stops itself when something goes wrong, and a person
comes to look. The mark is the andon cord that any worker on the line can pull, drawn as a J.

- **One place for the team.** One control plane holds every job. Anyone signed in sees each
  job step by step, with live output, and opens its pull request from there. **Home**
  lists the gates you can approve and the jobs you started that failed.
- **Steps you define.** A pipeline is a list of steps in a YAML file in your repository. The
  default pipeline checks out the repository, implements the change, opens a pull request,
  rates its risk with a merge gate, and merges it. Add a review on a second model, pause at an
  approval gate (`gate:`), or start downstream jobs with `trigger:` and `on_merge:`. Each step
  runs an agent (`claude`, `codex`, `pi`, or `agy`, with its own model and prompt) or a shell
  command. A test step is a check that an agent cannot skip. See
  [Pipeline recipes](docs/pipelines.md).
- **Jobs that finish.** Each job is a durable workflow, so the control plane does not lose it when
  it restarts or deploys. A lost runner, a failed run and failed checks start a new run, as the
  pipeline's `retry:` block says.
- **Runs anywhere.** A runner is a small daemon that dials out to the control plane, so it needs
  no inbound route. Start one on a Mac or a Linux VM (in a sandbox if you like), Docker
  or Kubernetes. To run steps somewhere else, write your own runner with the Go runner SDK and
  check it with the conformance suite.
- **Any trigger.** The web app (**New job** and **Automations**), a schedule,
  [GitHub Issues](docs/github-issues.md), [Forgejo issues](docs/forgejo.md#5-take-work-from-issues-optional),
  [Linear](docs/linear.md), an [MCP](docs/mcp.md) bot, or `curl` against the
  [run API](docs/run-api.md).
- **Changes you can measure.** **Insights** compares harnesses and models by success rate,
  time to merge and cost. `jidoka eval` replays past jobs with a changed prompt, model or
  pipeline before you ship the change. Jidoka can send each job to your OpenTelemetry collector as one
  trace.

**Supported harnesses:** <picture><source media="(prefers-color-scheme: dark)" srcset=".github/assets/harness-claude-dark.svg"><img src=".github/assets/harness-claude-light.svg" alt="Claude logo" height="20" align="top"></picture> Claude Code by Anthropic, <picture><source media="(prefers-color-scheme: dark)" srcset=".github/assets/harness-openai-dark.svg"><img src=".github/assets/harness-openai-light.svg" alt="OpenAI logo" height="20" align="top"></picture> Codex by OpenAI, <picture><source media="(prefers-color-scheme: dark)" srcset=".github/assets/harness-google-dark.svg"><img src=".github/assets/harness-google-light.svg" alt="Google logo" height="20" align="top"></picture> Antigravity by Google, and Pi. Logos belong to their owners. Jidoka is not made by or tied to these companies.

Each job works on its own branch, and the default pipeline opens one pull request. Steps run
headless and never stop to ask a question. To have a job wait for a person between steps, add
a [`gate:` step](docs/factory.md#approval-gates) to its pipeline.

[Vision](VISION.md) says what Jidoka is for, where it is, and what comes next.

## Install

Install the latest stable release for Linux or macOS (`amd64` or `arm64`). The script checks
the download against the release's SHA-256 checksums. When the GitHub CLI is signed in, it also
checks the build provenance attestation:

```sh
curl -fsSL https://raw.githubusercontent.com/LeonBerner/jidoka/main/install.sh | sh
```

Every release archive and container image carries a signed build provenance attestation. To check
that this repository's release workflow built a download:

<!-- x-release-please-start-version -->
```sh
gh attestation verify jidoka_0.7.0_linux_amd64.tar.gz --repo LeonBerner/jidoka
gh attestation verify oci://ghcr.io/leonberner/jidoka:v0.7.0 --repo LeonBerner/jidoka
```
<!-- x-release-please-end -->

Upgrade an install in place. `jidoka update` installs a release only when Jidoka's release key
signed its checksums. It refuses an older release unless you pass `--allow-downgrade`:

<!-- x-release-please-start-version -->
```sh
jidoka update                   # latest release
jidoka update --version=v0.7.0  # a specific release
```
<!-- x-release-please-end -->

<a id="quick-start"></a>

## Quick start

These steps run the control plane and one local runner on your machine with the `jidoka` binary
from [Install](#install). To build from source instead, see [Development](docs/development.md).
To keep agents away from your home folder and logins, run both in one container instead:
see [Docker](docs/docker.md).
You need Git, the GitHub CLI signed in with `gh auth login`, and a supported coding agent CLI on
your `PATH` (`claude`, `codex`, `pi`, or `agy`). Give the GitHub CLI the `workflow` scope too, so
jobs can push changes to `.github/workflows/`. Jidoka holds each of those changes until a person
[allows it](docs/factory.md#push-guard):

```sh
gh auth refresh -s workflow
mkdir my-jidoka && cd my-jidoka
git init
jidoka init --repo owner/name --handle "$(gh api user --jq .login)" --login
```

Replace `owner/name` with a repository you control. Jidoka runs from the directory that holds
its configuration. So keep that directory in git, and run every command below from there (or pass
`--config`). `jidoka init` writes these files, and you commit all of them:

```text
config.yaml          the control plane
runner.yaml          a local runner
factory/pipelines/   the default pipeline, a short list of steps
factory/agents/      the agents those steps run: harness, model and prompt
factory/prompts/     rules every agent follows
factory/scripts/     the shell those steps run
```

It also creates `.jidoka/`, which holds the database and a token for the local runner, and adds
it to `.gitignore`.

- **Local login or API keys.** `--login` sets `credentials: []` and `login: true` in `runner.yaml`, so
  steps reuse the CLI logins in your real home directory. With the sandbox, steps get a
  private home that holds a copy of your Codex and Pi logins, and Claude Code needs
  `CLAUDE_CODE_OAUTH_TOKEN` (from `claude setup-token`) in `credentials`. See
  [Login mode](docs/credentials.md#login-mode). To use API keys such as `ANTHROPIC_API_KEY` or
  `OPENAI_API_KEY` instead, omit `--login`. List each key with its hosts under `credentials:` in
  `runner.yaml`, which starts with `ANTHROPIC_API_KEY`. Export the keys where the runner starts.
  Steps never hold the keys: the runner fills them in on the way to those hosts. With no
  flags, `jidoka init` writes starter templates where you set `github.handle`,
  `github.repositories`, and `credentials` by hand. See [Credentials](docs/credentials.md).
- **Sandbox.** `--sandbox` sets `sandbox.enabled: true` in `runner.yaml`. Then each step runs
  in Seatbelt on macOS or bubblewrap on Linux, and can write only its own run. See
  [Sandboxing local runs](docs/runners.md#sandboxing-local-runs).
- **Other harnesses.** The starter agents use `claude`. To run `codex`, `pi`, or `agy`, or to
  mix harnesses across steps, set `harness` in `factory/agents/*.md` and put that CLI on
  `PATH`. When `claude-agent-acp` is on `PATH`, Claude Code runs through the Agent Client
  Protocol. See [Agents](docs/factory.md#agents).

1.  Create an operator token and print it, so you can sign in to the web app and use `$TOKEN`
    from the shell:

    ```sh
    TOKEN=$(jidoka token create "$USER")
    echo "$TOKEN"
    ```

2.  Start the control plane in one terminal and the local runner in another:

    ```sh
    GH_TOKEN=$(gh auth token) jidoka start
    ```

    ```sh
    GH_TOKEN=$(gh auth token) jidoka runner start
    ```

    `jidoka start` prints the control plane URL (`http://127.0.0.1:7331`), and
    `jidoka runner start` logs the harnesses it found on `PATH`.

3.  Open `http://127.0.0.1:7331`, paste the token to sign in, and select **New job**. Pick the
    repository, type what you want the agent to do, and select **Start job**. The agent does the
    work, opens a pull request, and merges it once its checks pass. To start the same job with
    `curl`:

    ```sh
    curl -sS -X POST http://127.0.0.1:7331/api/jidoka.v1.JobService/CreateJob \
      -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
      -d '{"key":"fix-1","repository":"owner/name","prompt":"Fix the toast position"}'
    ```

The pull request comes from whoever owns `GH_TOKEN`. For a team, use a
[GitHub App](docs/github-app.md) instead. Each run then gets a token for its own repository that
lasts an hour, and no runner holds a GitHub token. To work on repositories on a Forgejo server,
such as Codeberg, see [Forgejo](docs/forgejo.md).

To start jobs by labeling GitHub issues, follow the
[GitHub Issues guide](docs/github-issues.md#set-it-up). To start jobs by assigning Linear issues
to Jidoka, follow the [Linear setup guide](docs/linear.md#set-it-up).

## Using it

Jobs start from these places:

- the web app (**New job** or **Automations**)
- the [run API](docs/run-api.md) or [MCP](docs/mcp.md)
- a schedule
- [GitHub Issues](docs/github-issues.md),
  [Forgejo issues](docs/forgejo.md#5-take-work-from-issues-optional) or [Linear](docs/linear.md)
- a [`trigger:` or `on_merge:`](docs/factory.md#triggers-and-on_merge) step in another job's
  pipeline.

When an agent has to guess, it lists each guess under **Assumptions** in the pull request.

| Page | What it shows |
| --- | --- |
| Home | What waits on you. For an admin, what setup still needs. Every job paused at a gate you can decide. Then every job you started that failed in the last week |
| Insights | Three views (**Overview**, **Models**, and **Spending**) over 7, 30, or 90 days: time to merge, human touches, waiting gates, pull requests opened and merged, success rate, run and wait times, a comparison of each harness and model, daily spend, cost per merged pull request, tokens, and the context a run starts with |
| Jobs | Every job in one list, grouped as **Needs a person**, **Failed**, **On the line**, and **Finished**, beside a preview of the job selected. Views (**All**, **Started by me**, **Needs a person**, **On the line**, **Failed**, **From automations**, and any you save) and filters by project, pipeline, source, harness, starter, and state narrow it. Each row shows the job's state, ID, project, pipeline, source, merge-gate risk, pull request, a lamp for each step while it is live, and its age. `J` and `K` move through the list, and `Enter` opens a job |
| Job | One job: its result, a **Gate** panel with **Approve** and **Deny** while it waits, the merge-gate verdict, parent and child jobs, the prompt, each step and its state, every run with live output, and deliveries to trackers that failed. **Run again** starts an ended job again |
| Pipelines and Agents | The pipelines in `factory/pipelines/`, each step and the agent it runs, and every agent in `factory/agents/` |
| Evals | The eval that runs, comparing the live factory with the factory directory's changes on replayed jobs (jobs that succeeded, merge gate would allow, median run time, spend per job), each job beside its replay, and past evals. Start one with **Run eval** above any Factory page |
| Automations | Saved and scheduled jobs from the database or `factory/automations/`. Create, edit, and run them, as they are or with a one-off prompt, harness, model, `runs_on`, or pipeline inputs |
| New job | Pick a repository and a pipeline, fill in the pipeline's inputs, write a prompt, and start a job |
| Runners | Each runner (`local`, `docker`, `docker (runsc)` or `kubernetes`), its labels and harnesses, busy slots, and queue wait times |
| Settings | Projects, each with its auto-merge switch, cap and home repository. Integrations (GitHub with its App, Forgejo, Linear, MCP and OpenTelemetry). Team and invites. Tokens. Your account |

Press <kbd>⌘</kbd> <kbd>K</kbd> (<kbd>Ctrl</kbd> <kbd>K</kbd> on Linux) anywhere in the web app
to open a job or a page, or to approve a gate.

To stop a job, call `JobService/CancelJob`. To run an ended job again, call
`JobService/RerunJob` (see the [run API](docs/run-api.md)). After you edit `config.yaml` or
`factory/`, run `jidoka reload` to apply the change without a restart. To send a
Slack-compatible webhook when a job needs a person or fails, set `notify.webhook` and
`server.public_url` in `config.yaml`.

### How a pull request merges

Every job uses the `default` pipeline unless it names another. Its steps are `checkout`,
`implement`, `check`, `publish`, `merge-gate`, and `merge`:

1. `implement` plans briefly, writes tests, runs the repository's checks, and reviews its own
   diff.
2. `check` runs the checks the repository declares in `.jidoka/checks.yaml`, if any. When one
   fails, an agent gets one round to fix it. Jidoka never pushes a change that still fails
   ([repository checks](docs/factory.md#repository-checks)).
3. `publish` opens one pull request. `factory/agents/publish.md` says how to write it.
4. `merge-gate` runs without GitHub credentials. It rates the risk of the change against
   `.jidoka/merge-policy.md` on the default branch, or `factory/prompts/merge-policy.md` when
   the repository has none.
5. `merge` posts the merge-gate comment and hands the pull request to the control plane, so the
   runner does not wait on CI.

Every project starts in observe mode: the merge gate comments on every pull request, and a
person merges it. To let the control plane merge a project's pull requests, turn on
**Auto-merge** for the project on Settings → Projects. For a project that `config.yaml` lists,
you can set `auto_merge: true` under [`projects`](docs/configuration.md#control-plane-configyaml)
instead. The control plane then merges a pull request once the merge gate rated it `low` risk
and all checks pass. Go code applies that rule, not an agent. Branch protection still decides
what can merge. A pull request rated `medium` or
`high` stays open in **Review** for a person. An auto-merging pull request that waits on checks
shows `Waiting for CI`.

When CI fails or another merge causes a conflict, **PR Steward** starts a fix run on the same
branch. It stops when a person pushed to the branch. It tries as often as the pipeline's
`retry.checks_failed` says (or `github.steward_retries` times, `2` by default).

Reviewers can send a job back to work from its pull request: request changes, comment on the diff,
or write `/jidoka fix`, `/jidoka stop` or `/jidoka retry`
([how it works](docs/factory.md#review-comments-and-commands)).

Opt-in pipelines such as
[`cross-model-review.yaml`](examples/pipelines/cross-model-review.yaml) add `review` and
`revise` steps on a second model family.

See [Merge gate and policy](docs/factory.md#merge-gate-and-policy),
[Merge policies](docs/merge-policies.md), [Retries](docs/factory.md#retries), and
[Security](SECURITY.md).

### Before you change the factory

To check a change to a prompt, a model or a pipeline, replay past jobs with it before you
reload:

```sh
jidoka eval start
jidoka eval report --wait <eval>
```

`eval start` replays the 20 newest finished jobs of the pipelines your change touches, or the
jobs you name. The report puts the outcome, tokens, cost, and diff of each eval job beside those
of the job it replays. Then it gives each side's totals: jobs that succeeded, jobs the merge gate
would allow, median run time and spend per job. `--trials` replays each job more than once.
`jidoka eval compare` sets evals side by side, trial by trial. It says which eval is better only
when the gap is wider than the noise between trials. When both evals ran the tests that each
replayed job's merged pull request added, with `jidoka holdout`, it judges by those tests.
Otherwise it judges by the merge gate. An eval job never merges and notifies no one. Once it
ends, Jidoka closes its pull request and deletes its branch, and the change stays on its job page.
See [Trying a factory change on past jobs](docs/configuration.md#trying-a-factory-change-on-past-jobs).

## How it fits together

One control plane holds jobs, runs, and pipelines in SQLite or PostgreSQL. It never runs a
step. Each job is a [DBOS](docs/adr/0013-durable-execution-with-dbos.md) workflow, and every
change to a job appends an event to that job's log. Runners on Macs, VMs, Docker or Kubernetes
each hold one stream open to the control plane and take runs from it
([runner protocol](docs/runner-protocol.md)). On PostgreSQL, the API, the job workflows, and the
live updates can run as separate processes from one binary with `jidoka start --role`. See
[Architecture](ARCHITECTURE.md).

## Working on Jidoka

```sh
just test-unit   # seconds
just check       # most of what CI runs
```

The Go tests run whole jobs end to end with fake `claude` and `gh` commands and a local Git
remote. See [Development](docs/development.md).

Jidoka does not accept outside contributions yet. Bug reports are welcome. Report a vulnerability
through [SECURITY.md](SECURITY.md), not a public issue.

## Go deeper

| Guide | What it covers |
| --- | --- |
| [Documentation](docs/README.md) | Every guide |
| [Factory files](docs/factory.md) | Pipelines, agents, gates, triggers, retries, the merge gate, PR Steward, and automations |
| [Pipeline recipes](docs/pipelines.md) | Pipelines to copy for cross-model review, approval gates, deploys, inputs, and observe mode |
| [Runners](docs/runners.md) | Local runners (with the sandbox on macOS and Linux), Docker (with optional gVisor) and Kubernetes |
| [Configuration](docs/configuration.md) | Every setting, plus evals, traces, and event export |
| [Run API](docs/run-api.md) | Starting and following jobs from any system |
| [Credentials](docs/credentials.md) | Which credential to use, and why |
| [Docker](docs/docker.md) | Running the control plane and a runner in one container with one `docker run` |
| [VM deployment](docs/vm-deployment.md) | Running and upgrading on a Linux VM |
| [Runner protocol](docs/runner-protocol.md) | Writing your own runner with the Go SDK and the conformance suite |
| [Skills](skills/README.md) | The router skill, playbooks and principles. Every factory ships them |

Jidoka uses the [MIT License](LICENSE).
