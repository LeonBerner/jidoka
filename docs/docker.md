# Run Tsune in one container

One `docker run` starts the control plane and a runner in one container on your machine. Agents
work inside the container, so they never see your home folder, your files or your logins. You
need Docker and nothing else: no cluster, and no Docker socket.

## Start Tsune

> **Note:** No release of Tsune exists yet, so the image `ghcr.io/leonberner/tsune` does not exist.

Until the first release, [build the image yourself](#build-the-image-yourself).

1. Get a credential for the agents. If you have a Claude subscription, run `claude setup-token`
   once and export the token it prints as `CLAUDE_CODE_OAUTH_TOKEN`.
2. If you use an API key instead, export `ANTHROPIC_API_KEY` or `OPENAI_API_KEY`. Pass it with
   `-e` in place of `-e CLAUDE_CODE_OAUTH_TOKEN` in the next step.
3. Start the container:

   ```sh
   docker run -d --name tsune \
     -p 127.0.0.1:7331:7331 \
     -v tsune-data:/data \
     -e GH_TOKEN="$(gh auth token)" \
     -e CLAUDE_CODE_OAUTH_TOKEN \
     --stop-timeout 90 --restart unless-stopped \
     ghcr.io/leonberner/tsune
   ```

   Docker publishes the port on `127.0.0.1` only, so nothing else on your network reaches it.
4. Create a token to sign in with. The command prints the token once, so copy it:

   ```sh
   docker exec tsune tsune token create me
   ```

5. Open `http://localhost:7331` and sign in with the token.
6. Set the bot's GitHub login and the repositories that jobs can work on, as in
   [Change the configuration](#change-the-configuration).

To open Tsune from your phone or another computer, read
[Reach Tsune from another device](remote-access.md#run-it-in-a-container).

## Build the image yourself

1. In a checkout of the repository, build the image:

   ```sh
   docker build -f deploy/docker/Dockerfile -t tsune .
   ```

2. In the `docker run` command, write `tsune` in place of `ghcr.io/leonberner/tsune`.

## Change the configuration

Never open the database from the host while the container runs. File locks do not work across
the file sharing of Docker Desktop, and the database can be damaged.

The container gives each argument after the name of the image to `tsune start`, and so does `command:` in a
Compose file. [Commands](commands.md#flags-of-tsune-start) lists the flags. A wrong argument stops the
container.

`/data` belongs to the control plane's user, so change its files through `docker exec` as that
user. Copy `config.yaml` out, edit it, copy it back and reload:

```sh
docker exec tsune cat /data/config.yaml > config.yaml
# Set github.repositories, then:
docker exec -i -u tsune tsune sh -c 'cat > /data/config.yaml' < config.yaml
docker exec tsune tsune reload
```

You can also add a repository with no change to the file. Use the Settings → Projects page of the web app,
or this command:

```sh
docker exec tsune tsune project add owner/name
```

A bind mount such as `-v "$PWD/tsune:/data"` works in place of the volume. On Linux its files
end up owned by UID 7331, so edit them through `docker exec` too.

## Check that steps reach a repository

1. Run the runner's check, with the repository that you want to check:

   ```sh
   docker exec tsune tsune runner check --repo owner/name
   ```

   The check uses `GH_TOKEN`, as a step does.

## Turn on the sandbox

On Linux, a local runner can run each step under bubblewrap, which hides everything but the
step's own run. In a container, bubblewrap needs three `docker run` options. The options turn off
the system call filter of Docker, its AppArmor profile and its masked `/proc` for the whole
container. A step then has more of your machine's kernel to attack. In return, each run inside
the container gets a wall around it. [Why the sandbox is off](#why-the-sandbox-is-off) gives the
measurements.

1. If the volume ran without the sandbox, remove the runner's token. The next start makes a
   new one:

   ```sh
   docker exec tsune rm /data/state/runner.token
   ```

2. Stop and remove the old container, as in [Upgrade Tsune](#upgrade-tsune).
3. Start the container with the three options and `TSUNE_SANDBOX=true`:

   ```sh
   docker run -d --name tsune \
     -p 127.0.0.1:7331:7331 \
     -v tsune-data:/data \
     -e GH_TOKEN="$(gh auth token)" \
     -e CLAUDE_CODE_OAUTH_TOKEN \
     -e TSUNE_SANDBOX=true \
     --security-opt seccomp=unconfined \
     --security-opt apparmor=unconfined \
     --security-opt systempaths=unconfined \
     --stop-timeout 90 --restart unless-stopped \
     ghcr.io/leonberner/tsune
   ```

4. Open the Runners page. It shows the runner as `local (bubblewrap)`, with `process` isolation.

A sandboxed step finds no `/data` at all. [Sandboxing local runs](sandbox.md) lists what a
sandboxed step can read and write.

## Replace a lost runner token

The container makes `/data/state/runner.token` when it starts and the file is missing. It stops if the token
`local` is revoked or is not a runner token, or if `tsune token create` left an empty file.

1. Stop the container, and read the last lines of its log:

   ```sh
   docker stop tsune
   docker logs --tail 20 tsune
   ```

   The log has the command that makes a new token, with a name that is free, such as `local-2`. For an
   empty file, it says only that the token file is empty.
2. Run that command once in a new container, with the same image and the same volume. For an empty file,
   take a name that no token had. If the container has a `DATABASE_URL`, add `-e DATABASE_URL="<url>"`
   with the same value:

   ```sh
   docker run --rm -v tsune-data:/data --entrypoint sh ghcr.io/leonberner/tsune \
     -c '(umask 077; tsune token create local-2 --runner --config /data/config.yaml > /data/state/runner.token)'
   ```

   The command replaces an empty file. If it says that a token had the name, run it again with another
   name.
3. Start the container with `docker start tsune`.

## Upgrade Tsune

1. Pull the new image, and stop and remove the old container:

   ```sh
   docker pull ghcr.io/leonberner/tsune
   docker stop tsune && docker rm tsune
   ```

2. Run the `docker run` command again. The new container uses the same volume.

Stop the container before you remove it. After `docker rm -f`, which kills it, the next control
plane waits about 30 seconds for the old one's leader lease to run out. Until then it hands out
no runs.

## Environment variables

The first start of the container writes the configuration. After that, every start writes the
runner's `runner.yaml` from the container's environment, so there is no `runner.yaml` to edit.

| Variable | Who gets it | What it does |
| --- | --- | --- |
| `GH_TOKEN` | The control plane and the runner | The bot's GitHub token. Steps hold a placeholder for it, scoped to the job's repository. With a [GitHub App](github-app.md) it is not needed, but `TSUNE_GITHUB_HANDLE` or `github.handle` is |
| `TSUNE_GITHUB_HANDLE` | The control plane | The login of the account that Tsune works as, in place of `github.handle`. Without it, Tsune uses the account of `GH_TOKEN`. With neither, the control plane stops, and Docker starts the container again and again |
| `CLAUDE_CODE_OAUTH_TOKEN`, `ANTHROPIC_API_KEY`, `OPENAI_API_KEY` | The runner, each one that is set | The agents' credentials. Steps hold a placeholder. The runner [fills in the value](credentials.md#keep-keys-out-of-steps) only for `api.anthropic.com`, or for `api.openai.com` and `chatgpt.com`. To send one to another host, such as a gateway, name it in `TSUNE_RUNNER_ENV` too. Steps then get the value |
| `TSUNE_RUNNER_ENV` | Steps, which can read them | More variables for steps, named and separated by commas, such as `LINEAR_API_KEY,NPM_TOKEN`. Each one must be set. If one is not set, the container stops at start and names it |
| `TSUNE_RUNNER_ACP` | The runner | The programs that speak the Agent Client Protocol that the runner offers, separated by commas, such as `opencode,gemini`. This image has none, so build an image on it that installs them. See [Any agent that speaks ACP](agents-and-skills.md#run-any-agent-that-speaks-acp) |
| `TSUNE_SLOTS` | The runner | How many runs at once. The default is 2. See [Slots](#slots) |
| `TSUNE_SANDBOX` | The runner | `true` also runs each step under bubblewrap. It needs three more Docker options. See [Turn on the sandbox](#turn-on-the-sandbox) |
| `LINEAR_CLIENT_ID`, `LINEAR_CLIENT_SECRET` | The control plane | [Start jobs from Linear](linear.md) |
| `TSUNE_PUBLIC_URL`, `TSUNE_TRUSTED_PROXIES`, `TSUNE_LISTEN`, `TSUNE_GITHUB_SIGNIN`, `TSUNE_ALLOW_TOKEN_ONLY_PUBLIC` | The control plane | How people reach the control plane through what runs in front of it, and how they sign in. They take the place of `server.public_url`, `server.trusted_proxies`, `server.listen`, `auth.github.enabled` and `auth.allow_token_only_public`. See [Reach Tsune from another device](remote-access.md) |
| `TSUNE_PROXY_HEADER`, `TSUNE_PROXY_MATCH`, `TSUNE_PROXY_SECRET` | The control plane | Sign people in from a header that the proxy in front sets, with the secret that the proxy sends. They take the place of `auth.proxy.header` and `auth.proxy.match`. See [Sign people in at the proxy](remote-access.md#sign-people-in-at-the-proxy) |

The control plane never gets the agent credentials or the variables that `TSUNE_RUNNER_ENV`
names. The runner never gets `TSUNE_PROXY_SECRET`, and `TSUNE_RUNNER_ENV` cannot name it.

## Users in the container

| User | UID | Runs | Can read |
| --- | --- | --- | --- |
| `tsune` | 7331 | The control plane, and `docker exec tsune tsune ...` | `/data`: the configuration, the factory, the database and every token |
| `root` | 0 | The runner | Everything, including its token in `/data` |
| `tsune-step-1` to `tsune-step-N`, one for each slot | 2001 to 2000+N | The steps of one run at a time, and every agent that they start | Its own run, the system and the programs on its `PATH` |

`docker exec tsune tsune ...` runs `tsune` as the user `tsune` with `/data/config.yaml`, so the
database and its WAL keep their owner. `docker exec -u tsune` gives the same result. A `runner` command runs as
root with `/etc/tsune/runner.yaml`, which only root can read. The binary itself is `/usr/local/bin/tsune`.

## Slots

`TSUNE_SLOTS` sets how many runs the runner takes at once. The default is 2. Each slot runs an
agent and whatever the agent builds, so raise `TSUNE_SLOTS` only on a machine with room for more.

Measured in this image with two jobs queued together. Each job ran two runs of 20 seconds, with a
gate between them that was approved the moment the job reached it. A merge gate run is queued in
the same way, the moment its implement run ends.

| `TSUNE_SLOTS` | The later first run waited | Each second run waited | First run's start to last run's end |
| --- | --- | --- | --- |
| 2 | 0 s | 1 s | 42 s |
| 1 | 20 s, for the other job's first run | 19 s and 21 s, for the other job's run | 81 s |

## How it works

### What the container runs

The first start runs `tsune init` in `/data`, with `listen: 0.0.0.0:7331` and
`public_url: http://localhost:7331`. The API answers 421 to a request that names any other host, and a
browser goes on to `localhost` instead. So the protection against DNS rebinding stays on. A command or
a runner with a token can also use an IP address, but not another name, such as the name of the
container.

The control plane runs as `tsune` and the runner runs as root. If either process exits on its
own, the container stops the other and exits. The restart policy then starts both again.

### Why two slots

Each job that opens a pull request takes two runs, one after the other. They are the implement
run and the [merge gate run](adr/0019-the-merge-gate-runs-as-a-run-of-its-own.md). A job holds
one slot at a time, and the runner takes queued runs in the order that they were queued. With one
slot, a job's merge gate run waits behind every run queued before it, such as another job's
implement run. With two slots, two jobs never wait on each other, so the default is 2.

### Step users

The container creates the step users when it starts: `tsune-step-1` to `tsune-step-N` for
`TSUNE_SLOTS=N`. A run takes a step user that no other running run holds, and its steps run as
that user. The runner kills every process of that user before the run starts and again when it
ends. Nothing that a run leaves behind then runs beside the next run on that user.

The runner runs as root because it starts each step as a step user, stops it and removes what it
wrote. Only root can do all three for another user. Starting a step as a step user drops every
privilege. No program in the image is setuid, so a step cannot become another user.

### What a step can reach

A step cannot:

- read `/data`, so it cannot read the configuration, the database or any token, the runner's
  token included
- read the environment of the runner or the control plane, or signal either of them
- change the factory in `/data`, from which every later run gets its files
- read or change another run that goes at the same time, its private `TMPDIR` included
- read the environment of another run, or signal or trace its processes

A step can:

- share the container's network with the other runs and the control plane, and reach any host
- reach the control plane's API on `127.0.0.1:7331`, which still asks for a token
- connect to the control plane from `127.0.0.1` and from the container's own address, so
  `TSUNE_TRUSTED_PROXIES` must name neither
  ([Trust only your proxy](remote-access.md#trust-only-your-proxy))
- see the command line of every process, and use all of the container's CPU and memory
- read a file that another run left in `/tmp`, when a tool wrote it there and not to `TMPDIR`,
  and did not make it private

### Why the sandbox is off

The default security settings of Docker stop bubblewrap. Bubblewrap needs user namespaces, which
the seccomp profile of Docker refuses. It also needs a fresh `/proc`, which the AppArmor profile
and the masked paths of Docker refuse. The table shows each set of options, measured with
Docker 29.5 on Ubuntu 24.04 (kernel 6.8, AppArmor on). The runner ran its own bubblewrap check as
UID 1000.

| `docker run` options | bubblewrap |
| --- | --- |
| none | `No permissions to create new namespace` |
| `--security-opt seccomp=unconfined` | `Failed to make / slave: Permission denied` |
| `--security-opt seccomp=unconfined --security-opt apparmor=unconfined` | `Can't mount proc on /newroot/proc: Operation not permitted` |
| `--security-opt seccomp=unconfined --security-opt systempaths=unconfined` | `Failed to make / slave: Permission denied` |
| `--security-opt seccomp=unconfined --security-opt apparmor=unconfined --security-opt systempaths=unconfined` | Works |
| `--cap-add SYS_ADMIN --security-opt apparmor=unconfined --security-opt systempaths=unconfined` | `pivot_root: Operation not permitted` |
| `--privileged` | Works |

Steps therefore run without the sandbox unless you turn it on. The separate users still keep them
away from `/data` and the runner's token.

A runner's first contact sets the strongest isolation that its token can claim. The control
plane refuses a runner that started without the sandbox and comes back with it. For that reason
you remove the token before you turn the sandbox on.

### Stop and restart

`docker stop tsune` stops the runner first, which stops its steps, and then the control plane.
With a run in progress, the stop took one second in a test. `--stop-timeout 90` leaves room
before Docker kills what is left. When the container starts again, Tsune marks a run that was in
progress as interrupted. Its job starts again from the first step.

## Limits

The runner reports isolation `none`, or `process` with the sandbox, because the container holds
the control plane and every run. Steps share the container while they run. A pipeline with
`isolation: container` or stronger does not run here. For repositories that you do not trust, or
for a team, use a [Docker runner](runners.md#add-a-docker-runner) with gVisor or a
[Kubernetes runner](runners.md#add-a-kubernetes-runner). They give each run its own container or pod.

If bubblewrap cannot run with `TSUNE_SANDBOX=true`, the runner refuses to start and the
container stops. `docker logs tsune` says why.

| Compared with | One container gains | One container gives up |
| --- | --- | --- |
| A runner on your machine | Agents cannot read your home folder or files, and Docker is the only thing to install | `login: true`, and the macOS Seatbelt sandbox does not apply |
| A Docker runner on the host | No Docker socket, and one command starts it | A fresh container for each run. Here steps share one container while they run |
| A Kubernetes runner | No cluster to run | A pod for each run, network policies and the egress proxy |
