# Configuration

There are three places to configure Jidoka: [factory files](factory.md), the control
plane's `config.yaml` and each runner's `runner.yaml`. All of them are YAML. An unknown key
stops startup and names the key and its line.

Jidoka reads `config.yaml` or `runner.yaml` from the current directory, or the file
`--config` names. Keep that directory in git with the factory, and start Jidoka from it.
`jidoka init [directory]` writes commented copies there. Its `--listen` and `--public-url`
set `listen` and `public_url` in a `config.yaml` it creates, and leave one that exists alone.

Relative paths in either file are read from the file's own directory. By default
everything Jidoka writes goes under `.jidoka/` beside the config: the database, the
runner token and run workspaces. `init` adds `.jidoka/` to `.gitignore`. Point
`database` or `data_directory` elsewhere, such as `/var/lib/jidoka`, to keep state off
the checkout. Secrets never go in these files: tokens come from the environment or a token
file.

```text
my-jidoka/          a git repository
  config.yaml          the control plane
  runner.yaml          a runner
  factory/pipelines/   pipelines (supports extends, inputs, gates, triggers, and harness/model overrides)
  factory/agents/      agents
  factory/prompts/     prompts
  factory/scripts/     scripts
  .jidoka/          state, ignored by git
```

Pipelines in `factory/pipelines/` can inherit
from another pipeline with `extends: <pipeline>` and override `harness` and `model` at the pipeline
or step level without duplicating agents or scripts. See
[Extending pipelines and overriding harness, model, effort or advisor](factory.md#extending-pipelines-and-overriding-harness-model-effort-or-advisor).

## Control plane: config.yaml

The control plane reads its GitHub token from `GH_TOKEN`, unless `github.app` is set. Then
it makes short-lived tokens from the [GitHub App](github-app.md) for its own calls and for
each run, and needs no `GH_TOKEN`.

```yaml
server:
  listen: 127.0.0.1:7331
  # public_url: https://jidoka.example.com
  database: .jidoka/jobs.db
  factory: factory
  default_pipeline: default
  run_timeout: 60m
  # queue_timeout: 4h
  # retention_days: 30
  # output_retention_days: 7
  # checkpoint_retention_days: 7
  # tls_cert: /etc/jidoka/tls.crt
  # tls_key: /etc/jidoka/tls.key

github:
  handle: jidoka-bot
  repositories: [owner/name]
  steward_retries: 2
  # review_bots: ["coderabbitai[bot]"]

# github_issues:
#   label: jidoka
#   # repositories: [owner/name]
#   # pipeline: default
#   # in_progress_label: in-progress
#   # poll_seconds: 60
#   # max_jobs_per_hour: 10
#   # allowed_apps: [41898282]   # apps whose labels start jobs

# forges:
#   - host: git.example.com
#     kind: forgejo
#     handle: jidoka
#     repositories: [team/app]
#     token_env: FORGEJO_TOKEN
#     # issues: {}

# projects:
#   owner/name:
#     auto_merge: true
#     max_running_jobs: 2
#     daily_budget: { usd: 50 }
#     home: owner/home

# notify:
#   webhook: https://hooks.slack.com/services/...

# telemetry:
#   otlp_endpoint: http://localhost:4318
#   metrics_listen: 127.0.0.1:9464
```

| Key | Meaning |
| --- | --- |
| `listen` | Address for the UI, API and runners. Defaults to `127.0.0.1:7331`. On loopback, requests whose Host is not `localhost`, `127.0.0.1` or `[::1]` get 421, blocking DNS rebinding. Anywhere else, it needs `public_url`, or `auth.allow_token_only_public`, or the control plane refuses to start. Overridden by `JIDOKA_LISTEN` |
| `public_url` | Base URL of the web app, such as `https://jidoka.example.com`. Used for GitHub OAuth callbacks, invite links, and job links in webhook posts (`<public_url>/#/jobs/<id>`). Any address but loopback must be `https://`, and then needs GitHub sign-in or `auth.allow_token_only_public`, or the control plane refuses to start. Overridden by `JIDOKA_PUBLIC_URL`. See [Reach Jidoka from another device](remote-access.md) and [Security](../SECURITY.md#trust-model) |
| `trusted_proxies` | Addresses and CIDRs the proxies in front of the control plane connect from. The sign-in limit and the audit log count a request by the address that sent it, unless that address is one of these. Then they read `X-Forwarded-For` from the right, pass over each entry that is one of these, and count the request as the first entry that is not. Anything that connects from a trusted address can name any address, so list none that code you do not trust connects from, such as agent steps in the same container or on the same machine ([Trust only your proxy](remote-access.md#trust-only-your-proxy)). The control plane warns at start about an entry that holds an address of its own machine, loopback included, and about a range wider than one address. Empty by default, which believes no one's header. A public range wider than /16 for IPv4 or /32 for IPv6 is refused, and an IPv4 range written as IPv6, or by NAT64 in `64:ff9b::/96` or `64:ff9b:1::/48`, is read as IPv4. Overridden by `JIDOKA_TRUSTED_PROXIES`, a comma-separated list |
| `database` | SQLite file path (default `.jidoka/jobs.db`) or a PostgreSQL URL (`postgres://` or `postgresql://`). A PostgreSQL host on the network needs `sslmode=verify-full` or `verify-ca`; a Unix socket or loopback address does not. Overridden by the `DATABASE_URL` environment variable. Each job runs as a [DBOS Transact](adr/0013-durable-execution-with-dbos.md) workflow, and DBOS keeps its tables here too: in the SQLite file, or in the `dbos` schema on PostgreSQL. Back this up |
| `factory` | The factory directory |
| `default_pipeline` | The pipeline a job uses when it names none. Cannot declare required [pipeline inputs](factory.md#pipeline-inputs) (inputs with no `default:`) |
| `run_timeout` | The deadline for one run, when its pipeline sets none |
| `queue_timeout` | How long one run may wait for a runner before its job fails, when its pipeline sets no `queue_timeout`. No limit by default. See [Pipelines](factory.md#pipelines) |
| `retention_days` | Days a finished run keeps its activity events, saved patch and progress, and a job event its snapshot of the job (`1` to `3650`, default `30`). Then the run's activity, patch and progress are deleted, and every event but the job's newest loses its snapshot. Jobs, runs, steps and what each event records are kept. Applied hourly on the control plane leader; a job that is `working`, `waiting` or `pr_ready`, or has a queued or running run, keeps everything. See [ADR 0012](adr/0012-retention-by-kind-of-data.md) |
| `output_retention_days` | Days a finished run keeps all of its output (`1` to `3650`, default `7`). Then each step keeps only its last 16 KiB, after a line that says how much was dropped, and the job page shows that. Has no effect unless it is shorter than `retention_days`, which deletes the output with the rest of the run's activity |
| `checkpoint_retention_days` | Days to keep workspace checkpoints for terminal/non-waiting jobs (`1` to `3650`, default `7`). Superseded checkpoints are also cleaned up immediately when a job finishes, cancels, or a newer run succeeds; active `waiting` gates and resumable active jobs are never pruned |
| `tls_cert`, `tls_key` | Serve HTTPS, and mark the sign-in cookie Secure |
| `auth.github.enabled` | Turn on GitHub OAuth sign-in for people. Needs `GITHUB_OAUTH_CLIENT_ID` and `GITHUB_OAUTH_CLIENT_SECRET` in the environment. Overridden by `JIDOKA_GITHUB_SIGNIN` (`true` or `false`) |
| `auth.disable_token_signin` | Turn off token sign-in at `IdentityService/SignIn`. Browser sessions a token signed in stop working once the control plane restarts with it on. Defaults to `true` when `auth.github.enabled` is `true`, and `false` otherwise |
| `auth.allow_token_only_public` | Allow token-only sign-in when `public_url` is not loopback, or when `listen` is not loopback and `public_url` is not set, such as on a private network only your devices join. Defaults to `false`. Overridden by `JIDOKA_ALLOW_TOKEN_ONLY_PUBLIC` (`true` or `false`) |
| `auth.bootstrap_admin` | First admin account, by GitHub user ID: `github-id:<id>`. `gh api users/<login> --jq .id` prints the ID. Overridden by `JIDOKA_BOOTSTRAP_ADMIN`. Inert after the first admin signs in |
| `auth.proxy.header` | The header in which the proxy in front names the person it signed in, such as `X-Forwarded-Email`. Signs in the member it names, on each request, but only on a request that carries `JIDOKA_PROXY_SECRET` in a `Jidoka-Proxy-Secret` header, and from an address in `server.trusted_proxies` when that lists any. The control plane refuses to start without the secret. Leave `server.trusted_proxies` empty for a proxy on Jidoka's own machine. Off when empty, the default. Overridden by `JIDOKA_PROXY_HEADER`. See [Sign people in at the proxy](remote-access.md#sign-people-in-at-the-proxy) |
| `auth.proxy.match` | What the header names a member by: `github-id`, their GitHub user ID, or `email`, the primary email of their GitHub account when they last signed in with GitHub. Required with `auth.proxy.header`, with no default. `github-id` is refused with a header that holds a login, such as `X-Forwarded-User`, since a person can rename their login to another member's user ID. Overridden by `JIDOKA_PROXY_MATCH` |
| `github.handle` | The bot's login. Use a dedicated account. With a GitHub App, runs commit as the app's bot account instead |
| `github.repositories` | Repositories Jidoka works on. You can also add them on Settings → Projects, with no restart. File-backed automations name repositories listed here; UI-managed automations and `linear.projects` / `linear.teams` can also use repositories added on Settings → Projects |
| `github.steward_retries` | The default for a pipeline's `retry.checks_failed.retries`: how many automatic **PR Steward** retries a job gets when its open pull request fails CI or hits a merge conflict (`DIRTY` or a conflicting branch update). Defaults to `2`; `0` disables PR Steward for pipelines that do not set their own; max `5`. Never runs if a person pushed commits after the review. See [Retries](factory.md#retries) |
| `github.review_bots` | Logins of the review bots whose findings on a job's pull request start a fix run, as GitHub shows them, such as `coderabbitai[bot]`. None by default. Each login is written out, with no wildcard, and Jidoka's own account is refused. `retry.review_requested` limits the runs they start. See [Review comments and commands](factory.md#review-comments-and-commands) |
| `github.app.id` | The [GitHub App](github-app.md)'s App ID. Gives each run a short-lived token |
| `github.app.private_key_file` | The app's private key file. Keep it out of git |
| `github_issues.*` | Start jobs from labelled GitHub issues. Off unless the section is set. See [GitHub Issues](github-issues.md#2-add-the-github_issues-section) for every key |
| `forges` | Code hosts besides GitHub, such as a Forgejo server: `host`, `kind: forgejo`, `handle`, `repositories`, optional `review_bots` and `api_url`, and `token_env`, the environment variable holding the bot's token. An optional `issues` block starts jobs from labelled issues, with keys like those of `github_issues`. See [Forgejo](forgejo.md) |
| `projects` | Settings of the repositories listed above, by name. `auto_merge` is off (`false`) unless set, which is **observe mode**: `merge-gate` comments its verdict and a person merges every pull request of the project. Set `true` to let the control plane merge the project's low-risk pull requests once checks pass, `review` accepted the change, and `merge-gate` approved them as `low` risk. Medium- and high-risk pull requests still stay open for a person. Steps see it as `JIDOKA_AUTO_MERGE`. `max_running_jobs` caps how many of a project's jobs run at once, so a burst of work for one project cannot take every runner slot. A job past the cap stays queued, and a runner takes it when one of the project's jobs stops; nothing is cancelled or refused. A job holds its place from when a runner takes its run until it stops working or waiting at a gate, so its retries, its resume after a gate and its merge gate run never wait for one. A job that waits more than an hour for a [usage limit](factory.md#usage-limits) to reset gives its place up, and takes one again when a runner takes its next run. The job page and its preview on Jobs say when a job waits for its project's cap. No value means no cap. `daily_budget` caps what the project's runs spend in a UTC day, in `tokens`, `usd` or both; a run that would start past it fails its job as over budget ([daily budgets](factory.md#daily-budgets)). No value means no daily budget. `home` names the project's [home repository](#home-repositories). A repository added on Settings → Projects takes all four there. Applies on reload |
| `linear.*` | Start jobs from Linear issues. Off unless `linear.projects` or `linear.teams` is set. See [Linear](linear.md) |
| `notify.webhook` | Optional HTTP or HTTPS URL (overridden by `NOTIFY_WEBHOOK_URL`) that gets one JSON `POST` when a job pauses at an approval gate (`waiting`), needs a person on a pull request, or fails. Sends a Slack-compatible `text` field, with `&`, `<` and `>` escaped so a title cannot mention a channel or make a link, plus `job_id`, `title`, `repo`, `state`, `created_by`, and `url` (when `server.public_url` is set). Gate alerts include the pipeline's static `gate.message` and job URL; `gate.details`, prompts, and agent output are never sent |
| `telemetry.otlp_endpoint` | Off when empty. The base URL of an OTLP/HTTP collector, such as `http://localhost:4318`, which turns each job into one [OpenTelemetry trace](#job-traces). Needs a restart |
| `telemetry.metrics_listen` | Off when empty. An address of its own, such as `127.0.0.1:9464`, on which every control-plane process serves its [metrics](#metrics) at `GET /metrics`. It must differ from `listen`. A scraper sends `JIDOKA_METRICS_TOKEN` as a bearer token when that is set. Needs a restart |

### Home repositories

A home repository holds the instructions, skills and docs that several projects share. Name it for
each project that uses it:

```yaml
github:
  repositories: [acme/home, acme/storefront, acme/payments-api]
projects:
  acme/storefront:
    home: acme/home
  acme/payments-api:
    home: acme/home
```

- The home repository is a project itself. One that `config.yaml` names must be listed in
  `github.repositories` or a forge's `repositories`, even when it was also added in the web app.
- A project has at most one, and a home repository has none itself.
- For a project added in the web app, an admin chooses it on Settings → Projects. It can be any
  other project that has none itself.
- A project cannot be removed in Settings while another names it.
- The control plane refuses to start, or to reload, when `config.yaml` breaks one of these rules,
  or no longer lists a repository that a project in Settings names.

Each run of a job in the project gets a clone of the home repository beside its own, at the tip of
the default branch when the run started. `jidoka checkout` makes it, and
[steps find it](factory.md#the-home-repository) at `$JIDOKA_HOME_REPO_DIR`. The job page shows the
commit each run read. Each agent is [told of it](factory.md#what-an-agent-is-told-of-the-home): to
read its `AGENTS.md` first, the paths of its docs, and its skills.

- **Jidoka's account must be able to read it.** Install the [GitHub App](github-app.md) on the home
  repository too. Without an app, the runner's `GH_TOKEN` has to reach it, and on
  [Forgejo](forgejo.md) the bot does. The home repository can be on another forge than the project.
- **So must whoever the job acts for.** Jidoka asks the forge when the job and each run start, as it
  does about [write access](../SECURITY.md#who-can-do-what) to the project. A job for someone who may
  not read it does not start, and the reason names the home repository.
- **A public project can leak a private home repository.** An agent may quote what it read in a pull
  request that everyone can see. The control plane logs a warning about each such pair when it
  starts, and `jidoka reload` prints it. Give a public project a home repository only if everything
  in it may become public. The same goes for the home's other projects: a
  [linked job](factory.md#the-other-linked-jobs-of-the-same-work) in a public project reads them, so
  there is a warning about each private one too.
- **Readers of a project can see what its runs quote from the home repository** on the job page, even
  when they may not read the home repository itself.

A job in the home repository itself can read the projects that name it, and cannot push to them.
`jidoka checkout --read` clones the ones a pipeline asks for, and a project that whoever the job acts
for may not read is left out. See
[The projects of a home repository](factory.md#the-projects-of-a-home-repository). Readers of the
home repository can see what such a job quotes from a project, even when they may not read the
project itself.

[ADR 0026](adr/0026-one-repository-per-job-and-a-home-repository.md) has the reasons.

### Reloading without a restart

A restart is no longer needed after editing `config.yaml` or the factory directory. Run
`jidoka reload` from the configuration directory (or pass `--config`) to ask the running
control plane to re-read `config.yaml` and the factory without interrupting queued or running
jobs:

```sh
jidoka reload
```

`jidoka reload` prints what changed. If anything in `config.yaml` or the factory is
invalid, the control plane rejects the reload, keeps what it had, and returns the error. Runs
already queued or running keep the factory and run settings they were queued with, even across
a control plane restart or on another replica; runs queued after the reload use the reloaded
configuration and factory. A job that is working but has no run yet when the reload lands counts as
queued after it, so it takes the reloaded factory. Forges are the exception: they are credentials,
so every run uses the live ones.

The web app shows the same. While the factory directory differs from the factory the control
plane runs, Pipelines, a changed pipeline's page, Agents, Automations and Evals say which files
changed, with **View diff**, and an admin gets **Run eval**, which starts an eval of the changes on
the server (see [Trying a factory change on past jobs](#trying-a-factory-change-on-past-jobs)), and
**Reload**, which applies `config.yaml` too, as `jidoka reload` does. A control plane that runs as processes of separate roles
([ADR 0016](adr/0016-control-plane-roles.md)) refuses a reload from either, because it would reach
only the process that answers: restart the processes to apply a change.

When the changed files would not load, or `config.yaml` would refuse them, the web app says why
instead, as `jidoka reload` and `jidoka factory check` would.

With no token, `jidoka reload` makes an operator token in the local database for its one call,
sends it only to a control plane on this machine (`localhost` or a loopback address), and
deletes it after. The token stops working after five minutes in any case, and the control plane
deletes expired tokens when it starts and every hour. To reload a remote control plane, pass
`--url` and `--token` (or set `JIDOKA_URL` and `JIDOKA_TOKEN`), or call
`jidoka.v1.PipelineService/Reload` with a full operator token.

These settings still need a control plane restart to take effect (when they differ during a
reload, `jidoka reload` names them and does not apply them):

- `server.listen`
- `server.public_url`
- `server.trusted_proxies`
- `server.database`
- `server.tls_cert`
- `server.tls_key`
- `auth.*`
- `notify.webhook`
- `telemetry.otlp_endpoint`
- `telemetry.metrics_listen`

Environment variables read by the control plane process (`DATABASE_URL`, `GH_TOKEN`,
`GITHUB_OAUTH_CLIENT_ID`, `GITHUB_OAUTH_CLIENT_SECRET`, `JIDOKA_BOOTSTRAP_ADMIN`,
`JIDOKA_PROXY_SECRET`, `JIDOKA_METRICS_TOKEN`, `NOTIFY_WEBHOOK_URL`, `LINEAR_CLIENT_ID`, `LINEAR_CLIENT_SECRET`,
`LINEAR_API_TOKEN`) also need a restart when changed.

### Trying a factory change on past jobs

Before you reload a change to a prompt, an agent's model or a pipeline, you can replay past jobs
with it and compare. Edit the factory directory, leave the control plane as it is, and run:

```sh
jidoka eval start
jidoka eval report --wait <eval>
```

`eval start` reads and checks the factory directory as it is on disk (or `--factory <dir>`).
With no job named, the control plane replays the 20 newest jobs (`--count`, 1 to 100) of the
pipelines the change touches that are done, have a pull request ready or failed. A pipeline is
touched when its definition changes, or an agent or a script one of its steps uses, and a change
under `prompts/`, `skills/` or `projects/` touches every pipeline with an agent step. A change
to automations alone touches none, so there is nothing to replay. You can also name the jobs:
`jidoka eval start j_3f9a2c1d7b6e4a00 j_8c1d0e2f4a5b6c7d`.

One replay of a job is one sample: the same agent on the same job can pass one day and fail the
next. `--trials 3` replays each job three times, and each replay is a **trial** of its own, numbered
from 1. Trials are 1 to 5, and the jobs times the trials is at most 100.

The control plane starts one **eval job** for each trial of each job: the same prompt, repository,
pipeline, inputs, overrides and `JIDOKA_MERGE_SHA`, but no `JIDOKA_PARENT_JOB_ID`, because an
eval job is not a linked job, with the candidate factory for every run, starting from the
commit the job started from (`JIDOKA_BASE_SHA`). It checks every job first and starts none when
one cannot be replayed: a job whose pipeline the candidate lacks, an eval job, or a job none of
whose runs got as far as a checkout. A candidate changes what runs, not where: its pipeline must
ask for at least the `isolation` and every `runs_on` label of the pipeline of the same name that
the control plane runs now, and a pipeline the control plane no longer has cannot be replayed.
Starting the same eval again starts no second eval job for
a trial it already has, so a rerun with more trials starts only the new ones. It prints the eval's
name, which is the hash of the candidate's snapshot.

An eval job's agent should not find the change the job it replays made, so its workspace holds no
history after the base commit. `jidoka checkout` ends the clone there: the default branch,
`origin/HEAD` and `$JIDOKA_BASE_BRANCH` point at the base commit, the eval job's own branch stays,
and no other branch, tag, reflog entry or object is left. An `agent:` step, such as `implement`,
runs without the forge token, so its agent cannot fetch later commits with git or read the
original's pull request with `gh`. The runs start without a
[warm workspace](runners.md#warm-workspaces), which is built at the default branch's tip. Steps
that push, open the pull request or merge keep the token. These ways to later history stay open:

- A repository anyone can read, such as a public one, needs no token. The agent can fetch it, or
  read the original's pull request, over whatever network its runner allows.
- An agent that a `run:` step starts keeps the token: the publish agent in `publish.sh`, which
  opens the pull request with it, and the review and revise agents in `review.sh` and `revise.sh`.
- Another process of the same OS user may hold the token in its environment, or the placeholder
  that a local or Docker runner's proxy turns into it. A step can read that where the system
  allows it, as Linux does through `/proc/<pid>/environ`: the process that runs a Docker,
  Kubernetes or E2B run's steps, or a step of another run on the same runner.
- A local runner without the [sandbox](runners.md#sandboxing-local-runs) lets a step read the
  user's own home, with its `gh` login and SSH keys, and `login.copy` can copy them into a
  sandboxed run's home.

`eval report` prints one row per eval job, each figure as the original's, an arrow, and the eval
job's, then each side's totals. `--wait` waits until no eval job is queued or running. Once the
control plane has answered, a look it does not answer within 30s or that cannot reach it says so
on stderr and asks again 10s later, so a wait of hours outlasts a restart:

```text
Eval 9c1e0d…: 3 eval jobs, 3 ended

JOB                  TRIAL   EVAL JOB             OUTCOME             TOKENS            COST            DIFF                                     HELD-OUT TESTS
j_3f9a2c1d7b6e4a00   1       j_51d2a8e09c3b7f41   done → pr_ready     48210 → 31877     $1.92 → $1.10   +88 -12 in 3 files → +61 -4 in 2 files   passed
j_3f9a2c1d7b6e4a00   2       j_c2e9a4f07b1d3e58   done → failed       48210 → 40112     $1.92 → $1.71   +88 -12 in 3 files → +12 -0 in 1 file    -
j_8c1d0e2f4a5b6c7d   1       j_a07e44b1d9026c3e   failed → pr_ready   102400 → 88310    $4.10 → $3.52   +0 -0 in 0 files → +140 -9 in 5 files    -

Live factory (2 jobs) → candidate (3 eval jobs that ended):
  Succeeded               1/2 → 2/3
  Merge gate allows       0/2 → 1/3
  Median run time         14m10s → 11m2s
  Spend per job           $3.01 → $2.11
  Held-out tests passed   - → 1/2
```

The totals count only the eval jobs that have ended: the candidate's side counts each of them,
and the live side each job they replay once, whatever its number of trials. So each count is a
fraction of its own side's jobs. A job succeeded when it is done or has a pull request ready, and the merge gate allows it when it
approved it with low risk. Tokens, cost, run time and the merge gate count only a job's first
turn, until it was first no longer working or waiting: an eval job never gets PR Steward or a
reply, so a later run of the job it replays is left out. A job that ran before Jidoka measured
changes shows `-` for its diff, and cannot be replayed, because Jidoka does not know the commit
it started from.

To weigh two or more candidates against each other, start an eval of each over the same jobs
with the same `--trials`, then compare them:

```sh
jidoka eval compare --wait router=<eval> baseline=<eval>
```

It prints one column for each eval, over the jobs every one of them replayed, and a verdict for
each pair:

```text
Over the 5 jobs every eval replayed:

                                   router         baseline
Eval                               9c1e0d4a7b2e   77ab0125e9c3
Eval jobs ended                    15/15          15/15
Merge gate allows, per trial       4/5 3/5 4/5    1/5 2/5 1/5
Succeeded, per trial               5/5 4/5 5/5    3/5 4/5 3/5
Held-out tests passed, per trial   3/4 4/4 3/4    1/4 2/4 1/4
Spend per job                      $2.10          $1.20
Cost per allowed job               $2.86          $4.50
Median run time                    12m30s         9m0s

router vs baseline: router is better on held-out tests. Held-out tests pass a trial 75%–100% against 25%–50%; merge gate allows a trial 60%–80% against 20%–40%; cost per allowed job $2.86 against $4.50.
```

`LABEL=` names a column and is optional. Each trial is shown apart, so the noise between trials
shows. Spend per job is the mean cost of the eval jobs that ended, and cost per allowed job what
they cost in all for each one the merge gate would allow. The verdict follows one rule, fixed in
code: an eval is better only when its lowest per-trial rate is above the other's highest.
Anything closer is a tie, because one eval's trials spread that far by chance. The rate is the
share of eval jobs that passed their [held-out tests](#held-out-tests) when both evals ran
held-out tests for the same jobs, and otherwise the share the merge gate would allow, and the
verdict says which it judged by. The merge gate rates how far a change reaches and how easily it
is undone, not whether its code is right, so held-out tests are the better measure where there are
some. The cost per allowed job is printed beside it whatever the verdict.

### Held-out tests

An eval can run the tests each replayed job's merged pull request added, its **held-out tests**,
on the work of each of its eval jobs. Add a last step to the candidate's pipeline, so it runs in
the merge gate run, after the merge step:

```yaml
  - name: holdout
    run: jidoka holdout -- go test ./...
```

Outside an eval job, `jidoka holdout` does nothing. In an eval job's merge gate run it fetches
`refs/pull/<n>/head` of the replayed job's merged pull request with the step's own token, which
GitHub and Forgejo keep after the branch is deleted. Only that run learns the number
(`JIDOKA_REPLAY_PR`), so the agent an eval tries cannot look the change up. It takes the test
files that the pull request's own commits changed since the commit the job started from: the
commits on its first-parent line, without merges, so tests its base branch brought in stay out.

| Language | Held out |
| --- | --- |
| Go | `*_test.go`, and any file under `testdata/` |
| Python | `test_*.py` and `*_test.py` |
| JavaScript, TypeScript and others | `*.test.*` and `*.spec.*`, and a JavaScript or TypeScript file under `__tests__/` |

A Rust file holds its tests beside the code they test, so it is never held out. `jidoka holdout`
copies each held-out file the pull request has over the eval job's work, removes each one it
deleted, and runs the command from the repository's root, without the step's forge token, with
the files, one to a line, in `$JIDOKA_HOLDOUT_FILES`. It writes `holdout.json` in `$JIDOKA_DIR`:
the pull request, the files, the command, its exit code, whether it passed and the last 16 KiB
of its output, with secrets masked. A replayed job whose pull request did not merge, or changed
no test file, has no held-out tests, and nothing runs. The command stops after `--timeout`, 10
minutes by default, and counts as failed. The step exits 0 whatever the tests do, so it never
changes how the eval job ends, and fails only when it cannot fetch the pull request or write
`holdout.json`.

The report shows each eval job's held-out tests, `passed`, `failed` or `-`, and the candidate's
total. A job has held-out tests when any of its eval jobs ran them. Then every one of its eval
jobs that ended counts, and one that never got to run them, such as one that failed before its
merge gate run, did not pass them, so a candidate that does less work never looks better for it.

Held-out tests can leak. The eval job's clone holds the default branch as it is now, which may
already contain the replayed job's fix, and an agent that reads the history can find it. Jidoka
does not close that yet.

### Measuring the router

Whether the `core` router skill earns its place is a question for this kind of comparison. One
command in the Jidoka repository builds the variants, starts an eval of each over the same jobs
and compares them:

```sh
python3 scripts/measure_router.py --factory /srv/jidoka/factory --trials 3 \
  j_3f9a2c1d7b6e4a00 j_8c1d0e2f4a5b6c7d j_51d2a8e09c3b7f41
```

It builds three variants of the factory in a temporary directory:

| Variant | What it is |
| --- | --- |
| `router` | The factory as it is. |
| `implement` | `agents/implement.md` with the prompt from before the router ([`scripts/implement-without-router.md`](../scripts/implement-without-router.md)) under the factory's own front matter. The skills stay. |
| `baseline` | That prompt, and no `skills/` folder at all. |

It starts an eval of each with `jidoka eval start --trials`, then runs `jidoka eval compare --wait`
on the three. `--prune` adds one variant for each file in `skills/core/references/principles`,
without the file and without each table row or sentence that links to it, and compares each with
the router. A principle whose variant ties with the router is one the results do not need.

`--holdout-command 'go test ./...'` has every variant run the [held-out tests](#held-out-tests)
with that command: it ends the steps of each pipeline with a merge gate run of its own with
`jidoka holdout -- go test ./...`, so the command is part of every variant alike, and a pipeline
that extends one inherits the step. The comparison then judges the variants by the held-out tests
wherever they ran them for the same jobs.

Name the jobs. With no job named, each variant would pick the jobs its own changes touch, and
the evals would not replay the same work. Run it where `jidoka eval start` reaches your control
plane, with `$JIDOKA_URL` and `$JIDOKA_TOKEN` or from the directory that holds `config.yaml`, and
with the factory directory on disk. `--jidoka` names the binary when it is not on `PATH`.

The variants come out the same every time, so the same factory makes the same evals. Running the
command again starts only the trials that are missing, then waits and compares again. That makes
it safe to rerun after an interruption, or with more `--trials`.

`--dry-run` builds every variant and checks that each loads with `jidoka eval start --dry-run`,
which makes the check `eval start` makes and reaches no control plane:

```text
$ python3 scripts/measure_router.py --factory examples/factory --skills skills --dry-run j_3f9a2c1d7b6e4a00
router      the factory as it is, with the skills in skills
implement   agents/implement.md without the router
baseline    agents/implement.md without the router, and no skills/

$ jidoka eval start --dry-run --factory $VARIANTS/router
The candidate factory in $VARIANTS/router loads: 3 pipelines, 7 agents and 18 files in skills/. Started nothing.
...
Dry run: 3 variants load. Without --dry-run, each replays 1 job in 1 trial.
```

**On a pull request that changes `skills/`**, check out the pull request in the Jidoka repository
and pass its skills with `--skills skills`. The `router` and `implement` variants then carry the
pull request's skills in place of the factory's own, and the comparison says whether the router
with them still beats the variants without it. Use the same jobs and `--trials` as the last run:
`baseline`, which has no skills, makes the same eval as before and starts nothing new, so only the
variants the pull request changed run again:

```sh
gh pr checkout <number>
python3 scripts/measure_router.py --factory /srv/jidoka/factory --skills skills --trials 3 \
  j_3f9a2c1d7b6e4a00 j_8c1d0e2f4a5b6c7d j_51d2a8e09c3b7f41
```

The comparison has limits. A pipeline with a review step that reads the core skill in review
mode, as `agents/review.md` does, loses it in `baseline` too, so a difference there can come from
the review as well as from `implement`. The merge gate reads no skill. An eval job's pull request
leaves the route out, but a review step in the same run can still read `route.json` in the
control directory. One set of jobs measured again and again tunes the router to those jobs: keep
some jobs back for the decision to make the router the default.

An eval job is a normal job with source `eval` that reaches nothing outside Jidoka: Jidoka never
merges its pull request, whatever its project's `auto_merge` says, and every step sees
`JIDOKA_AUTO_MERGE=false`; PR Steward never runs it again; it starts no linked job, sends no
`notify.webhook` post and tells no tracker. It does push its branch, and its pipeline may open a
pull request. `jidoka pr open` leaves the route and the screenshots out of that pull request, so a
review or merge gate that reads it cannot tell which factory made the change. Once the eval job ends, Jidoka comments on that pull request to say why, closes it
and deletes its branch. An eval leaves nothing open, and the change stays on the eval job's page.
If a person closed the pull request first, Jidoka still deletes its branch. A step that calls
`gh pr merge` itself is not stopped by any of this, so branch protection stays what limits a step.
Starting an eval needs a full operator token (`jidoka.v1.EvalService/StartEval`), because the
candidate's scripts run on your runners as a reload would let them; reading a report needs a read
token. Pass `--url` and `--token` to reach a remote control plane, as with `jidoka reload`.

`eval start` sends the candidate's files. A caller of the API can instead set
`candidate_on_disk`, and the control plane reads its own factory directory, with the changes it
has not reloaded. It refuses when the directory has not changed since it loaded it, and on a
control plane that runs as [separate processes](adr/0016-control-plane-roles.md), which apply
factory changes only when they restart. `ListEvals` lists the newest 20 evals with their totals.
The web app does both: **Run eval** above the Factory pages starts an eval of the factory directory,
and **Evals** shows the one that runs, each job beside its replay, and the evals before it.

### Merge gate, observe mode and per-repository policy

The `default` pipeline runs a read-only `merge-gate` step after `publish` and before `merge` to
triage each pull request's blast radius before handing it to the control plane:

- **Observe mode (`auto_merge` off, where every project starts):** The gate still evaluates every
  pull request and posts its judgment comment (`approve` or `human_review`, risk level, and
  reason) on it, while the control plane never merges it. Use observe mode to validate and tune
  your merge policy before you turn the project's auto-merge on.
- **Auto-merge (`auto_merge` on):** The control plane merges a pull request of the project only
  when CI checks pass, `review` accepted the change, and `merge-gate` approved it as `low` risk.
  Medium- and high-risk changes stay open for human review with the gate's judgment posted as a
  PR comment.
- **Where to set it:** An admin turns it on for a project added in the web app on Settings →
  Projects. For one `config.yaml` lists, set `auto_merge: true` under `projects` and run
  `jidoka reload`. Turning it off also stops a pull request that already waits for its checks.
- **Per-repository override:** By default, `merge-gate` applies
  `factory/prompts/merge-policy.md`. Commit `.jidoka/merge-policy.md` to a repository's
  default branch to override the policy for that repository. The gate reads it from
  `origin/HEAD` rather than the PR branch, so a pull request cannot weaken its own policy.

See [Merge gate and policy](factory.md#merge-gate-and-policy) for step details and
[Merge policies](merge-policies.md) for starter templates.

## Runner: runner.yaml

See [Runners](runners.md) for each type.

| Key | Meaning |
| --- | --- |
| `control_plane` | The control plane's address |
| `token_file` | A file holding this runner's token |
| `data_directory` | Workspaces and activity, removed after each run. Each local runner needs one of its own, and refuses to start on one another runner uses |
| `slots` | How many runs at once |
| `credentials` | Keys the runner keeps from its steps, each with a `name`, the `hosts` that may receive it and an optional `file`. Steps see a placeholder. Not for E2B runners. On Kubernetes each names a key of the Secret and has no `file`. See [Keep keys out of steps](credentials.md#keep-keys-out-of-steps) |
| `env` | Variables passed from the runner's environment to every step, which can read them. On Kubernetes each names a key of the Secret. See [Runners](runners.md#what-steps-can-use) |
| `acp` | The programs that speak the Agent Client Protocol this runner offers, such as `[opencode, gemini]`, each a plain name it finds on `PATH` or, for a Docker runner, in its image. Defaults to none. Rejected with `kubernetes`, `e2b` or `docker.harnesses`. See [Which jobs a runner takes](runners.md#which-jobs-a-runner-takes) |
| `login` | `true` lets steps use the logins on this machine. Local runners only. Without `sandbox.enabled`, steps get the real `HOME`, `USER` and `LOGNAME`. With it, steps keep a private home and the runner copies the Codex and Pi login files into it, and never copies anything back. See [Login mode](credentials.md#login-mode) |
| `login.copy` | A block form, `login: {copy: [.claude/skills]}`, that also copies these paths below the user's home into a sandboxed run's private home. Defaults to none. Contents only, never a symbolic link. An error without `sandbox.enabled` |
| `sandbox.enabled` | Run every step of a local runner in a sandbox: Seatbelt on macOS, bubblewrap on Linux. Defaults to `false`. macOS and Linux only. Rejected with `docker`, `kubernetes` or `e2b`. See [Sandboxing local runs](runners.md#sandboxing-local-runs) |
| `sandbox.read` | Extra paths sandboxed steps may read. Defaults to none. Accepts `~` and paths relative to `runner.yaml` |
| `sandbox.write` | Extra paths sandboxed steps may read and write. Defaults to none. Every run shares them |
| `step_users` | The OS users a local runner starts steps as, such as `[jidoka-step-1, jidoka-step-2]`. Each run that goes at the same time gets one of them, and its steps and the git the runner runs on its workspace run as that user. Needs at least as many users as `slots`, each with a UID of its own. The runner kills every process of a run's user before the run starts and after it ends. Defaults to none, which runs steps as the runner's own user. Linux only, and the runner must run as root. Rejected with `login`, `docker`, `kubernetes` or `e2b`. See [Running steps as another user](runners.md#running-steps-as-another-user) |
| `warm_workspaces` | `true` keeps each project's [warm workspace](runners.md#warm-workspaces) so the project's runs start from a copy of what its setup left: in `data_directory/warm/`, as an image for a Kubernetes runner, or as a snapshot on E2B. Defaults to `false`, for the storage it takes. A Kubernetes runner needs `kubernetes.warm_repository` with it |
| `docker.*` | Makes this a hardened Docker container runner (with optional `runtime: runsc` for gVisor). `docker.allowed_hosts` limits what steps reach through the runner's proxy. See [Network](runners.md#network) |
| `kubernetes.*` | Makes this a Kubernetes runner |
| `kubernetes.warm_repository` | The image repository for [warm workspaces](runners.md#warm-workspaces-on-kubernetes), such as `registry.example.com/jidoka-warm`, without a tag. Set it and `warm_workspaces: true` together |
| `kubernetes.volume_size` | The most each of a run's volumes holds, such as its workspace or its home: a number and `Gi` or `Mi`. Defaults to `2Gi`. Each container asks its node for twice this and 4 GiB of ephemeral storage |
| `e2b.*` | Makes this an E2B runner, which runs each run in its own E2B sandbox: `template` (required), `allowed_hosts`, and `api_url` and `sandbox_url` for another E2B. Needs `E2B_API_KEY` in the runner's environment, never in `env`. See [E2B runner](runners.md#e2b-runner) |

## Tokens, invites and users

```sh
jidoka token create <name>                # full operator token: web app, API and MCP
jidoka token create <name> --scope run    # scoped bot token: list, inspect, run, approve, deny and cancel jobs
jidoka token create <name> --scope read   # read-only bot token: list and inspect jobs
jidoka token create <name> --runner       # runner token: take runs and report on them
```

```sh
jidoka token list
jidoka token revoke <name>
```

When using GitHub OAuth sign-in, manage team invites and users with:

```sh
jidoka invite create --github <login> --role member   # admin, member, or viewer
jidoka invite list
jidoka invite revoke <id>

jidoka user list
jidoka user set-role <id-or-login> <role>
jidoka user disable <id-or-login>
jidoka user enable <id-or-login>
```

These commands open the database directly (SQLite or `DATABASE_URL`), so they work before the
server starts. Revoking a token or disabling a user ends their active sessions. A token belongs to
the person who was shown its secret: whoever made or last regenerated it in the web app, or the
owner of the token they did it with. Disabling that person revokes it, and so does changing
their role to one that could not hold it: a member or viewer keeps only operator tokens that can
do no more than their role. A token made with
`jidoka token create` belongs to no one.

An automation saved in the web app or the API acts for the person who saved it, or for the owner
of the token they saved it with, and **Automations** shows who that is. Its schedule starts jobs
only while that person can start jobs: disabling them or making them a viewer pauses it, and
enabling them or giving back a role that starts jobs resumes it. Anyone who can start jobs can
still run a paused automation by hand. An automation saved with a token that belongs to no one,
and one in `factory/automations/`, never pauses.

An invite for a GitHub login is for the account that has that login when the invite is made:
`jidoka invite create` and **Settings → Team** look up its numeric user ID on GitHub. Only that
account can accept it, and only through the invite's link, even if it later changes its login.

Each person's forge accounts are kept by the forge's numeric ID for them: their GitHub account
from signing in, which keeps its login up to date, and an account on each Forgejo in `forges`,
which an admin links in **Settings → Team** ([Forgejo](forgejo.md#6-link-your-teams-forgejo-accounts)).
A member or viewer sees only the jobs, insights and automations of repositories that account may read on
the forge, whatever their role ([SECURITY.md](../SECURITY.md#who-can-do-what)).

A full operator token can do everything except take runs. A scoped token (`read` or `run`)
cannot sign in to the web app or manage tokens and projects. A runner token can poll for runs
and report on its own runs, and gets 403 anywhere else. `init` makes the `local` runner a
runner token. A token made before tokens had roles shows as `any` in `jidoka token list`
and can do both; replace it with one of each.

## Rebuilding the job tables

The jobs table and the human touches that the Jobs list, the job page and the stats read come from
each job's event log, and Jidoka can rebuild them from it:

```sh
jidoka admin rebuild-projections
```

It writes each job whose row or touches differ from its log to match it, and prints how many jobs
it checked, changed and skipped. A job whose log was written before events carried the job is
skipped. It opens the database directly, like the commands above, and is safe to run while the
server runs. A second run changes nothing.

## Exporting a job's events

A job's event log can be written out for an audit, and read into another database:

```sh
jidoka admin export-events <job-id>... > events.jsonl
jidoka admin import-events events.jsonl   # or - for standard input, which is the default
```

`export-events` writes each job's whole log, oldest event first, one JSON object a line: the
event's `job_id`, `seq`, `type`, `version`, `actor`, `at` and `body`, and in `job` the job as
that event left it. A job with no events is an error, and then nothing is written.

`import-events` writes each job's log into a database that does not have the job, and builds the
job's row and touches from it as `rebuild-projections` does. The job's entries and runs are not in
the log, so the job page shows the job without them, and an import sends nothing. Every log is
checked before any is written: its `seq` runs from 1 with no gap, and its last event carries the
job. It prints how many jobs were new and how many already had the same log, so a second import
changes nothing. A job the database has with a different log is an error, and is left as it is.
An export holds the job in the format of the database it came from, so import it with the same
version of Jidoka.

## Job traces

Set `telemetry.otlp_endpoint` to the base URL of an OTLP/HTTP collector (Jaeger, Tempo, Honeycomb
or an OpenTelemetry Collector) and every job created from then on is one trace. Jidoka posts to
`<endpoint>/v1/traces`, or to the endpoint as written when its path already ends in `/v1/traces`.
A request that takes longer than 10 seconds fails and is retried. A collector's 4xx answer other than
408 and 429, such as a rejected API key, ends the row with the answer kept, and a redirect is not
followed. Traces are off by default, and **Settings → Integrations** in the web app says whether they
are on. A job created while they are off is never traced, and a job created while they are on keeps
its trace if you turn them off.

Send credentials, such as a Honeycomb API key, in the standard `OTEL_EXPORTER_OTLP_HEADERS`
variable of the control plane process (`x-honeycomb-team=...`), never in `config.yaml`.

```text
job                                   created → done, failed or cancelled
└── run                               one per run
    └── step <name>                   one per step that ran
        └── invoke_agent <agent>      one per agent the step ran
            └── execute_tool <tool>   one per tool call, up to 512 per agent
```

Spans are built after the fact from what Jidoka stored and sent through the outbox, so a collector
that is down delays spans and loses none, and a control plane restart does not cut a trace. A run's
spans are sent when it ends, and the job's span when the job reaches `done`, `failed` or
`cancelled`. A run that is cancelled while it runs is not sent. A failed export shows under **Not
delivered** on the job page and is retried with a growing delay. Each step's environment has the
step's span as `TRACEPARENT`, so a tool that traces itself joins the job's trace. While no
endpoint is set, a traced job's spans wait and are sent once one is.

Spans carry names, IDs, states, times, models and token and tool-call counts: `gen_ai.*` as the
OpenTelemetry GenAI conventions define them, and `jidoka.*` for the repository, pipeline, step
and states. A tool whose name is not made of letters, digits and `_ . : / -` (at most 128) is
reported as `other`. They never carry a prompt, a report, agent output, a tool's input or output, a gate's
message or details, an error's text, a pipeline input or a secret. A failed span says only its
state. [ADR 0011](adr/0011-job-traces-from-the-outbox.md) has the design.

## Metrics

Set `telemetry.metrics_listen` and each control-plane process serves its metrics in the
Prometheus text format at `GET /metrics` on that address, in every role. Prometheus, the
OpenTelemetry Collector's Prometheus receiver, Grafana Alloy and most other agents read it. The
listener serves nothing else, and `/metrics` on `server.listen` never serves metrics.

Set `JIDOKA_METRICS_TOKEN` in the control plane's environment, such as from `openssl rand -hex 32`,
and a scrape needs `Authorization: Bearer <token>`, or it gets 401. Without it anything that
reaches the address can read the metrics, and the control plane warns at start. Loopback is no
boundary: agent steps on a local runner, and in the Docker image, share the network with the
control plane.

```sh
curl -H "Authorization: Bearer $JIDOKA_METRICS_TOKEN" http://127.0.0.1:9464/metrics
```

Scrape every process on its own address, not through a load balancer: each process keeps its own
counters and histograms.

```yaml
scrape_configs:
  - job_name: jidoka
    authorization:
      credentials_file: /etc/prometheus/jidoka-metrics-token
    static_configs:
      - targets: ["127.0.0.1:9464"]
```

Each table lists a metric's type, its labels and what it means. A label never holds a job ID,
run ID, branch, host, user, error text or text a model wrote. Most values come from a list
Jidoka's code fixes. A pipeline's or a step's name comes from the factory files, and a harness, a
model or a repository from a runner's report or a job, so each process takes the first 100
pipelines, 200 step names, 20 harnesses, 50 models and 200 repositories it sees, and reports any
after those, or a name that is longer than 64 characters or holds a space, as `other`. Only a
counter carries `repository`: a histogram's buckets for each repository would be too many series.

**The queue and the runners.** The leader reports the gauges; the process that does the work
records the rest.

| Metric | Type | Labels | Meaning |
| --- | --- | --- | --- |
| `jidoka_runs_queued` | gauge | | Runs waiting for a runner. The leader reports it |
| `jidoka_runs_running` | gauge | | Runs a runner holds. The leader reports it |
| `jidoka_oldest_queued_run_age_seconds` | gauge | | How long the oldest queued run has waited, `0` when none waits. The leader reports it |
| `jidoka_runners_online` | gauge | `isolation`: `none`, `process`, `container`, `gvisor`, `microvm` | Runners that made contact in the last 90 seconds. The leader reports it |
| `jidoka_runner_slots` | gauge | | Runs the online runners can hold at once. The leader reports it |
| `jidoka_runner_slots_used` | gauge | | Runs the online runners hold. The leader reports it |
| `jidoka_run_claim_seconds` | histogram | | Seconds from a run's `queued_at` to a runner's claim of it, recorded by the process that commits the claim |
| `jidoka_runs_lost_total` | counter | | Runs ended as lost because their runner stopped renewing the lease, counted by the process that ends them |

**The work.** The process that commits a fact records it, once its transaction commits, so a
runner's second report of a run, which the store refuses, counts nothing. A crash between the
commit and the count loses that one observation: Insights and the database hold the exact figures,
and these are for charts and alerts.

| Metric | Type | Labels | Meaning |
| --- | --- | --- | --- |
| `jidoka_runs_ended_total` | counter | `pipeline`; `repository`; `outcome`: `succeeded`, `failed`, `timed_out`, `waiting` (at a gate), `cancelled`, `interrupted` (the runner was lost) | Runs a runner held that ended. A queued run that never started is not counted |
| `jidoka_run_duration_seconds` | histogram | `pipeline`; `outcome` | Seconds from a runner's claim of a run to the commit of its end |
| `jidoka_step_duration_seconds` | histogram | `pipeline`; `step`; `outcome`: `succeeded`, `failed`, `timed_out`, `cancelled`, `waiting`, or `other` | Seconds a step that ran took, as its runner reported when the run ended. A step that never ran is left out. `_count` with `outcome="failed"` counts failed steps |
| `jidoka_run_retries_total` | counter | `pipeline`; `reason`: `runner_lost`, `run_failed`, `usage_limit` | Times a job ran again, or waited to, by its pipeline's retry policy after a run ended |
| `jidoka_steward_runs_total` | counter | `pipeline`; `reason`: `failed_check`, `conflict`, `review` (a review bot asked for changes) | Times PR Steward sent a job to work on its pull request again |
| `jidoka_gate_wait_seconds` | histogram | `pipeline`; `outcome`: `approved`, `denied`, `timed_out`, `cancelled`, `other` | Seconds a job waited at a gate, observed when the wait ends |
| `jidoka_tokens_total` | counter | `harness`; `model`, `default` when the agent left it to its harness; `kind`: `input` (cached input included), `output` | Tokens the agents of the runs that ended used, as their runners reported |

**The API and the streams.** Each process reports its own.

| Metric | Type | Labels | Meaning |
| --- | --- | --- | --- |
| `jidoka_api_request_seconds` | histogram | `method`: a procedure, such as `jidoka.v1.JobService/ListJobs`; `code`: its Connect code, such as `ok`, `not_found` or `unauthenticated` | Seconds this process took to answer a unary call of the API or the runner protocol, a refused one included. `unknown` is a call Connect refused before its handler ran, such as one whose body does not parse. `jidoka.runner.v1.RunnerProtocol/Exchange` waits up to 25 seconds for a run, so leave it out of a latency alert |
| `jidoka_streams_open` | gauge | `kind`: `watch` (`WatchJobs`, `WatchJob`), `runner` | Streams this process holds open. A stream is counted, never timed |
| `jidoka_run_event_batch_seconds` | histogram | `outcome`: `stored`, `refused` | Seconds from this process taking a batch of a run's events from its runner's stream to having stored it |
| `jidoka_leader` | gauge | | `1` while this process holds the `control-plane` lease and runs the leader's work, `0` otherwise |

**The outbox.** The leader reports the gauges; the process that sends counts the attempts.

| Metric | Type | Labels | Meaning |
| --- | --- | --- | --- |
| `jidoka_outbox_undelivered` | gauge | `kind`: `trigger`, `message`, `webhook`, `tracker`, `trace` | Rows not yet delivered or dropped, those waiting to be retried included. The leader reports it |
| `jidoka_outbox_oldest_due_seconds` | gauge | `kind` | How long the row that has waited longest for a worker has been due, `0` when none is due. A row a worker holds, or one waiting for its retry, is not due. The leader reports it |
| `jidoka_outbox_attempts_total` | counter | `kind`; `outcome`: `delivered`, `failed` (tried again later), `dropped` (undeliverable) | Attempts to deliver a row |

**The services Jidoka calls.** Each process times the calls it makes. A new forge or tracker is
measured under the same names.

| Metric | Type | Labels | Meaning |
| --- | --- | --- | --- |
| `jidoka_forge_call_seconds` | histogram | `service`: the forge's kind, `github` or `forgejo`; `operation`: the call, such as `find_pr`, `merge` or `comment`; `outcome` | Seconds a call to a forge took |
| `jidoka_tracker_call_seconds` | histogram | `service`: the tracker, `linear`, `github` or `forgejo`; `operation`, such as `assignments` or `finish`; `outcome` | Seconds a call to an issue tracker took |
| `jidoka_collector_call_seconds` | histogram | `service`: `otlp`; `operation`: `export`; `outcome` | Seconds a post of spans to the OTLP collector took |

`outcome` is `ok`, `canceled`, `not_found`, `rate_limited`, `transient`, `permanent`,
`conflict`, or `error` for a failure the adapter did not classify. A rise in `rate_limited` is the
service asking Jidoka to slow down. Jidoka does not report how much of a rate limit is left: `gh`
prints no response headers unless asked for them, each GitHub App installation has a budget of its
own, and Forgejo sends no rate limit headers.

**The database and the process.** Each process reports its own.

| Metric | Type | Labels | Meaning |
| --- | --- | --- | --- |
| `jidoka_db_connections_open` | gauge | | Connections to the database this process has open |
| `jidoka_db_connections_in_use` | gauge | | Of them, the ones in use |
| `jidoka_db_connections_idle` | gauge | | Of them, the idle ones |
| `jidoka_db_connections_max` | gauge | | The most connections this process may open, `0` for no limit. It is `1` on SQLite |
| `jidoka_db_connection_waits_total` | counter | | Times this process waited for a free connection |
| `jidoka_db_connection_wait_seconds_total` | counter | | Seconds this process waited for a free connection, in all |
| `go_goroutines`, `go_threads`, `go_info`, `go_memstats_heap_alloc_bytes`, `go_memstats_next_gc_bytes`, `go_memstats_sys_bytes` | gauge | `go_info` has `version` | The Go runtime, under the names the Prometheus Go client gives them |
| `process_cpu_seconds_total` | counter | | CPU time this process has spent |
| `process_start_time_seconds`, `process_max_fds` | gauge | | When the process started, and how many files it may open |
| `process_resident_memory_bytes`, `process_open_fds` | gauge | | Resident memory and open files. Only Linux reports them |

The pool figures leave out the connections DBOS opens for the job workflows, which keep a pool
of their own.

When work is slow, these say whose fault it is: a high `jidoka_api_request_seconds` with
`jidoka_db_connection_waits_total` rising is the database, a high or failing
`jidoka_forge_call_seconds` or `jidoka_tracker_call_seconds` is the service, and a growing
`jidoka_outbox_oldest_due_seconds` with neither is the leader not keeping up.

Only the process that holds the leader lease reports the figures about the whole database, the
queue, the runners and the outbox's backlog, so replicas do not count the database twice. It reads
them every 15 seconds, so a scrape never touches the database, and it stops reporting them when it
loses the lease. Sum them across processes, or take `max`: only one process has them at a time.

`jidoka_run_claim_seconds` counts the time a run waits for a free slot. The claim latency
objective in [docs/slo.md](slo.md) ends when the runner's executor receives the run, and the load
harness always has a free slot, so in a busy deployment the metric is higher than the objective
measures. When runs wait for runners, `jidoka_oldest_queued_run_age_seconds` and
`jidoka_runner_slots_used` against `jidoka_runner_slots` say why.

[`deploy/monitoring`](../deploy/monitoring) has an example Grafana dashboard
(`grafana-dashboard.json`: the queue and the runners, the work, the control plane, and the services
it calls) and example Prometheus alert rules (`alerts.yaml`: a process down, no leader, the oldest
queued run too old, runs lost, the outbox not draining, and claim latency over its objective).
They are examples to adapt: nothing in Jidoka depends on Grafana or Prometheus. A test fails when
either names a metric Jidoka does not export.

On Kubernetes, the `deploy/kubernetes/control-plane-metrics` component opens the port and admits
pods labelled `jidoka.dev/metrics-scraper: "true"`, in a namespace labelled the same. Set
`metrics_listen: 0.0.0.0:9464` in `config.yaml` and create the `jidoka-metrics` Secret with a
`JIDOKA_METRICS_TOKEN` key. [ADR 0029](adr/0029-metrics-are-scraped-from-a-listener-of-their-own.md)
has the design.

## API

Every route needs `Authorization: Bearer <token>` or the sign-in cookie, except `GET /healthz`,
`IdentityService/GetAuthStatus`, `GET /auth/github/start`, `GET /auth/github/callback`,
`IdentityService/PrepareInvite`, `IdentityService/SignIn`, and static assets. The
[run API](run-api.md) lists the routes.
