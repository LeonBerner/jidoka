# Runners

A runner is a daemon that takes runs from the control plane and executes their steps. Add as
many runners as you need: on a laptop, a VM, a Docker host or a Kubernetes cluster. The control
plane gives a job to a runner that has the job's harnesses, its labels and its
[isolation](sandbox.md#isolation-levels). Each runner needs its own token and network access to
the control plane. It needs no inbound route.

A runner is one of three kinds, which its `runner.yaml` chooses:

- **Local runner**: each step is a process on the machine. A `runner.yaml` with no `docker:` and
  no `kubernetes:` block makes a local runner.
- **Docker runner**: each run is a fresh, hardened container on one Linux or macOS host, without
  Kubernetes.
- **Kubernetes runner**: a process in the cluster that starts one gVisor Job for each run.

The [sandbox](sandbox.md) can confine each step of a local runner to its own run. A local or Docker
runner can keep [warm workspaces](warm-workspaces.md), so that runs start with the clone and
dependencies in place.

## Add a local runner

1. On the control plane, create a token for the runner:

   ```sh
   tsune token create mac-mini --runner
   ```

2. On the machine of the runner, make the folder of Tsune. The second command hides the state from git, if
   you keep the folder in git:

   ```sh
   mkdir -p -m 700 ~/.tsune ~/.tsune/state
   echo '*' > ~/.tsune/state/.gitignore
   ```

3. Save the printed token in the file that `token_file` names, by default `~/.tsune/state/runner.token`. Make
   the file readable only by the runner's user. Paste the token after this command, and press Enter and then
   Ctrl-D:

   ```sh
   (umask 077; cat > ~/.tsune/state/runner.token)
   ```

4. Write `~/.tsune/runner.yaml`:

   ```yaml
   control_plane: http://10.0.0.5:7331
   token_file: state/runner.token
   data_directory: state/runner
   slots: 2
   labels: [macos, arm64]   # optional; target this host with runs_on
   credentials:
     - name: ANTHROPIC_API_KEY
       hosts: [api.anthropic.com]
   ```

5. Set `GH_TOKEN` to a token for the bot.
6. If the control plane has no [GitHub App](github-app.md), set `TSUNE_READ_TOKEN` to a second
   token that only reads the same repositories. The runs' agents get it in place of `GH_TOKEN`
   ([Which token an agent gets](credentials.md#which-token-an-agent-gets)).
7. Check the runner:

   ```sh
   tsune runner check --repo owner/name
   ```

   The check runs one step that reaches the repository with the runner's token.
8. Start the runner:

   ```sh
   tsune runner start
   ```

On Linux, start the runner with `deploy/systemd/tsune-runner.service`, so that the steps of a
runner that crashed stop with it.

Run a local runner under a dedicated OS account. You can also run the control plane and a runner
in [one container](docker.md), where steps never see your home folder or your logins. To confine
each step to its own run, turn on the [sandbox](sandbox.md#turn-on-the-sandbox).

## Add a Docker runner

> **Note:** No release of Tsune exists yet, so the images `ghcr.io/leonberner/tsune-runner` and
> `ghcr.io/leonberner/tsune-runner-browser` do not exist.

Until the first release, build the runner image with
`docker build --target runner -f deploy/docker/Dockerfile -t <image> .`, and name it in `image:`.

1. Create a token and save it in `token_file`, as for a local runner.
2. Add a `docker:` block to `runner.yaml`:

   ```yaml
   control_plane: http://10.0.0.5:7331
   token_file: state/runner.token
   data_directory: state/runner
   slots: 2
   credentials:
     - name: ANTHROPIC_API_KEY
       hosts: [api.anthropic.com]

   docker:
     image: ghcr.io/leonberner/tsune-runner:latest
     runtime: ""            # default vanilla Docker (runc); set "runsc" for gVisor
     network: ""            # Docker network; unset reaches what the host reaches (see Network)
     allowed_hosts: []      # the only hosts steps may reach, such as [registry.npmjs.org]; see Network
     memory: "4g"           # default container memory limit
     cpus: 2                # default CPU limit
     pids_limit: 512        # prevent fork bombs
     env: []                # more variables for steps, which can read them
     # harnesses: [claude, codex, "acp:opencode"]  # optional; probed from the image when omitted
   ```

3. Set `GH_TOKEN`, unless the control plane uses a GitHub App.
4. Set each variable that `credentials` and `env` name.
5. Check the runner:

   ```sh
   tsune runner check --repo owner/name --config runner.yaml
   ```

6. Start the runner:

   ```sh
   tsune runner start --config runner.yaml
   ```

## Run Docker steps under gVisor

Docker uses its standard OCI runtime, `runc`, by default. Use gVisor for untrusted repositories.

1. Install `runsc` and register it in `/etc/docker/daemon.json`:
   `runsc install && systemctl reload docker`.
2. Set one line in `runner.yaml`:

   ```yaml
   docker:
     image: ghcr.io/leonberner/tsune-runner:latest
     runtime: runsc
   ```

3. Run `tsune runner check` again, then restart the runner. Both commands use `docker info` to
   check that Docker reports the runtime installed before they take work.

## Limit what Docker steps reach

Do this on a cloud VM, or when steps must not reach your local network. The reasons are in
[Network](#network).

1. Create an internal Docker network, where the runner's proxy is the only way out:

   ```sh
   docker network create --internal tsune-egress
   ```

2. Name the network in `runner.yaml`, and list the hosts that steps may reach:

   ```yaml
   docker:
     image: ghcr.io/leonberner/tsune-runner:latest
     network: tsune-egress
     allowed_hosts: [registry.npmjs.org, "*.golang.org"]
   ```

3. Restart the runner.

An internal network needs a Linux host. To keep the default bridge and block only the cloud
metadata address, follow these steps instead:

1. Drop the address in Docker's `DOCKER-USER` chain, which Docker leaves to you and checks before
   its own rules:

   ```sh
   sudo iptables -I DOCKER-USER -d 169.254.169.254 -j DROP
   ```

2. Make the rule persistent with your distribution's firewall tools.

On AWS, IMDSv2 with a hop limit of 1 also keeps containers on a bridge from reading the metadata
service.

## Add a Kubernetes runner

The cluster needs a `gvisor` RuntimeClass and a CNI that enforces NetworkPolicy.

1. Write `runner.yaml`:

   ```yaml
   control_plane: http://tsune-control-plane.tsune-system.svc:7341
   token_file: /etc/tsune/token/token
   data_directory: /var/lib/tsune-runner
   slots: 4

   kubernetes:
     context: my-cluster
     namespace: tsune-runners
     image: "registry.example/runner@sha256:..."
     secret: tsune-agent
     proxy_url: http://tsune-egress:3128
     # allowed_hosts: [registry.example.com]

   # Keys of the Secret that steps never get. The egress proxy fills them in.
   credentials:
     - name: ANTHROPIC_API_KEY
       hosts: [api.anthropic.com]

   # Keys of the Secret that steps get as they are.
   env: []
   ```

2. Install the namespace, the network policies and the egress proxy:

   ```sh
   tsune kubernetes install --config runner.yaml
   ```

3. Create the one Secret. It holds a key for each name in `credentials` and `env`. It also holds
   `GH_TOKEN`, unless the control plane uses a [GitHub App](github-app.md).

   ```sh
   kubectl -n tsune-runners create secret generic tsune-agent \
     --from-literal=GH_TOKEN=... --from-literal=ANTHROPIC_API_KEY=...
   ```

4. Check the runner:

   ```sh
   tsune runner check --repo owner/name --config runner.yaml
   ```

5. Start the runner with `tsune runner start --config runner.yaml`.

The name of the Service in `control_plane` works only when the control plane has no
`server.public_url`. If it has one, use an address from
[The address of the control plane](#the-address-of-the-control-plane).

To reach more hosts, such as a [Forgejo](forgejo.md) server or a private package registry, add
them to `allowed_hosts` and run `tsune kubernetes install` again.

### Run the runner in the cluster

`deploy/kubernetes/runner-daemon` holds a Deployment, its RBAC and its `runner.yaml`. It uses the
control plane image.

1. If the control plane has a `server.public_url`, change `control_plane` in `resources.yaml`, as in
   [Give the runner an address that works](local-factory/continuous-deployment.md#give-the-runner-an-address-that-works).
2. Apply the overlay.
3. Create the Secret `tsune-github` in the namespace `tsune-system`. Its key `GH_TOKEN` has the token of the
   control plane, which does not start without this Secret.
4. When the control plane runs, make the token of the runner in its pod. The settings are not in `~/.tsune`
   there, so name the file:

   ```sh
   kubectl exec -n tsune-system deploy/tsune-control-plane -- tsune token create <name> --runner --config /var/lib/tsune/config.yaml
   ```

5. Create the other Secrets before the first use:

   | Secret | Namespace | Holds |
   | --- | --- | --- |
   | `tsune-runner-token` | `tsune-system` | `token`, the token of step 4 |
   | `tsune-agent` | `tsune-runners` | `GH_TOKEN` and a key for each name in `credentials` and `env` |

### Change the credentials of a Kubernetes runner

1. Change `credentials` in `runner.yaml`.
2. Wait until no run is active. The proxy forgets its runs and makes a new certificate when it
   restarts, and an install can restart it. The active runs then fail and say why.
3. Run `tsune kubernetes install` again. Until you do, the runner starts no run.

A new value in the Secret needs neither step. Kubernetes updates the proxy's copy within a minute
or so.

## Target hosts with labels

A label names something that a host has, such as `macos`, `gpu`, `vpc` or `k8s`.

1. Set `labels:` in the runner's `runner.yaml`:

   ```yaml
   control_plane: http://10.0.0.5:7331
   labels: [macos, arm64, xcode-16]
   ```

2. Restart the runner. If the runner already registered, an admin must first let it register
   again, as [Labels and isolation](#labels-and-isolation) says.
3. Name the labels in `runs_on:` in a pipeline in `factory/pipelines/*.yaml`. A job request in the
   API and an automation's front matter can also set `runs_on`.

A runner takes a job only when it advertises every label in the job's `runs_on` list. A job with
no `runs_on` matches any runner. The runner trims each label, makes it lowercase and drops
duplicates. A label must match `[a-z0-9][a-z0-9._-]*`.

## Runners with a browser

An agent that does frontend work takes screenshots of the screens it changes, with Playwright and
headless Chromium. The runner image has no browser. A frontend pipeline names the `browser` label
in `runs_on`, and its jobs then wait for a runner that has a browser:

```yaml
description: Run the default steps on a runner with a browser.
extends: default
runs_on: [browser]
```

Give the label only to Linux runners. Tsune never loosens the macOS Seatbelt profile so that a
browser can start in it.

### Give a Docker or Kubernetes runner a browser

1. Use `ghcr.io/leonberner/tsune-runner-browser`, the runner image with Chromium for Playwright
   and the system libraries that it needs. To build it from this repository, run
   `docker build --target runner-browser -f deploy/docker/Dockerfile .`.
2. Name the image and the label in `runner.yaml`:

   ```yaml
   labels: [browser]

   docker:
     image: ghcr.io/leonberner/tsune-runner-browser:latest
   ```

   A Kubernetes runner names the image in `kubernetes.image` instead.
3. Restart the runner.

The browsers are in `/ms-playwright`. The image sets `PLAYWRIGHT_BROWSERS_PATH=/ms-playwright`,
which reaches every step. Playwright finds them there on the container's read-only root file
system, with the run's private `HOME`.

### Give a local Linux runner a browser

A step's `HOME` is the run's own, and the sandbox hides your home, so install the browser outside
any home directory.

1. In a checkout of your repository, run `npm ci`. The next step then installs the browser of the
   repository's Playwright version.
2. Install Chromium for Playwright and its system libraries:

   ```sh
   sudo env PLAYWRIGHT_BROWSERS_PATH=/opt/ms-playwright npx playwright install --with-deps chromium
   ```

3. Set `PLAYWRIGHT_BROWSERS_PATH=/opt/ms-playwright` in the runner's environment. For
   `deploy/systemd/tsune-runner.service`, set it in `/etc/tsune/runner.env`.
4. Set `labels: [browser]` in `runner.yaml`.
5. Restart the runner. Steps get the variable, and a sandboxed step can read `/opt`.

### Use another Playwright version

Each Playwright version looks for its own Chromium build. The image has the browser of
`PLAYWRIGHT_VERSION` in `deploy/docker/Dockerfile`, which is the version that Tsune's own web app
tests with. A repository on another version fails with
`Executable doesn't exist at /ms-playwright/...`.

1. Have the step install that version's browser into the run's home first:

   ```sh
   export PLAYWRIGHT_BROWSERS_PATH="$HOME/.cache/ms-playwright"
   npx playwright install chromium
   ```

2. On a Kubernetes runner, add `cdn.playwright.dev` to `allowed_hosts`, because the download comes
   from there.

The image already has the system libraries.

### The browser's own sandbox

Under bubblewrap or in a container, Chromium starts with `--no-sandbox`, because the run's sandbox
is the boundary. Playwright passes the flag unless a test sets `chromiumSandbox: true`, so leave
that unset.

## Remove a runner

A runner that you took out of service, such as an old laptop, stays on the Runners page as not
responding.

1. Wait until the runner holds no running job.
2. Remove it on the Runners page, or with the `RemoveRunner` procedure of the
   [API contract](adr/0003-api-contract.md):

   ```sh
   curl -X POST -H "Authorization: Bearer $TSUNE_TOKEN" -H "Content-Type: application/json" \
     -d '{"name": "old-laptop"}' \
     http://127.0.0.1:7331/api/tsune.v1.RunnerService/RemoveRunner
   ```

   Removing a runner that is online or still holds a run fails with `failed_precondition`.

A removed runner that asks for work again comes back. Revoking a runner's token also removes it
from the list.

## Reference

### Runner settings

[Configuration](configuration.md#runner-runneryaml) lists every key of `runner.yaml`, with its
type and default. The keys that choose and shape a runner are:

| Key | Meaning |
| --- | --- |
| `slots` | How many jobs the runner runs at once |
| `data_directory` | Where the runner keeps its runs. Give each local runner its own |
| `labels` | The [labels](#target-hosts-with-labels) that the runner advertises |
| `acp` | The [`acp` agent](agents-and-skills.md#run-any-agent-that-speaks-acp) programs that the runner offers |
| `docker.image` | The image of each run's container |
| `docker.runtime` | The OCI runtime. Empty means `runc`, and `runsc` means gVisor |
| `docker.network` | The Docker network of each run's container. Empty means Docker's default bridge |
| `docker.allowed_hosts` | The only hosts, apart from the forge and the hosts of `credentials`, that steps may reach |
| `docker.memory` | The container's memory limit. Default `4g` |
| `docker.cpus` | The container's CPU limit. Default `2` |
| `docker.pids_limit` | The container's process limit. Default `512` |
| `docker.env` | More variables for steps, which steps can read |
| `docker.harnesses` | The harnesses of the image. The runner probes the image when this is empty |
| `kubernetes.image` | The runner image that each run's Job uses |
| `kubernetes.secret` | The one Secret that holds the forge token and the keys of `credentials` and `env` |
| `kubernetes.proxy_url` | The egress proxy that steps reach the network through |
| `kubernetes.allowed_hosts` | More hosts that the egress proxy allows |

### Docker container settings

Every Docker run starts a fresh container with these settings:

| Setting | Effect |
| --- | --- |
| `--rm` | Docker removes the container as soon as the run finishes |
| `--user` | Not root: the runner user, or `1000:1000` if the runner runs as root |
| `--read-only` | The root file system is read-only |
| `--cap-drop=ALL` and `--security-opt=no-new-privileges` | The container has no capabilities and gets none |
| `--pids-limit`, `--memory` and `--cpus` | Defaults `512`, `4g` and `2` |
| Mounts | Separate mounts for each run's workspace, control directory, home, `/tmp` and exchange. Never the home directory of the host user |
| `credentials` | A placeholder for the forge token and each [credential](credentials.md#keep-keys-out-of-steps). The values never enter the container |
| `env` | The values pass through the process environment (`-e NAME`), never on the command line or in `request.json` |

### Runners page

The Runners page has a card for every runner that asked for work. A card shows:

- where the runner runs
- its harnesses
- its kind, isolation and labels on one line, as `runner.yaml` spells them
- a box for each slot, with the job that the slot holds, or idle

The page also says how many runs wait for a free slot, and how long the oldest waited. A
runner that made no contact for 90 seconds shows as not responding. The kind shows the
sandbox or the runtime:

| Runner | Kind on the Runners page |
| --- | --- |
| Local, sandbox on macOS | `local (seatbelt)` |
| Local, sandbox on Linux | `local (bubblewrap)` |
| Docker with the default runtime | `docker` |
| Docker with `runtime: runsc` | `docker (runsc)` |

`ListRunners` in the same service as `RemoveRunner` lists every runner and the queue.

### The address of the control plane

`control_plane` in `runner.yaml` must name a host that the control plane answers to. It answers 421 to
any other name, also with a valid token.

| The control plane | What `control_plane` can name |
| --- | --- |
| Listens on loopback | `localhost`, `127.0.0.1`, `[::1]` or the host of `server.public_url` |
| Listens beyond loopback, with `server.public_url` | The name in `server.public_url`, or an IP address of the control plane, such as `http://10.0.0.5:7331`. On the same machine, also `localhost`, `127.0.0.1` or `[::1]` |
| Listens beyond loopback, with `auth.allow_token_only_public` and no `server.public_url` | Any name that reaches it, such as the name of a Kubernetes Service or of a machine on your network |

A name that only your network knows, such as `tsune.internal`, is not the name in
`server.public_url`. Use the IP address instead. Over `https://`, the certificate must cover the host
that you use.

A runner follows no redirect. So `control_plane` must be the final address, such as the one with `https`.

## How it works

### Tokens and the runner protocol

A runner connects to the control plane with the [runner protocol](runner-protocol.md). It uses one
stream when the network carries HTTP/2, and a long poll when it does not. Its log says which.

A runner's token can take runs and report on its own runs, and nothing else. It cannot sign in to
the web app or use the API. Upgrade the control plane and its runners together.

### Which jobs a runner takes

When a local runner starts, it looks for `agy`, `claude`, `codex` and `pi` on its `PATH`. It takes
only the jobs whose pipeline's agents all use a harness that it found. A job that needs
Antigravity waits for a runner that has it, and does not fail on one that does not. The runner does
not check an agent that has its own `command`. A `tsune agent <name>` call in a shell comment
does not count. After you install a harness, restart the runner so that it counts.

An [`acp` agent](agents-and-skills.md#run-any-agent-that-speaks-acp) names its program. A runner offers only the
programs that `acp:` lists, by the name that it finds on `PATH`:

```yaml
control_plane: http://10.0.0.5:7331
acp: [opencode, gemini]
```

When the runner finds `opencode`, it offers `acp:opencode` and takes the jobs whose agents run it.
It warns at start about each program that it does not find. A name is letters, digits and
`. _ -`, with no path. To add a program, install it, sign it in or set its key in `env:`, and
restart the runner.

A Docker runner probes its image at startup for `agy`, `claude`, `codex`, `pi` and each program
that `acp:` lists. It then reports the image's harnesses on the Runners page, and takes only the
jobs that its image can run. If `docker.harnesses` lists the harnesses, the runner does not probe
the image. That list names each `acp` program as `acp:<program>`, such as `acp:opencode`.
So `acp:` and `docker.harnesses` together are an error.

A Kubernetes runner takes any job whose `runs_on` labels it advertises, because its image decides
which harnesses exist. It does not take `acp:`.

### Labels and isolation

A runner's first contact with its token sets the most that it may claim: its labels and its
isolation. Later it can claim fewer labels or a weaker isolation. It can never claim a label or a
stronger isolation that its first contact did not. So a stolen runner token cannot take
runs that are meant for other runners. The control plane refuses such a runner, and its log says
why.

To give a registered runner a new label, stop the runner. An admin then removes it on the Runners
page, or regenerates its token. The runner registers again with what `runner.yaml` says now.

When no online runner can run a pipeline, Home's Needs you says which harness, label or isolation
is missing. The Runners page says what the queued runs wait for. It links the queued jobs that need
a label that no online runner has. The job's page says what the job waits for.

### What a local step gets

Each step of a local runner is a process in a private workspace, with a private home for each run.
A step gets only these variables from the runner:

- `PATH`, `LANG`, `TMPDIR` and `PLAYWRIGHT_BROWSERS_PATH` (see
  [Runners with a browser](#runners-with-a-browser))
- the variables that Tsune sets (see [What a step gets](step-reference.md#variables))
- the variables named in `env`
- a placeholder for its forge token and for each entry in
  [`credentials`](credentials.md#keep-keys-out-of-steps)

Nothing else from the runner's environment reaches a step. The runner refuses to start when a
variable in `env` or `credentials` is unset.

The runner serves a proxy on `127.0.0.1` that puts the real values in. It sets `HTTPS_PROXY`, an
empty `NO_PROXY`, and the variables that tools read certificates from: `SSL_CERT_FILE`,
`GIT_SSL_CAINFO`, `REQUESTS_CA_BUNDLE` and `NODE_EXTRA_CA_CERTS`. When the runner itself needs a
proxy or extra certificates, set those variables for the runner. Its own proxy then uses them.

With the [sandbox](sandbox.md) on, more tools go through the proxy, and it
[refuses private addresses](sandbox.md#what-the-proxy-opens). A step can still connect without the
proxy. The runner then also sets these variables:

- `HTTP_PROXY`, for plain HTTP
- `NODE_USE_ENV_PROXY=1`, for the `fetch`, `http` and `https` of a Node version that knows it. Some
  versions print a warning that this is experimental.
- `NO_PROXY` with `localhost`, `127.0.0.1`, `0.0.0.0` and `::1`, so that a step reaches a server that
  it started. The runner [leaves out one that the forge or a credential uses](sandbox.md#limits).

**Caution:** Without the sandbox, do not put a password in the runner's `HTTP_PROXY`. Each step gets
that variable as it is, unless its forge uses plain HTTP.

`HOME` is a private directory that the runner removes after the job. With `login: true` and no
sandbox, steps get the OS user's own `HOME`, `USER` and `LOGNAME` instead. A tool such as Claude
Code can then use a login made on that machine. A step without the sandbox can read that home
anyway. With the sandbox, `login: true` works as
[Logins in the sandbox](sandbox.md#logins-in-the-sandbox) says.
[Login mode](credentials.md#login-mode) lists the files, the Claude token and what a token
refresh inside a run costs.

### The data directory

When a local runner starts, it takes every run that it finds in its `data_directory` as a run that
was [lost](#when-a-runner-is-lost). So it locks the directory while it runs, and a
second runner on the same directory refuses to start. `tsune runner check` can run beside a runner,
but a runner does not start while a check runs.

### Background work of an agent

Tsune runs Claude Code with no ceiling on how long it waits for background work after the agent's
last turn (`CLAUDE_CODE_PRINT_BG_WAIT_CEILING_MS=0`). The step's `idle_timeout` and `timeout` bound
that work.

- **Subagent or workflow**: the agent can start a background subagent or workflow. A step fails
  when its agent exits after Claude Code stopped one of them, or left one running. Its log ends
  with a line such as `Stopped: background subagent "Implement the retry" did not finish`.
- **Command or monitor**: a background command or monitor left over the same way only gets a line
  in the log (`cut off: background command "…"`). Claude Code holds the run open until it ends,
  then gives the agent another turn, so the agent sees how it ended.
- **Through `claude-agent-acp`**: a background command that still runs when the turn ends stops
  with the adapter. The log names it the same way, and the step does not fail.
- **Wake-up**: an agent cannot schedule a wake-up (`ScheduleWakeup` or `CronCreate`). A pending
  one would hold its finished run open, printing nothing, until the step's `idle_timeout` stopped
  it.

### Docker runs

Step output and progress stream live to the control plane, as each step writes `events.jsonl` in
the run's mounted exchange directory. A local runner streams them the same way. When a job is
cancelled or hits the run timeout, the runner runs `docker rm -f`, so no orphan container remains.

When `runtime` is unset on Linux, the runner logs a note at startup. The note says that `runc` is
active and that `runtime: runsc` is available for untrusted repositories.

### Network

With `network` unset, each container joins Docker's default bridge and reaches whatever the host
reaches. That is the internet, the host's local network and, on a cloud VM, the metadata address
`169.254.169.254`, which can hand out the VM's own credentials. The runner warns at startup when
`network` is unset. To change this, see
[Limit what Docker steps reach](#limit-what-docker-steps-reach).

The runner serves a proxy that steps reach HTTPS hosts through, and that fills in their
[credentials](credentials.md#keep-keys-out-of-steps). On Linux the proxy listens on the gateway of
the container's network. So the runner must run on the machine that Docker runs on,
outside a container. The host's firewall must let the network reach the proxy.

On macOS, containers reach the proxy through `host.docker.internal`. The proxy refuses internal
addresses, the metadata address included. It allows a credential's hosts, the forge and what
`allowed_hosts` names.

A container on a bridge with a way out can go around the proxy. On an internal network the proxy is
the only way out. The forge and the hosts of `credentials` are always allowed. With no
`allowed_hosts`, steps reach any public HTTPS host. Without an internal network, `allowed_hosts`
binds only the tools that use the proxy, and the runner warns. On macOS the containers of an
internal network cannot reach the runner, so the runner refuses to start.

### Kubernetes runs

The Kubernetes runner starts one gVisor Job for each run, and streams the run's activity while it
runs. The egress proxy waits until it holds every key in `credentials`, and it holds `GH_TOKEN` too.
Steps get the keys in `env`, and a [placeholder](credentials.md#keep-keys-out-of-steps) for the
forge token and each credential. The proxy fills in the placeholders for that run alone. A key of
the Secret that `runner.yaml` does not name reaches nothing.

The egress proxy allows the model providers, the common package registries and GitHub's hosts:
`github.com`, `api.github.com`, `codeload.github.com` and `uploads.github.com`. The runner
registers each run with the proxy through `kubectl exec` into the proxy's Pod, so its role needs
`pods/exec` there, as `deploy/kubernetes/runner-daemon` grants.

Before each run, the runner checks that the Secret exists, and asks only for its name.

### When a runner is lost

A run has a lease of 10 minutes, which the runner renews every 30 seconds. If a runner dies and
does not come back, the lease expires. The control plane marks the run interrupted, and the job
starts again from the first step on any runner. The old steps can then overlap with the new run.
Git rejects the push from whichever falls behind, and the work that was not pushed is lost.

A local runner that starts again does not wait for the lease. Before it takes a run, it looks in
its `data_directory` for the runs that it lost. For each one, it does these things in order:

1. It stops the processes that the run left. Each step's processes carry a random marker, which the
   runner writes to `runs/<run id>/process-owners` before the step starts. The runner stops the
   processes with a recorded marker, the rest of their process groups and everything they started.
2. It tells the control plane that the run is lost. The control plane marks the run interrupted at
   once, and the job starts again as the `runner_lost` [retry policy](pipelines.md#retries) says.
3. It removes the run's files.

The runner logs one line for each lost run. It can fail to confirm that the processes stopped, or
fail to reach the control plane. It then keeps the run's files and tries again the next time it
starts.
The lease then decides when the job runs again.

## Limits

- **Login mode**: Docker runners do not support `login: true`, and Kubernetes runners have no
  `login` option.
- **Kubernetes Secret**: Kubernetes cannot grant a read of a Secret's name alone. So
  the runner's role can `get` the Secret, and a Job that the runner creates could mount it anyway.
  Treat the runner's service account as able to read the Secret.
- **Kubernetes DNS**: the egress proxy is not the only way out. The `agent-isolation` NetworkPolicy
  also lets a step query the cluster's DNS: `kube-dns`, and a node-local cache at `169.254.20.10`.
  The DNS looks up any name on the internet for the step. A step can carry data out in the names it
  looks up. So DNS is a path out of the cluster for whatever a run can read.
- **Closing the DNS path**: steps need DNS only to find the proxy. To close the path, let the
  cluster's resolver answer the agent namespace only for the cluster's own names. You can also
  watch the queries from that namespace.
- **Lost processes**: a process that removes the marker from its environment can escape the
  cleanup of a lost run. On macOS the runner also misses a step that runs only programs that come
  with the system, such as `/bin/sleep`. macOS hides the environment of those programs. To stop
  everything, use [step users](sandbox.md#run-steps-as-another-user) or the systemd unit on Linux.
- **Isolation on trust**: the control plane takes the isolation and the labels that a runner
  reports on trust. See [Isolation levels](sandbox.md#isolation-levels).
