# Run Jidoka in one container

One `docker run` starts the control plane and a runner on your machine. Agents work inside the
container, so they never see your home folder, your files or your logins. You need Docker and
nothing else: no cluster, and no Docker socket.

## Start it

Claude subscribers create a token once with `claude setup-token` and export it as
`CLAUDE_CODE_OAUTH_TOKEN`. With an API key, pass `ANTHROPIC_API_KEY` or `OPENAI_API_KEY` instead.

```sh
docker run -d --name jidoka \
  -p 127.0.0.1:7331:7331 \
  -v jidoka-data:/data \
  -e GH_TOKEN="$(gh auth token)" \
  -e CLAUDE_CODE_OAUTH_TOKEN \
  --stop-timeout 90 --restart unless-stopped \
  ghcr.io/leonberner/jidoka
```

The command publishes the port on `127.0.0.1` only, so nothing else on your network reaches it.
Create a token to sign in with. It prints once:

```sh
docker exec jidoka jidoka token create me
```

Open `http://localhost:7331` and sign in. Then set the bot's GitHub login and the repositories
that jobs may work on, as in [Change the configuration](#change-the-configuration), and run:

```sh
docker exec jidoka jidoka reload
```

To build the image from a checkout instead, run this in the repository and use `jidoka` in place
of `ghcr.io/leonberner/jidoka`:

```sh
docker build -f deploy/docker/Dockerfile -t jidoka .
```

## What it runs

The first start runs `jidoka init` in `/data`, with `listen: 0.0.0.0:7331` and
`public_url: http://localhost:7331`. A request that names any other host gets 421, and Jidoka
sends a browser on to `localhost`, so the DNS rebinding protection stays on. To open Jidoka from
your phone or another computer, put a VPN, tunnel or reverse proxy of your choice in front. Then
set the variables below. [Reach Jidoka from another device](remote-access.md) says what the
VPN, tunnel or proxy must do.

Every start writes the runner's `runner.yaml` from the container's environment. There is no
`runner.yaml` to edit.

| Variable | Who gets it | What it does |
| --- | --- | --- |
| `GH_TOKEN` | The control plane and the runner | The bot's GitHub token. Steps hold a placeholder for it, scoped to the job's repository. Not needed with a [GitHub App](github-app.md) |
| `CLAUDE_CODE_OAUTH_TOKEN`, `ANTHROPIC_API_KEY`, `OPENAI_API_KEY` | The runner, each one that is set | The agents' credentials. Steps hold a placeholder, and the runner [fills in the value](credentials.md#keep-keys-out-of-steps) only for `api.anthropic.com`, or `api.openai.com` and `chatgpt.com`. To send one somewhere else, such as a gateway, name it in `JIDOKA_RUNNER_ENV` too, and steps get the value |
| `JIDOKA_RUNNER_ENV` | Steps, which can read them | More variables for steps, named and separated by commas, such as `LINEAR_API_KEY,NPM_TOKEN`. Each must be set, or the container stops at start and names the one that is not |
| `JIDOKA_RUNNER_ACP` | The runner | The programs that speak the Agent Client Protocol it offers, separated by commas, such as `opencode,gemini`. This image has none, so build one on it that installs them. See [Any agent that speaks ACP](factory.md#any-agent-that-speaks-acp) |
| `JIDOKA_SLOTS` | The runner | How many runs at once. 2 unless set. See [Slots](#slots) |
| `JIDOKA_SANDBOX` | The runner | `true` runs each step under bubblewrap as well. It needs three more Docker options. See [The sandbox](#the-sandbox) |
| `LINEAR_CLIENT_ID`, `LINEAR_CLIENT_SECRET` | The control plane | [Start jobs from Linear](linear.md) |
| `JIDOKA_PUBLIC_URL`, `JIDOKA_TRUSTED_PROXIES`, `JIDOKA_LISTEN`, `JIDOKA_GITHUB_SIGNIN`, `JIDOKA_ALLOW_TOKEN_ONLY_PUBLIC` | The control plane | How people reach it through what runs in front of it and sign in there, in place of `server.public_url`, `server.trusted_proxies`, `server.listen`, `auth.github.enabled` and `auth.allow_token_only_public`. See [Reach Jidoka from another device](remote-access.md) |
| `JIDOKA_PROXY_HEADER`, `JIDOKA_PROXY_MATCH`, `JIDOKA_PROXY_SECRET` | The control plane | Sign people in from a header the proxy in front sets, in place of `auth.proxy.header` and `auth.proxy.match`, with the secret the proxy sends. See [Sign people in at the proxy](remote-access.md#sign-people-in-at-the-proxy) |

The control plane never gets the agent credentials or the variables `JIDOKA_RUNNER_ENV` names.
The runner never gets `JIDOKA_PROXY_SECRET`, and `JIDOKA_RUNNER_ENV` cannot name it.

## Who can read what

| User | UID | Runs | Can read |
| --- | --- | --- | --- |
| `jidoka` | 7331 | The control plane, and `docker exec jidoka jidoka ...` | `/data`: the configuration, the factory, the database and every token |
| `root` | 0 | The runner | Everything, including its token in `/data` |
| `jidoka-step-1` to `jidoka-step-N`, one for each slot | 2001 to 2000+N | The steps of one run at a time, and every agent they start | Its own run, the system and the programs on its `PATH` |

The container creates the step users when it starts, `jidoka-step-1` to `jidoka-step-N` for
`JIDOKA_SLOTS=N`. A run takes a step user that no other running run holds, and its steps run as
that user. Before the run starts, and again when it ends, the runner kills every process of
that user. So nothing that a run leaves behind runs beside the next run on that user.

The runner runs as root. It starts each step as a step user, stops it and removes what it wrote,
and only root can do all three for another user. A step that starts as a step user loses every
privilege, and no program in the image is setuid. So a step cannot become another user.

A step cannot:

- read `/data`, so it cannot read the configuration, the database or any token, the runner's
  included
- read the environment of the runner or the control plane, or signal either
- change the factory in `/data`, which every later run gets its files from
- act on another run that goes at the same time: read or change its run, its private `TMPDIR`
  included, read its environment, or signal or trace its processes

A step can:

- share the container's network with the other runs and the control plane, reach any host, and
  reach the control plane's API on `127.0.0.1:7331`, which still asks for a token
- connect to the control plane from `127.0.0.1` and from the container's own address, so
  `JIDOKA_TRUSTED_PROXIES` must name neither ([Trust only your proxy](remote-access.md#trust-only-your-proxy))
- see every process's command line, and use all of the container's CPU and memory
- read a file that another run left in `/tmp`, when a tool wrote it there and not to `TMPDIR`,
  and did not make it private

Steps share the container while they run. The runner reports isolation `none` (or `process` with
[the sandbox](#the-sandbox)), because the container holds the control plane and every run. So a
pipeline with `isolation: container` or stronger does not run here. For repositories that you do
not trust, or for a team, use a [Docker runner](runners.md#docker-runner) with gVisor or a
[Kubernetes runner](runners.md#kubernetes-runner), which give each run its own container or pod.

## Change the configuration

`/data` belongs to the control plane's user, so change files through `docker exec` as that user:

```sh
docker exec jidoka cat /data/config.yaml > config.yaml
# Set github.handle and github.repositories, then:
docker exec -i -u jidoka jidoka sh -c 'cat > /data/config.yaml' < config.yaml
docker exec jidoka jidoka reload
```

You can also add repositories on **Settings → Projects**. `docker exec jidoka jidoka ...` runs
`jidoka` as `jidoka` in `/data`, so the database and its WAL keep their owner. The binary itself is
`/usr/local/bin/jidoka`. To check that a step reaches a repository with `GH_TOKEN`, run the
runner's check as root:

```sh
docker exec jidoka /usr/local/bin/jidoka runner check --repo owner/name --config /etc/jidoka/runner.yaml
```

Keep two things in mind:

- A bind mount such as `-v "$PWD/jidoka:/data"` works, but on Linux its files end up owned by
  UID 7331. Edit them through `docker exec` too.
- Never open the database from the host while the container runs. File locks do not work across
  Docker Desktop's file sharing, and the database can be damaged.

## Slots

Each job that opens a pull request takes two runs, one after the other: the implement run and the
[merge gate run](adr/0019-the-merge-gate-runs-as-a-run-of-its-own.md). A job holds one slot at a
time, and the runner takes queued runs in the order that they were queued. With one slot, a job's
merge gate run waits behind every run queued before it, such as another job's implement run. With
two slots, two jobs never wait on each other. So `JIDOKA_SLOTS` is 2 unless you set it.

We measured this in this image with two jobs queued together. Each job ran two runs of 20
seconds. A gate split the two runs, and the gate was approved the moment the job reached it. In
the same way, Jidoka queues a merge gate run the moment its implement run ends:

| `JIDOKA_SLOTS` | The later first run waited | Each second run waited | First run's start to last run's end |
| --- | --- | --- | --- |
| 2 | 0 s | 1 s | 42 s |
| 1 | 20 s, for the other job's first run | 19 s and 21 s, for the other job's run | 81 s |

Each slot runs an agent and whatever it builds. So raise `JIDOKA_SLOTS` only on a machine with
room for more.

## The sandbox

On Linux, a local runner can run each step under bubblewrap, which hides everything but the step's
own run. Docker's default security settings stop bubblewrap. Bubblewrap needs user namespaces,
which Docker's seccomp profile refuses. It also needs a fresh `/proc`, which Docker's AppArmor
profile and its masked paths refuse. We measured this with Docker 29.5 on Ubuntu 24.04 (kernel
6.8, AppArmor on), with the runner's own bubblewrap check as UID 1000:

| `docker run` options | bubblewrap |
| --- | --- |
| none | No permissions to create new namespace |
| `--security-opt seccomp=unconfined` | Failed to make / slave: Permission denied |
| `--security-opt seccomp=unconfined --security-opt apparmor=unconfined` | Can't mount proc on /newroot/proc: Operation not permitted |
| `--security-opt seccomp=unconfined --security-opt systempaths=unconfined` | Failed to make / slave: Permission denied |
| `--security-opt seccomp=unconfined --security-opt apparmor=unconfined --security-opt systempaths=unconfined` | Works |
| `--cap-add SYS_ADMIN --security-opt apparmor=unconfined --security-opt systempaths=unconfined` | pivot_root: Operation not permitted |
| `--privileged` | Works |

So steps run without the sandbox unless you turn it on. The separate users above keep them from
`/data` and the runner's token. The three options that let bubblewrap work turn off Docker's
system call filter, its AppArmor profile and its masked `/proc` for the whole container. A step
then has more of your machine's kernel to attack, in return for a wall between runs inside the
container. To make that trade, add the options and `JIDOKA_SANDBOX=true`:

```sh
docker run -d --name jidoka \
  -p 127.0.0.1:7331:7331 \
  -v jidoka-data:/data \
  -e GH_TOKEN="$(gh auth token)" \
  -e CLAUDE_CODE_OAUTH_TOKEN \
  -e JIDOKA_SANDBOX=true \
  --security-opt seccomp=unconfined \
  --security-opt apparmor=unconfined \
  --security-opt systempaths=unconfined \
  --stop-timeout 90 --restart unless-stopped \
  ghcr.io/leonberner/jidoka
```

The Runners page then shows the runner as `local (bubblewrap)`, with `process` isolation, and a
step finds no `/data` at all. If bubblewrap cannot run, the runner refuses to start, the container
stops, and `docker logs jidoka` says why. [Sandboxing local runs](runners.md#sandboxing-local-runs)
lists what a sandboxed step can read and write.

A runner's first contact sets the strongest isolation that its token may claim. So the control
plane refuses a runner that started without the sandbox when it comes back with it. To turn the
sandbox on for a volume that has run without it, remove the runner's token before you start the
new container. The next start makes a new token:

```sh
docker exec jidoka rm /data/.jidoka/runner.token
```

## Stop, restart and upgrade

`docker stop jidoka` stops the runner first, which stops its steps, and then the control plane.
With a run going, it took one second here. `--stop-timeout 90` leaves room before Docker kills
what is left. When the container starts again, Jidoka marks a run that was going as interrupted,
and its job starts again from the first step.

If either process exits on its own, the container stops the other one and exits. The restart
policy then starts both again.

Stop the container before you remove it. After `docker rm -f`, which kills it, the next control
plane waits about 30 seconds for the old one's leader lease to run out before it hands out runs.
To upgrade, pull the new image and start a new container on the same volume:

```sh
docker pull ghcr.io/leonberner/jidoka
docker stop jidoka && docker rm jidoka
```

Then run the `docker run` command again.

## Compared with the other ways to run Jidoka

| Compared with | One container gains | One container gives up |
| --- | --- | --- |
| A runner on your machine | Agents cannot read your home folder or files, and Docker is the only thing to install | `login: true`, and the macOS Seatbelt sandbox does not apply |
| A Docker runner on the host | No Docker socket, and one command starts it | A fresh container for each run. Here steps share one container while they run |
| A Kubernetes runner | No cluster to run | A pod for each run, network policies and the egress proxy |
