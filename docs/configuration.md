# Configuration

There are three places to configure Jidoka: [factory files](factory.md), the control
plane's `config.yaml` and each runner's `runner.yaml`. All of them are YAML. An unknown key
stops startup and names the key and its line.

Jidoka reads `config.yaml` or `runner.yaml` from the current directory, or the file
`--config` names. Keep that directory in git with the factory, and start Jidoka from it.
`jidoka init [directory]` writes commented copies there. Its `--listen` and `--public-url`
set `listen` and `public_url` in a `config.yaml` it creates, and leave one that exists alone.

Jidoka reads relative paths in either file from the file's own directory. By default
everything Jidoka writes goes under `.jidoka/` beside the config: the database, the
runner token and run workspaces. `init` adds `.jidoka/` to `.gitignore`. To keep state off
the checkout, point `database` or `data_directory` elsewhere, such as `/var/lib/jidoka`.
Secrets never go in these files: tokens come from the environment or a token file.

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
from another pipeline with `extends: <pipeline>`. They can override `harness` and `model` at the
pipeline or step level without copying agents or scripts. See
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
| `listen` | Address for the UI, API and runners. Defaults to `127.0.0.1:7331`. On loopback, requests whose Host is not `localhost`, `127.0.0.1` or `[::1]` get 421, which blocks DNS rebinding. Anywhere else, it needs `public_url` or `auth.allow_token_only_public`, or the control plane refuses to start. `JIDOKA_LISTEN` overrides it |
| `public_url` | Base URL of the web app, such as `https://jidoka.example.com`. Jidoka uses it for GitHub OAuth callbacks, invite links, and job links in webhook posts (`<public_url>/#/jobs/<id>`). Any address but loopback must be `https://`. It then needs GitHub sign-in or `auth.allow_token_only_public`, or the control plane refuses to start. `JIDOKA_PUBLIC_URL` overrides it. See [Reach Jidoka from another device](remote-access.md) and [Security](../SECURITY.md#trust-model) |
| `trusted_proxies` | Addresses and CIDRs that the proxies in front of the control plane connect from. The sign-in limit and the audit log count a request by the address that sent it, unless that address is one of these. Then they read `X-Forwarded-For` from the right, and pass over each entry that is one of these. They count the request as the first entry that is not. Anything that connects from a trusted address can name any address. So list no address that untrusted code connects from, such as agent steps in the same container or on the same machine ([Trust only your proxy](remote-access.md#trust-only-your-proxy)). At start, the control plane warns about an entry that holds an address of its own machine, loopback included. It also warns about a range wider than one address. Empty by default, which believes no one's header. The control plane refuses a public range wider than /16 for IPv4 or /32 for IPv6. It reads an IPv4 range as IPv4 when it is written as IPv6, or by NAT64 in `64:ff9b::/96` or `64:ff9b:1::/48`. `JIDOKA_TRUSTED_PROXIES`, a comma-separated list, overrides it |
| `database` | SQLite file path (default `.jidoka/jobs.db`) or a PostgreSQL URL (`postgres://` or `postgresql://`). A PostgreSQL host on the network needs `sslmode=verify-full` or `verify-ca`. A Unix socket or loopback address does not. The `DATABASE_URL` environment variable overrides it. Each job runs as a [DBOS Transact](adr/0013-durable-execution-with-dbos.md) workflow, and DBOS keeps its tables here too: in the SQLite file, or in the `dbos` schema on PostgreSQL. Back this up |
| `factory` | The factory directory |
| `default_pipeline` | The pipeline a job uses when it names none. Cannot declare required [pipeline inputs](factory.md#pipeline-inputs) (inputs with no `default:`) |
| `run_timeout` | The deadline for one run, when its pipeline sets none |
| `queue_timeout` | How long one run can wait for a runner before its job fails, when its pipeline sets no `queue_timeout`. No limit by default. See [Pipelines](factory.md#pipelines) |
| `retention_days` | Days that a finished run keeps its activity events, saved patch and progress, and that a job event keeps its snapshot of the job (`1` to `3650`, default `30`). Then the control plane deletes the run's activity, patch and progress, and every event but the job's newest loses its snapshot. Jobs, runs, steps and what each event records stay. The control plane leader applies it every hour. A job that is `working`, `waiting` or `pr_ready`, or that has a queued or running run, keeps everything. See [ADR 0012](adr/0012-retention-by-kind-of-data.md) |
| `output_retention_days` | Days that a finished run keeps all of its output (`1` to `3650`, default `7`). Then each step keeps only its last 16 KiB, after a line that says how much was dropped, and the job page shows that. Has no effect unless it is shorter than `retention_days`, which deletes the output with the rest of the run's activity |
| `checkpoint_retention_days` | Days to keep workspace checkpoints for terminal/non-waiting jobs (`1` to `3650`, default `7`). The control plane also removes superseded checkpoints at once when a job finishes or cancels, or when a newer run succeeds. It never prunes active `waiting` gates or resumable active jobs |
| `tls_cert`, `tls_key` | Serve HTTPS, and mark the sign-in cookie Secure |
| `auth.github.enabled` | Turn on GitHub OAuth sign-in for people. Needs `GITHUB_OAUTH_CLIENT_ID` and `GITHUB_OAUTH_CLIENT_SECRET` in the environment. `JIDOKA_GITHUB_SIGNIN` (`true` or `false`) overrides it |
| `auth.disable_token_signin` | Turn off token sign-in at `IdentityService/SignIn`. Browser sessions that a token signed in stop working once the control plane restarts with it on. Defaults to `true` when `auth.github.enabled` is `true`, and `false` otherwise |
| `auth.allow_token_only_public` | Allow token-only sign-in in two cases: when `public_url` is not loopback, or when `listen` is not loopback and `public_url` is not set. An example is a private network that only your devices join. Defaults to `false`. `JIDOKA_ALLOW_TOKEN_ONLY_PUBLIC` (`true` or `false`) overrides it |
| `auth.bootstrap_admin` | First admin account, by GitHub user ID: `github-id:<id>`. `gh api users/<login> --jq .id` prints the ID. `JIDOKA_BOOTSTRAP_ADMIN` overrides it. Inert after the first admin signs in |
| `auth.proxy.header` | The header in which the proxy in front names the person it signed in, such as `X-Forwarded-Email`. The control plane signs in the member that it names, on each request. It does this only on a request that carries `JIDOKA_PROXY_SECRET` in a `Jidoka-Proxy-Secret` header. When `server.trusted_proxies` lists any address, the request must also come from one of them. The control plane refuses to start without the secret. For a proxy on Jidoka's own machine, leave `server.trusted_proxies` empty. Off when empty, the default. `JIDOKA_PROXY_HEADER` overrides it. See [Sign people in at the proxy](remote-access.md#sign-people-in-at-the-proxy) |
| `auth.proxy.match` | What the header names a member by: `github-id`, their GitHub user ID, or `email`, the primary email of their GitHub account when they last signed in with GitHub. Required with `auth.proxy.header`, with no default. The control plane refuses `github-id` with a header that holds a login, such as `X-Forwarded-User`. The reason: a person can rename their login to another member's user ID. `JIDOKA_PROXY_MATCH` overrides it |
| `github.handle` | The bot's login. Use a dedicated account. With a GitHub App, runs commit as the app's bot account instead |
| `github.repositories` | Repositories that Jidoka works on. You can also add them on Settings → Projects, with no restart. File-backed automations name repositories listed here. UI-managed automations and `linear.projects` / `linear.teams` can also use repositories added on Settings → Projects |
| `github.steward_retries` | The default for a pipeline's `retry.checks_failed.retries`. It is how many automatic PR Steward retries a job gets when its open pull request fails CI or hits a merge conflict (`DIRTY` or a conflicting branch update). Defaults to `2`. `0` turns off PR Steward for pipelines that do not set their own. The most is `5`. PR Steward never runs if a person pushed commits after the review. See [Retries](factory.md#retries) |
| `github.review_bots` | Logins of the review bots whose findings on a job's pull request start a fix run, as GitHub shows them, such as `coderabbitai[bot]`. None by default. Write out each login, with no wildcard. The control plane refuses Jidoka's own account. `retry.review_requested` limits the runs they start. See [Review comments and commands](factory.md#review-comments-and-commands) |
| `github.app.id` | The [GitHub App](github-app.md)'s App ID. Gives each run a short-lived token |
| `github.app.private_key_file` | The app's private key file. Keep it out of git |
| `github_issues.*` | Start jobs from labelled GitHub issues. Off unless the section is set. See [GitHub Issues](github-issues.md#2-add-the-github_issues-section) for every key |
| `forges` | Code hosts besides GitHub, such as a Forgejo server: `host`, `kind: forgejo`, `handle`, `repositories`, optional `review_bots` and `api_url`, and `token_env`, the environment variable that holds the bot's token. An optional `issues` block starts jobs from labelled issues, with keys like those of `github_issues`. See [Forgejo](forgejo.md) |
| `projects` | Settings of the repositories listed above, by name. `auto_merge` is off (`false`) unless set. That is **observe mode**: `merge-gate` comments its verdict and a person merges every pull request of the project. Set `true` to let the control plane merge the project's low-risk pull requests once checks pass, `review` accepted the change, and `merge-gate` approved them as `low` risk. Medium- and high-risk pull requests still stay open for a person. Steps see it as `JIDOKA_AUTO_MERGE`. `max_running_jobs` caps how many of a project's jobs run at once, so a burst of work for one project cannot take every runner slot. A job past the cap stays queued, and a runner takes it when one of the project's jobs stops. Nothing is cancelled or refused. A job holds its place from when a runner takes its run until it stops working or waiting at a gate. So its retries, its resume after a gate and its merge gate run never wait for a place. A job that waits more than an hour for a [usage limit](factory.md#usage-limits) to reset gives its place up. It takes one again when a runner takes its next run. The job page and its preview on Jobs say when a job waits for its project's cap. No value means no cap. `daily_budget` caps what the project's runs spend in a UTC day, in `tokens`, `usd` or both. A run that would start past it fails its job as over budget ([daily budgets](factory.md#daily-budgets)). No value means no daily budget. `home` names the project's [home repository](#home-repositories). A repository added on Settings → Projects takes all four there. Applies on reload |
| `linear.*` | Start jobs from Linear issues. Off unless `linear.projects` or `linear.teams` is set. See [Linear](linear.md) |
| `notify.webhook` | Optional HTTP or HTTPS URL (`NOTIFY_WEBHOOK_URL` overrides it). It gets one JSON `POST` when a job pauses at an approval gate (`waiting`), needs a person on a pull request, or fails. The post has a Slack-compatible `text` field, with `&`, `<` and `>` escaped so a title cannot mention a channel or make a link. It also has `job_id`, `title`, `repo`, `state`, `created_by`, and `url` (when `server.public_url` is set). Gate alerts include the pipeline's static `gate.message` and job URL. Jidoka never sends `gate.details`, prompts or agent output |
| `telemetry.otlp_endpoint` | Off when empty. The base URL of an OTLP/HTTP collector, such as `http://localhost:4318`. It turns each job into one [OpenTelemetry trace](#job-traces). Needs a restart |
| `telemetry.metrics_listen` | Off when empty. An address of its own, such as `127.0.0.1:9464`, on which every control-plane process serves its [metrics](#metrics) at `GET /metrics`. It must differ from `listen`. When `JIDOKA_METRICS_TOKEN` is set, a scraper sends it as a bearer token. Needs a restart |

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

- The home repository is a project itself. If `config.yaml` names it, `github.repositories` or a
  forge's `repositories` must list it, even when it was also added in the web app.
- A project has at most one, and a home repository has none itself.
- For a project added in the web app, an admin chooses it on Settings → Projects. It can be any
  other project that has none itself.
- Settings cannot remove a project while another project names it.
- The control plane refuses to start, or to reload, when `config.yaml` breaks one of these rules,
  or no longer lists a repository that a project in Settings names.

Each run of a job in the project gets a clone of the home repository beside its own. The clone is
at the tip of the default branch when the run started. `jidoka checkout` makes it, and
[steps find it](factory.md#the-home-repository) at `$JIDOKA_HOME_REPO_DIR`. The job page shows the
commit that each run read. Jidoka
[tells each agent of it](factory.md#what-an-agent-is-told-of-the-home): to read its `AGENTS.md`
first, the paths of its docs, and its skills.

- **Jidoka's account must be able to read it.** Install the [GitHub App](github-app.md) on the home
  repository too. Without an app, the runner's `GH_TOKEN` must reach it, and on
  [Forgejo](forgejo.md) the bot must. The home repository can be on another forge than the project.
- **So must whoever the job acts for.** Jidoka asks the forge when the job and each run start, as it
  does about [write access](../SECURITY.md#who-can-do-what) to the project. A job for someone who
  cannot read it does not start, and the reason names the home repository.
- **A public project can leak a private home repository.** An agent can quote what it read in a
  pull request that everyone can see. When the control plane starts, it logs a warning about each
  such pair, and `jidoka reload` prints it. Give a public project a home repository only if
  everything in it can become public. The same goes for the home's other projects. A
  [linked job](factory.md#the-other-linked-jobs-of-the-same-work) in a public project reads them,
  so Jidoka warns about each private one too.
- **Readers of a project can see what its runs quote from the home repository** on the job page,
  even when they cannot read the home repository itself.

A job in the home repository itself can read the projects that name it, and cannot push to them.
`jidoka checkout --read` clones the ones that a pipeline asks for. It leaves out a project that
whoever the job acts for cannot read. See
[The projects of a home repository](factory.md#the-projects-of-a-home-repository). Readers of the
home repository can see what such a job quotes from a project, even when they cannot read the
project itself.

[ADR 0026](adr/0026-one-repository-per-job-and-a-home-repository.md) has the reasons.

### Reloading without a restart

After you edit `config.yaml` or the factory directory, you no longer need a restart. Run
`jidoka reload` from the configuration directory (or pass `--config`). It asks the running
control plane to read `config.yaml` and the factory again, without interrupting queued or
running jobs:

```sh
jidoka reload
```

`jidoka reload` prints what changed. If anything in `config.yaml` or the factory is
invalid, the control plane rejects the reload, keeps what it had, and returns the error. Runs
that are already queued or running keep the factory and run settings they were queued with. They
keep them even across a control plane restart or on another replica. Runs queued after the
reload use the reloaded configuration and factory. A job that is working but has no run yet when
the reload lands counts as queued after it, so it takes the reloaded factory. Forges are the
exception: they are credentials, so every run uses the live ones.

The web app shows the same. The factory directory can differ from the factory that the control
plane runs. While it does, these pages say which files changed, with **View diff**: Pipelines, a
changed pipeline's page, Agents, Automations and Evals. An admin also gets two buttons:

- **Run eval** starts an eval of the changes on the server (see
  [Trying a factory change on past jobs](#trying-a-factory-change-on-past-jobs)).
- **Reload** applies `config.yaml` too, as `jidoka reload` does.

A control plane that runs as processes of separate roles
([ADR 0016](adr/0016-control-plane-roles.md)) refuses a reload from either. The reason: the reload
would reach only the process that answers. To apply a change, restart the processes.

When the changed files would not load, or `config.yaml` would refuse them, the web app says why
instead, as `jidoka reload` and `jidoka factory check` would.

With no token, `jidoka reload` makes an operator token in the local database for its one call.
It sends the token only to a control plane on this machine (`localhost` or a loopback address),
and deletes it after. The token stops working after five minutes in any case, and the control plane
deletes expired tokens when it starts and every hour. To reload a remote control plane, pass
`--url` and `--token` (or set `JIDOKA_URL` and `JIDOKA_TOKEN`), or call
`jidoka.v1.PipelineService/Reload` with a full operator token.

These settings still need a control plane restart to take effect. When they differ during a
reload, `jidoka reload` names them and does not apply them:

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

Environment variables that the control plane process reads (`DATABASE_URL`, `GH_TOKEN`,
`GITHUB_OAUTH_CLIENT_ID`, `GITHUB_OAUTH_CLIENT_SECRET`, `JIDOKA_BOOTSTRAP_ADMIN`,
`JIDOKA_PROXY_SECRET`, `JIDOKA_METRICS_TOKEN`, `NOTIFY_WEBHOOK_URL`, `LINEAR_CLIENT_ID`, `LINEAR_CLIENT_SECRET`,
`LINEAR_API_TOKEN`) also need a restart when changed.

### Trying a factory change on past jobs

Before you reload a change to a prompt, an agent's model or a pipeline, you can replay past jobs
with it and compare. Edit the factory directory, and leave the control plane as it is. Then run:

```sh
jidoka eval start
jidoka eval report --wait <eval>
```

`eval start` reads and checks the factory directory as it is on disk (or `--factory <dir>`).
With no job named, the control plane replays the 20 newest jobs (`--count`, 1 to 100) of the
pipelines that the change touches. It replays jobs that are done, have a pull request ready or
failed. A change touches a pipeline when it changes the pipeline's definition, or an agent or a
script that one of its steps uses. A change under `prompts/`, `skills/` or `projects/` touches
every pipeline with an agent step. A change to automations alone touches none, so there is
nothing to replay. You can also name the jobs:
`jidoka eval start j_3f9a2c1d7b6e4a00 j_8c1d0e2f4a5b6c7d`.

One replay of a job is one sample: the same agent on the same job can pass one day and fail the
next. `--trials 3` replays each job three times. Each replay is a **trial** of its own, numbered
from 1. Trials are 1 to 5, and the jobs times the trials is at most 100.

The control plane starts one **eval job** for each trial of each job. The eval job has the same
prompt, repository, pipeline, inputs, overrides and `JIDOKA_MERGE_SHA`. It has no
`JIDOKA_PARENT_JOB_ID`, because an eval job is not a linked job. Every run uses the candidate
factory, and starts from the commit that the job started from (`JIDOKA_BASE_SHA`). The control
plane checks every job first. It starts none when one of these cannot be replayed:

- a job whose pipeline the candidate lacks
- an eval job
- a job none of whose runs got as far as a checkout

A candidate changes what runs, not where. Its pipeline must ask for at least the `isolation` and
every `runs_on` label of the pipeline of the same name that the control plane runs now. A
pipeline that the control plane no longer has cannot be replayed. When you start the same eval
again, it starts no second eval job for a trial that it already has. So a rerun with more trials
starts only the new ones. It prints the eval's name, which is the hash of the candidate's
snapshot.

An eval job's agent must not find the change that the replayed job made. So its workspace holds
no history after the base commit. `jidoka checkout` ends the clone there:

- The default branch, `origin/HEAD` and `$JIDOKA_BASE_BRANCH` point at the base commit.
- The eval job's own branch stays.
- No other branch, tag, reflog entry or object is left.

An `agent:` step, such as `implement`, runs without the forge token. So its agent cannot fetch
later commits with git, or read the original's pull request with `gh`. The runs start without a
[warm workspace](runners.md#warm-workspaces), because a warm workspace is built at the default
branch's tip. Steps that push, open the pull request or merge keep the token. These ways to later
history stay open:

- A repository that anyone can read, such as a public one, needs no token. The agent can fetch it,
  or read the original's pull request, over whatever network its runner allows.
- An agent that a `run:` step starts keeps the token. These are the publish agent in
  `publish.sh`, which opens the pull request with it, and the review and revise agents in
  `review.sh` and `revise.sh`.
- Another process of the same OS user can hold the token in its environment, or the placeholder
  that a local or Docker runner's proxy turns into it. Examples are the process that runs a Docker
  or Kubernetes run's steps, and a step of another run on the same runner. A step can read that
  where the system allows it, as Linux does through `/proc/<pid>/environ`.
- A local runner without the [sandbox](runners.md#sandboxing-local-runs) lets a step read the
  user's own home, with its `gh` login and SSH keys. `login.copy` can copy them into a sandboxed
  run's home.

`eval report` prints one row per eval job, then each side's totals. A row gives each figure as
the original's, an arrow, and the eval job's. `--wait` waits until no eval job is queued or
running. Once the control plane has answered, a look can fail: the control plane does not answer
within 30s, or the look cannot reach it. Then the command says so on stderr and asks again 10s
later. So a wait of hours outlasts a restart:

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

The totals count only the eval jobs that have ended. The candidate's side counts each of them.
The live side counts each job that they replay once, whatever its number of trials. So each count
is a fraction of its own side's jobs. A job succeeded when it is done or has a pull request
ready. The merge gate allows a job when it approved it with low risk. Tokens, cost, run time and
the merge gate count only a job's first turn, until the job was first no longer working or
waiting. The reason: an eval job never gets PR Steward or a reply, so the report leaves out a
later run of the job that it replays. A job that ran before Jidoka measured changes shows `-` for
its diff. It cannot be replayed, because Jidoka does not know the commit it started from.

To weigh two or more candidates against each other, start an eval of each over the same jobs
with the same `--trials`, then compare them:

```sh
jidoka eval compare --wait router=<eval> baseline=<eval>
```

It prints one column for each eval, over the jobs that every one of them replayed. It also
prints a verdict for each pair:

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

`LABEL=` names a column and is optional. The report shows each trial apart, so the noise
between trials shows. Spend per job is the mean cost of the eval jobs that ended. Cost per
allowed job is what they cost in all, for each one that the merge gate would allow. The verdict
follows one rule, fixed in code: an eval is better only when its lowest per-trial rate is above
the other's highest. Anything closer is a tie, because one eval's trials spread that far by
chance. When both evals ran [held-out tests](#held-out-tests) for the same jobs, the rate is the
share of eval jobs that passed them. Otherwise it is the share that the merge gate would allow.
The verdict says which rate it judged by. The merge gate rates how far a change reaches and how
easily it is undone, not whether its code is right. So held-out tests are the better measure
where there are some. The report prints the cost per allowed job beside the verdict, whatever
the verdict.

### Held-out tests

An eval can run the tests that each replayed job's merged pull request added, its **held-out
tests**, on the work of each of its eval jobs. Add a last step to the candidate's pipeline, so it
runs in the merge gate run, after the merge step:

```yaml
  - name: holdout
    run: jidoka holdout -- go test ./...
```

Outside an eval job, `jidoka holdout` does nothing. In an eval job's merge gate run, it fetches
`refs/pull/<n>/head` of the replayed job's merged pull request with the step's own token. GitHub
and Forgejo keep that ref after the branch is deleted. Only that run learns the number
(`JIDOKA_REPLAY_PR`), so the agent that an eval tries cannot look up the change. It takes the
test files that the pull request's own commits changed since the commit the job started from.
These are the commits on its first-parent line, without merges. So tests that its base branch
brought in stay out.

| Language | Held out |
| --- | --- |
| Go | `*_test.go`, and any file under `testdata/` |
| Python | `test_*.py` and `*_test.py` |
| JavaScript, TypeScript and others | `*.test.*` and `*.spec.*`, and a JavaScript or TypeScript file under `__tests__/` |

A Rust file holds its tests beside the code they test, so it is never held out. `jidoka holdout`
does these things:

1. It copies each held-out file that the pull request has over the eval job's work.
2. It removes each held-out file that the pull request deleted.
3. It runs the command from the repository's root, without the step's forge token. The files are
   in `$JIDOKA_HOLDOUT_FILES`, one to a line.

It writes `holdout.json` in `$JIDOKA_DIR`: the pull request, the files, the command, its exit
code, whether it passed and the last 16 KiB of its output, with secrets masked. A replayed job
whose pull request did not merge, or changed no test file, has no held-out tests, and nothing
runs. The command stops after `--timeout`, 10 minutes by default, and counts as failed. The step
exits 0 whatever the tests do, so it never changes how the eval job ends. It fails only when it
cannot fetch the pull request or write `holdout.json`.

The report shows each eval job's held-out tests, `passed`, `failed` or `-`, and the candidate's
total. A job has held-out tests when any of its eval jobs ran them. Then every one of its eval
jobs that ended counts. An eval job that never got to run them did not pass them. An example is
one that failed before its merge gate run. So a candidate that does less work never looks better
for it.

Held-out tests can leak. The eval job's clone holds the default branch as it is now, which can
already contain the replayed job's fix. An agent that reads the history can find it. Jidoka does
not close that yet.

### Measuring the router

This kind of comparison answers whether the `core` router skill earns its place. One command in
the Jidoka repository builds the variants, starts an eval of each over the same jobs and compares
them:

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
on the three. `--prune` adds one variant for each file in `skills/core/references/principles`.
Each such variant leaves out the file, and each table row or sentence that links to it. The
command compares each with the router. If a principle's variant ties with the router, the
results do not need that principle.

`--holdout-command 'go test ./...'` has every variant run the [held-out tests](#held-out-tests)
with that command. It ends the steps of each pipeline with a merge gate run of its own with
`jidoka holdout -- go test ./...`. So the command is part of every variant alike, and a pipeline
that extends one inherits the step. The comparison then judges the variants by the held-out tests
wherever they ran them for the same jobs.

Name the jobs. With no job named, each variant would pick the jobs that its own changes touch,
and the evals would not replay the same work. Run it where `jidoka eval start` reaches your
control plane, and with the factory directory on disk. To reach the control plane, set
`$JIDOKA_URL` and `$JIDOKA_TOKEN`, or run it from the directory that holds `config.yaml`.
`--jidoka` names the binary when it is not on `PATH`.

The variants come out the same every time, so the same factory makes the same evals. When you
run the command again, it starts only the trials that are missing, then waits and compares again.
So it is safe to rerun after an interruption, or with more `--trials`.

`--dry-run` builds every variant and checks that each loads with `jidoka eval start --dry-run`.
That makes the check that `eval start` makes, and reaches no control plane:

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

On a pull request that changes `skills/`, check out the pull request in the Jidoka repository.
Pass its skills with `--skills skills`. The `router` and `implement` variants then carry the pull
request's skills in place of the factory's own. The comparison says whether the router with them
still beats the variants without it. Use the same jobs and `--trials` as the last run.
`baseline`, which has no skills, then makes the same eval as before and starts nothing new. So
only the variants that the pull request changed run again:

```sh
gh pr checkout <number>
python3 scripts/measure_router.py --factory /srv/jidoka/factory --skills skills --trials 3 \
  j_3f9a2c1d7b6e4a00 j_8c1d0e2f4a5b6c7d j_51d2a8e09c3b7f41
```

The comparison has limits:

- A pipeline can have a review step that reads the core skill in review mode, as
  `agents/review.md` does. That step loses the skill in `baseline` too. So a difference there can
  come from the review as well as from `implement`.
- The merge gate reads no skill.
- An eval job's pull request leaves the route out. But a review step in the same run can still
  read `route.json` in the control directory.
- One set of jobs, measured again and again, tunes the router to those jobs. Keep some jobs back
  for the decision to make the router the default.

An eval job is a normal job with source `eval` that reaches nothing outside Jidoka:

- Jidoka never merges its pull request, whatever its project's `auto_merge` says. Every step sees
  `JIDOKA_AUTO_MERGE=false`.
- PR Steward never runs it again.
- It starts no linked job, sends no `notify.webhook` post and tells no tracker.

It does push its branch, and its pipeline can open a pull request. `jidoka pr open` leaves the
route and the screenshots out of that pull request. So a review or merge gate that reads it
cannot tell which factory made the change. Once the eval job ends, Jidoka comments on that pull
request to say why, closes it and deletes its branch. An eval leaves nothing open, and the change
stays on the eval job's page. If a person closed the pull request first, Jidoka still deletes its
branch. None of this stops a step that calls `gh pr merge` itself, so branch protection stays
what limits a step. To start an eval, you need a full operator token
(`jidoka.v1.EvalService/StartEval`). The reason: the candidate's scripts run on your runners, as
a reload would let them. To read a report, you need a read token. To reach a remote control
plane, pass `--url` and `--token`, as with `jidoka reload`.

`eval start` sends the candidate's files. A caller of the API can instead set
`candidate_on_disk`. Then the control plane reads its own factory directory, with the changes
that it has not reloaded. It refuses when the directory has not changed since it loaded it. It
also refuses on a control plane that runs as [separate processes](adr/0016-control-plane-roles.md),
because those apply factory changes only when they restart. `ListEvals` lists the newest 20 evals
with their totals. The web app does both. **Run eval** above the Factory pages starts an eval of
the factory directory. **Evals** shows the eval that runs, each job beside its replay, and the
evals before it.

### Merge gate, observe mode and per-repository policy

The `default` pipeline runs a read-only `merge-gate` step after `publish` and before `merge`.
The step triages each pull request's blast radius before it hands the pull request to the control
plane:

- **Observe mode (`auto_merge` off, where every project starts):** The gate still evaluates every
  pull request. It posts its judgment comment on it: `approve` or `human_review`, risk level, and
  reason. The control plane never merges it. Use observe mode to check and tune your merge policy
  before you turn the project's auto-merge on.
- **Auto-merge (`auto_merge` on):** The control plane merges a pull request of the project only
  when CI checks pass, `review` accepted the change, and `merge-gate` approved it as `low` risk.
  Medium- and high-risk changes stay open for human review with the gate's judgment posted as a
  PR comment.
- **Where to set it:** For a project added in the web app, an admin turns it on in Settings →
  Projects. For a project that `config.yaml` lists, set `auto_merge: true` under `projects` and
  run `jidoka reload`. When you turn it off, it also stops a pull request that already waits for
  its checks.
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
| `data_directory` | Workspaces and activity, removed after each run. Each local runner needs one of its own, and refuses to start on one that another runner uses |
| `slots` | How many runs at once |
| `credentials` | Keys that the runner keeps from its steps, each with a `name`, the `hosts` that can receive it and an optional `file`. Steps see a placeholder. On Kubernetes each names a key of the Secret and has no `file`. See [Keep keys out of steps](credentials.md#keep-keys-out-of-steps) |
| `env` | Variables passed from the runner's environment to every step, which can read them. On Kubernetes each names a key of the Secret. See [Runners](runners.md#what-steps-can-use) |
| `acp` | The programs that speak the Agent Client Protocol that this runner offers, such as `[opencode, gemini]`. Each is a plain name that the runner finds on `PATH` or, for a Docker runner, in its image. Defaults to none. Not allowed with `kubernetes` or `docker.harnesses`. See [Which jobs a runner takes](runners.md#which-jobs-a-runner-takes) |
| `login` | `true` lets steps use the logins on this machine. Local runners only. Without `sandbox.enabled`, steps get the real `HOME`, `USER` and `LOGNAME`. With it, steps keep a private home and the runner copies the Codex and Pi login files into it, and never copies anything back. See [Login mode](credentials.md#login-mode) |
| `login.copy` | A block form, `login: {copy: [.claude/skills]}`, that also copies these paths below the user's home into a sandboxed run's private home. Defaults to none. Contents only, never a symbolic link. An error without `sandbox.enabled` |
| `sandbox.enabled` | Run every step of a local runner in a sandbox: Seatbelt on macOS, bubblewrap on Linux. Defaults to `false`. macOS and Linux only. Not allowed with `docker` or `kubernetes`. See [Sandboxing local runs](runners.md#sandboxing-local-runs) |
| `sandbox.read` | Extra paths that sandboxed steps can read. Defaults to none. Accepts `~` and paths relative to `runner.yaml` |
| `sandbox.write` | Extra paths that sandboxed steps can read and write. Defaults to none. Every run shares them |
| `step_users` | The OS users that a local runner starts steps as, such as `[jidoka-step-1, jidoka-step-2]`. Each run that goes at the same time gets one of them. Its steps, and the git that the runner runs on its workspace, run as that user. Needs at least as many users as `slots`, each with a UID of its own. The runner kills every process of a run's user before the run starts and after it ends. Defaults to none, which runs steps as the runner's own user. Linux only, and the runner must run as root. Not allowed with `login`, `docker` or `kubernetes`. See [Running steps as another user](runners.md#running-steps-as-another-user) |
| `warm_workspaces` | `true` keeps each project's [warm workspace](runners.md#warm-workspaces). The project's runs then start from a copy of what its setup left: in `data_directory/warm/`, or as an image for a Kubernetes runner. Defaults to `false`, for the storage it takes. A Kubernetes runner needs `kubernetes.warm_repository` with it |
| `docker.*` | Makes this a hardened Docker container runner (with optional `runtime: runsc` for gVisor). `docker.allowed_hosts` limits what steps reach through the runner's proxy. See [Network](runners.md#network) |
| `kubernetes.*` | Makes this a Kubernetes runner |
| `kubernetes.warm_repository` | The image repository for [warm workspaces](runners.md#warm-workspaces-on-kubernetes), such as `registry.example.com/jidoka-warm`, without a tag. Set it and `warm_workspaces: true` together |
| `kubernetes.volume_size` | The most each of a run's volumes holds, such as its workspace or its home: a number and `Gi` or `Mi`. Defaults to `2Gi`. Each container asks its node for twice this and 4 GiB of ephemeral storage |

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

When you use GitHub OAuth sign-in, manage team invites and users with these commands:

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
server starts. When you revoke a token or disable a user, their active sessions end. A token
belongs to the person who was shown its secret. That is whoever made or last regenerated it in
the web app, or the owner of the token they did it with. If you disable that person, Jidoka revokes
the token. It also revokes the token if you change their role to one that could not hold it. A member
or viewer keeps only operator tokens that can do no more than their role. A token made with
`jidoka token create` belongs to no one.

An automation saved in the web app or the API acts for the person who saved it. If they saved it
with a token, it acts for the owner of that token. **Automations** shows who that is. Its
schedule starts jobs only while that person can start jobs. If you disable them or make them a
viewer, the automation pauses. If you enable them or give back a role that starts jobs, it
resumes. Anyone who can start jobs can still run a paused automation by hand. An automation saved
with a token that belongs to no one never pauses, and nor does one in `factory/automations/`.

An invite for a GitHub login is for the account that has that login when the invite is made.
`jidoka invite create` and **Settings → Team** look up its numeric user ID on GitHub. Only that
account can accept it, and only through the invite's link, even if it later changes its login.

Jidoka keeps each person's forge accounts by the forge's numeric ID for them:

- their GitHub account, from their sign-in, which keeps its login up to date
- an account on each Forgejo in `forges`, which an admin links in **Settings → Team**
  ([Forgejo](forgejo.md#6-link-your-teams-forgejo-accounts))

A member or viewer sees only the jobs, insights and automations of repositories that the account
can read on the forge, whatever their role ([SECURITY.md](../SECURITY.md#who-can-do-what)).

A full operator token can do everything except take runs. A scoped token (`read` or `run`)
cannot sign in to the web app or manage tokens and projects. A runner token can poll for runs
and report on its own runs, and gets 403 anywhere else. `init` makes the `local` runner a
runner token. A token made before tokens had roles shows as `any` in `jidoka token list`
and can do both. Replace it with one of each.

## Rebuilding the job tables

The Jobs list, the job page and the stats read the jobs table and the human touches. Both come
from each job's event log, and Jidoka can rebuild them from it:

```sh
jidoka admin rebuild-projections
```

It makes each job whose row or touches differ from its log match the log. It prints how many
jobs it checked, changed and skipped. It skips a job whose log was written before events carried
the job. It opens the database directly, like the commands above, and is safe to run while the
server runs. A second run changes nothing.

## Exporting a job's events

You can write out a job's event log for an audit, and read it into another database:

```sh
jidoka admin export-events <job-id>... > events.jsonl
jidoka admin import-events events.jsonl   # or - for standard input, which is the default
```

`export-events` writes each job's whole log, oldest event first, one JSON object a line. Each
object has the event's `job_id`, `seq`, `type`, `version`, `actor`, `at` and `body`. In `job` it
has the job as that event left it. A job with no events is an error, and then the command writes
nothing.

`import-events` writes each job's log into a database that does not have the job. It builds the
job's row and touches from the log, as `rebuild-projections` does. The job's entries and runs are
not in the log, so the job page shows the job without them. An import sends nothing. The command
checks every log before it writes any: its `seq` runs from 1 with no gap, and its last event
carries the job. It prints how many jobs were new and how many already had the same log, so a
second import changes nothing. A job that the database has with a different log is an error, and
the command leaves it as it is. An export holds the job in the format of the database it came
from. So import it with the same version of Jidoka.

## Job traces

Set `telemetry.otlp_endpoint` to the base URL of an OTLP/HTTP collector (Jaeger, Tempo, Honeycomb
or an OpenTelemetry Collector). Then every job created from then on is one trace. Jidoka posts to
`<endpoint>/v1/traces`, or to the endpoint as written when its path already ends in `/v1/traces`.
A request that takes longer than 10 seconds fails, and Jidoka retries it. A collector's 4xx answer
other than 408 and 429, such as a rejected API key, ends the row and keeps the answer. Jidoka does
not follow a redirect. Traces are off by default, and **Settings → Integrations** in the web app
says whether they are on. A job created while they are off is never traced. A job created while
they are on keeps its trace if you turn them off.

Send credentials, such as a Honeycomb API key, in the standard `OTEL_EXPORTER_OTLP_HEADERS`
variable of the control plane process (`x-honeycomb-team=...`), never in `config.yaml`.

```text
job                                   created → done, failed or cancelled
└── run                               one per run
    └── step <name>                   one per step that ran
        └── invoke_agent <agent>      one per agent the step ran
            └── execute_tool <tool>   one per tool call, up to 512 per agent
```

Jidoka builds spans after the fact, from what it stored and sent through the outbox. So a
collector that is down delays spans and loses none, and a control plane restart does not cut a
trace. Jidoka sends a run's spans when the run ends. It sends the job's span when the job reaches
`done`, `failed` or `cancelled`. It does not send a run that is cancelled while it runs. A failed
export shows under **Not delivered** on the job page, and Jidoka retries it with a growing delay.
Each step's environment has the step's span as `TRACEPARENT`, so a tool that traces itself joins
the job's trace. While no endpoint is set, a traced job's spans wait. Jidoka sends them once an
endpoint is set.

Spans carry names, IDs, states, times, models and token and tool-call counts: `gen_ai.*` as the
OpenTelemetry GenAI conventions define them, and `jidoka.*` for the repository, pipeline, step
and states. Jidoka reports a tool as `other` when its name is not made of letters, digits and
`_ . : / -` (at most 128). Spans never carry a prompt, a report, agent output, a tool's input or
output, a gate's message or details, an error's text, a pipeline input or a secret. A failed
span says only its state. [ADR 0011](adr/0011-job-traces-from-the-outbox.md) has the design.

## Metrics

Set `telemetry.metrics_listen`, and each control-plane process serves its metrics on that
address. It serves them in the Prometheus text format at `GET /metrics`, in every role.
Prometheus, the OpenTelemetry Collector's Prometheus receiver, Grafana Alloy and most other
agents read it. The listener serves nothing else, and `/metrics` on `server.listen` never serves
metrics.

Set `JIDOKA_METRICS_TOKEN` in the control plane's environment, such as from `openssl rand -hex 32`.
Then a scrape needs `Authorization: Bearer <token>`, or it gets 401. Without it, anything that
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
run ID, branch, host, user, error text or text that a model wrote. Most values come from a list
that Jidoka's code fixes. Some values come from outside that list:

- A pipeline's or a step's name comes from the factory files.
- A harness, a model or a repository comes from a runner's report or a job.

So each process takes the first 100 pipelines, 200 step names, 20 harnesses, 50 models and 200
repositories that it sees. It reports any after those as `other`. It also reports a name that is
longer than 64 characters or holds a space as `other`. Only a counter carries `repository`: a
histogram's buckets for each repository would be too many series.

**The queue and the runners.** The leader reports the gauges. The process that does the work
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

**The work.** The process that commits a fact records it, once its transaction commits. So a
runner's second report of a run, which the store refuses, counts nothing. A crash between the
commit and the count loses that one observation. Insights and the database hold the exact
figures, and these metrics are for charts and alerts.

| Metric | Type | Labels | Meaning |
| --- | --- | --- | --- |
| `jidoka_runs_ended_total` | counter | `pipeline`, `repository` and `outcome` (`succeeded`, `failed`, `timed_out`, `waiting` at a gate, `cancelled`, or `interrupted` when the runner was lost) | Runs that a runner held and that ended. A queued run that never started does not count |
| `jidoka_run_duration_seconds` | histogram | `pipeline` and `outcome` | Seconds from a runner's claim of a run to the commit of its end |
| `jidoka_step_duration_seconds` | histogram | `pipeline`, `step` and `outcome` (`succeeded`, `failed`, `timed_out`, `cancelled`, `waiting`, or `other`) | Seconds that a step that ran took, as its runner reported when the run ended. A step that never ran is left out. `_count` with `outcome="failed"` counts failed steps |
| `jidoka_run_retries_total` | counter | `pipeline` and `reason` (`runner_lost`, `run_failed` or `usage_limit`) | Times a job ran again, or waited to, by its pipeline's retry policy after a run ended |
| `jidoka_steward_runs_total` | counter | `pipeline` and `reason` (`failed_check`, `conflict`, or `review` when a review bot asked for changes) | Times PR Steward sent a job to work on its pull request again |
| `jidoka_gate_wait_seconds` | histogram | `pipeline` and `outcome` (`approved`, `denied`, `timed_out`, `cancelled` or `other`) | Seconds a job waited at a gate, observed when the wait ends |
| `jidoka_tokens_total` | counter | `harness`, `model` (`default` when the agent left it to its harness) and `kind` (`input` with cached input included, or `output`) | Tokens that the agents of the runs that ended used, as their runners reported |

**The API and the streams.** Each process reports its own.

| Metric | Type | Labels | Meaning |
| --- | --- | --- | --- |
| `jidoka_api_request_seconds` | histogram | `method`, a procedure such as `jidoka.v1.JobService/ListJobs`, and `code`, its Connect code such as `ok`, `not_found` or `unauthenticated` | Seconds this process took to answer a unary call of the API or the runner protocol, a refused one included. `unknown` is a call that Connect refused before its handler ran, such as one whose body does not parse. `jidoka.runner.v1.RunnerProtocol/Exchange` waits up to 25 seconds for a run, so leave it out of a latency alert |
| `jidoka_streams_open` | gauge | `kind`: `watch` (`WatchJobs`, `WatchJob`), `runner` | Streams this process holds open. A stream is counted, never timed |
| `jidoka_run_event_batch_seconds` | histogram | `outcome`: `stored`, `refused` | Seconds from this process taking a batch of a run's events from its runner's stream to having stored it |
| `jidoka_leader` | gauge | | `1` while this process holds the `control-plane` lease and runs the leader's work, `0` otherwise |

**The outbox.** The leader reports the gauges. The process that sends counts the attempts.

| Metric | Type | Labels | Meaning |
| --- | --- | --- | --- |
| `jidoka_outbox_undelivered` | gauge | `kind`: `trigger`, `message`, `webhook`, `tracker`, `trace` | Rows not yet delivered or dropped, those waiting to be retried included. The leader reports it |
| `jidoka_outbox_oldest_due_seconds` | gauge | `kind` | How long the row that has waited longest for a worker has been due, `0` when none is due. A row a worker holds, or one waiting for its retry, is not due. The leader reports it |
| `jidoka_outbox_attempts_total` | counter | `kind` and `outcome` (`delivered`, `failed` when it will be tried again later, or `dropped` when it is undeliverable) | Attempts to deliver a row |

**The services Jidoka calls.** Each process times the calls it makes. Jidoka measures a new forge
or tracker under the same names.

| Metric | Type | Labels | Meaning |
| --- | --- | --- | --- |
| `jidoka_forge_call_seconds` | histogram | `service` (the forge's kind, `github` or `forgejo`), `operation` (the call, such as `find_pr`, `merge` or `comment`) and `outcome` | Seconds a call to a forge took |
| `jidoka_tracker_call_seconds` | histogram | `service` (the tracker, `linear`, `github` or `forgejo`), `operation` (such as `assignments` or `finish`) and `outcome` | Seconds a call to an issue tracker took |
| `jidoka_collector_call_seconds` | histogram | `service` (`otlp`), `operation` (`export`) and `outcome` | Seconds a post of spans to the OTLP collector took |

`outcome` is `ok`, `canceled`, `not_found`, `rate_limited`, `transient`, `permanent`,
`conflict`, or `error` for a failure that the adapter did not classify. A rise in `rate_limited`
means that the service asks Jidoka to slow down. Jidoka does not report how much of a rate limit
is left, for three reasons:

- `gh` prints no response headers unless asked for them.
- Each GitHub App installation has a budget of its own.
- Forgejo sends no rate limit headers.

**The database and the process.** Each process reports its own.

| Metric | Type | Labels | Meaning |
| --- | --- | --- | --- |
| `jidoka_db_connections_open` | gauge | | Connections to the database that this process has open |
| `jidoka_db_connections_in_use` | gauge | | Of them, the ones in use |
| `jidoka_db_connections_idle` | gauge | | Of them, the idle ones |
| `jidoka_db_connections_max` | gauge | | The most connections this process can open, `0` for no limit. It is `1` on SQLite |
| `jidoka_db_connection_waits_total` | counter | | Times this process waited for a free connection |
| `jidoka_db_connection_wait_seconds_total` | counter | | Seconds this process waited for a free connection, in all |
| `go_goroutines`, `go_threads`, `go_info`, `go_memstats_heap_alloc_bytes`, `go_memstats_next_gc_bytes`, `go_memstats_sys_bytes` | gauge | `go_info` has `version` | The Go runtime, under the names the Prometheus Go client gives them |
| `process_cpu_seconds_total` | counter | | CPU time this process has spent |
| `process_start_time_seconds`, `process_max_fds` | gauge | | When the process started, and how many files it can open |
| `process_resident_memory_bytes`, `process_open_fds` | gauge | | Resident memory and open files. Only Linux reports them |

The pool figures leave out the connections that DBOS opens for the job workflows, which keep a
pool of their own.

When work is slow, these metrics say whose fault it is:

- A high `jidoka_api_request_seconds` with `jidoka_db_connection_waits_total` rising is the
  database.
- A high or failing `jidoka_forge_call_seconds` or `jidoka_tracker_call_seconds` is the service.
- A growing `jidoka_outbox_oldest_due_seconds` with neither is the leader not keeping up.

Only the process that holds the leader lease reports the figures about the whole database, the
queue, the runners and the outbox's backlog. So replicas do not count the database twice. The
leader reads them every 15 seconds, so a scrape never touches the database. It stops reporting
them when it loses the lease. Sum them across processes, or take `max`: only one process has them
at a time.

`jidoka_run_claim_seconds` counts the time that a run waits for a free slot. The claim latency
objective in [docs/slo.md](slo.md) ends when the runner's executor receives the run. The load
harness always has a free slot. So in a busy deployment the metric is higher than what the
objective measures. When runs wait for runners, `jidoka_oldest_queued_run_age_seconds` and
`jidoka_runner_slots_used` against `jidoka_runner_slots` say why.

[`deploy/monitoring`](../deploy/monitoring) has two examples:

- a Grafana dashboard (`grafana-dashboard.json`): the queue and the runners, the work, the
  control plane, and the services it calls
- Prometheus alert rules (`alerts.yaml`): a process down, no leader, the oldest queued run too
  old, runs lost, the outbox not draining, and claim latency over its objective

They are examples to adapt: nothing in Jidoka depends on Grafana or Prometheus. A test fails when
either names a metric that Jidoka does not export.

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
