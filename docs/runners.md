# Runners

A runner takes jobs from the control plane and runs their steps. Add as many as you like. The
control plane matches a job to a runner by what the runner reports: its harnesses, its labels
and its [isolation](#isolation). Each runner needs its own
token and network access to the control plane. It needs no inbound route.

```sh
jidoka token create mac-mini --runner
```

A runner connects to the control plane with the [runner protocol](runner-protocol.md): one
stream when the network carries HTTP/2, and a long poll when it does not. Its log says which.

A runner's token can take runs and report on its own runs, and nothing else. It cannot sign
in to the web app or use the API. Save the printed token in the file `token_file` names, readable only by the runner's user.

Upgrade the control plane and runners together.

## Local runner

Each step is a process on that machine, in a private workspace, with a private home for each
run and an environment built from an allowlist. Use a dedicated OS account, or run the control
plane and a runner in [one container](docker.md), where steps never see your home folder or logins. You can also
confine each step to its own run with the [sandbox](#sandboxing-local-runs), which uses
Seatbelt on macOS and bubblewrap on Linux.

```yaml
control_plane: http://10.0.0.5:7331
token_file: .jidoka/runner.token
data_directory: .jidoka/runner
slots: 2
labels: [macos, arm64]   # optional; target this host with runs_on
credentials:
  - name: ANTHROPIC_API_KEY
    hosts: [api.anthropic.com]
```

`slots` is how many jobs it runs at once. Set `GH_TOKEN` to a token for the bot, and, unless the
control plane has a [GitHub App](github-app.md), `JIDOKA_READ_TOKEN` to a second one that only reads
the same repositories, which the runs' agents get in its place
([Which token an agent gets](credentials.md#which-token-an-agent-gets)). Then:

```sh
jidoka runner check --repo owner/name
```

```sh
jidoka runner start
```

`runner check` runs one step that reaches the repository with the runner's token. On Linux,
use `deploy/systemd/jidoka-runner.service` so that a crashed runner's steps stop with it.

Give each local runner a `data_directory` of its own. A runner takes every run it finds there
when it starts for one that was [lost](#when-a-runner-is-lost), so it locks the directory while it
runs, and a second runner on the same one refuses to start. `runner check` can run beside a
runner, but a runner does not start while a check is running.

### What steps can use

A step gets `PATH`, `LANG`, `TMPDIR`, `PLAYWRIGHT_BROWSERS_PATH`
(see [Runners with a browser](#runners-with-a-browser)), the variables
Jidoka sets (see [Factory files](factory.md#what-a-step-gets)), the variables named in
`env`, and a placeholder for its forge token and for each entry in
[`credentials`](credentials.md#keep-keys-out-of-steps). Nothing else from the runner's environment
reaches a step. The runner refuses to start when a variable in `env` or `credentials` is unset.

The runner serves a proxy on `127.0.0.1` that puts the real values in. It sets `HTTPS_PROXY`, an
empty `NO_PROXY`, and the variables tools read certificates from: `SSL_CERT_FILE`,
`GIT_SSL_CAINFO`, `REQUESTS_CA_BUNDLE` and `NODE_EXTRA_CA_CERTS`. When the runner itself needs a
proxy or extra certificates, set those variables for the runner, and its own proxy uses them.

`HOME` is a private directory that is removed after the job. With `login: true` and no
sandbox, steps get the OS user's own `HOME`, `USER` and `LOGNAME` instead, so a tool such as
Claude Code can use a login made on that machine. A step without the sandbox can read that
home anyway. With `login: true` and the sandbox, the step keeps its private `HOME`, and the
runner first copies the Codex and Pi login files, and any paths you list under `login.copy`,
from the user's home into it. It copies contents only, refuses symbolic links and never copies
anything back. Claude Code and Antigravity keep their logins in the keychain, so give them a
token in `credentials`. See [Login mode](credentials.md#login-mode) for the files, the Claude token
and what a token refresh inside a run costs.

### Sandboxing local runs

A local runner can run every step in a sandbox. On macOS it uses a Seatbelt profile through
`/usr/bin/sandbox-exec`. On Linux it uses bubblewrap, the `bwrap` it finds on its `PATH` when
it starts. The sandbox is off by default. Turn it on in `runner.yaml`:

```yaml
control_plane: http://10.0.0.5:7331
token_file: .jidoka/runner.token
data_directory: .jidoka/runner
slots: 2
credentials:
  - name: ANTHROPIC_API_KEY
    hosts: [api.anthropic.com]

sandbox:
  enabled: true
  read: []    # extra paths steps may read
  write: []   # extra paths steps may read and write
```

The sandbox wraps the whole step: its `sh -c` process and every process the step starts. The
git that the runner runs on the workspace to save or restore a checkpoint runs inside the same
sandbox.

A sandboxed step can read:

- the system. On macOS, that is `/bin`, `/sbin`, `/usr`, `/System`, `/Library`, `/opt`,
  `/private/etc`, `/private/var/db` and `/dev`. On Linux, it is `/usr`, `/bin`, `/sbin`, the
  `/lib` directories, `/etc` and `/opt`.
- the file `/etc/resolv.conf` links to, so DNS works
- every directory on its `PATH`, and the install directory of each program linked from one,
  except a directory that contains your home directory, the run, or the runner's token or data
- the `jidoka` binary, and on macOS the active Xcode or Command Line Tools directory
- the paths in `sandbox.read`

A sandboxed step can read and write:

- its own run: the workspace, the control directory, the private `HOME` and a private
  `TMPDIR`
- the paths in `sandbox.write`

The step cannot change `bin/`, `agents/`, `prompts/`, `scripts/`, `skills/` and `certificates/` in the control
directory. A step that could change them could stand in for `jidoka merge`, or tell a later agent
what to do.

A sandboxed step cannot read:

- your home directory, other than its directories on `PATH` and the paths in `sandbox.read`
  and `sandbox.write`
- other runs, and the rest of the runner's `data_directory`
- the runner's token file, and each `file` in `credentials`
- the sockets and state of Docker Desktop, OrbStack, Colima, Lima, Rancher Desktop and Podman,
  and on Linux of Docker, containerd and Podman under `/run`, even when `sandbox.read` or
  `sandbox.write` covers them. A step that reached one could start a container outside the
  sandbox.

A step can reach any host over IP, including services that listen on the host's `localhost`.
On macOS it can reach no Unix socket outside its run and its `sandbox.write` paths, except the
DNS responder, so a local tmux server, ssh agent or gpg agent stays out of reach. On Linux it
can reach a Unix socket at any path it can see, the paths in `sandbox.read` included, so keep
an agent's socket out of them. A Linux step also shares the host's network, so it can reach
an abstract Unix socket, which has no path, such as an X server's. See
[Security](../SECURITY.md#trust-model) for what the sandbox does not stop.

Paths in `sandbox.read` and `sandbox.write` can start with `~`. Relative paths are read from
the directory of `runner.yaml`. A path does not have to exist when the runner starts. On Linux,
a step sees it only if it exists when the step starts. The runner resolves symlinks when it
loads the file, so on macOS `/tmp` becomes `/private/tmp`.

The Runners page shows a sandboxed runner as `local (seatbelt)` on macOS and as
`local (bubblewrap)` on Linux.

#### How a step sees the sandbox on Linux

A step under bubblewrap starts on an empty root that holds only what it may read or write.
A path it may not read is missing, so a tool reports `No such file or directory`. A path it may
only read is on a `Read-only file system`. A denied file or directory inside a path it may read
looks empty. A path is denied only if it exists when the step starts.

The step has its own process namespace. It sees only its own processes, and when the runner
stops it, every process in the namespace stops too, including one that detached.

#### What bubblewrap needs on Linux

Install the `bubblewrap` package, for example with `apt-get install bubblewrap`. bwrap then
needs unprivileged user namespaces:

- Debian turns them off when `kernel.unprivileged_userns_clone` is `0`. Set it to `1`.
- Ubuntu 23.10 and later set `kernel.apparmor_restrict_unprivileged_userns` to `1`, which
  allows them only to a program whose AppArmor profile permits them. Ubuntu 24.04 ships no
  such profile for bwrap. Add one in `/etc/apparmor.d/bwrap`, then load it with
  `apparmor_parser -r /etc/apparmor.d/bwrap`:

  ```text
  abi <abi/4.0>,
  include <tunables/global>

  profile bwrap /usr/bin/bwrap flags=(unconfined) {
    userns,
    include if exists <local/bwrap>
  }
  ```

bwrap also mounts a fresh `/proc` for each step. It cannot when parts of the runner's own
`/proc` are covered, as they are in an unprivileged container or under systemd's
`ProtectKernelTunables`, `ProtectKernelLogs` or `ProtectHostname`.
`deploy/systemd/jidoka-runner.service` leaves all three out. A runner under a unit of your own
needs them off too.

#### With `login: true`

The sandbox is the same with and without `login: true`. The runner copies the logins into the
run's private `HOME` before the first step, outside the sandbox, so a step reads them there
and still cannot read or write anything in your real home: not `~/.claude/settings.json`,
`~/.claude.json`, `~/.ssh`, `~/.aws` or `~/Library/Keychains`. What is copied, and what a
token refresh inside a run costs, is in [Login mode](credentials.md#login-mode). Claude Code
needs `CLAUDE_CODE_OAUTH_TOKEN` or `ANTHROPIC_API_KEY` in `credentials`, because a step with a
private `HOME` does not find your keychain login.

#### What the sandbox cannot be combined with

The runner rejects `runner.yaml` when the sandbox is enabled together with any of these:

- a `docker:` or `kubernetes:` block. Those runners isolate steps in containers or pods.
- a host that is not macOS or Linux.

#### The startup check

`jidoka runner check` and `jidoka runner start` run a trivial command in the sandbox before
they take any work. If it fails, the runner refuses to start, with the reason. It never runs
steps unsandboxed instead.

- On macOS, the check fails when the runner already runs inside another sandbox, because
  Seatbelt profiles do not nest. Start the runner from an ordinary terminal.
- On Linux, the check fails when `bwrap` is not on the runner's `PATH`, when user namespaces
  are blocked, or when bwrap cannot mount `/proc`. The message includes bwrap's own error. See
  [What bubblewrap needs on Linux](#what-bubblewrap-needs-on-linux).

To run steps without the sandbox instead, set `sandbox.enabled: false`.

Jidoka runs Claude Code with no ceiling on how long it waits for background work after the
agent's last turn (`CLAUDE_CODE_PRINT_BG_WAIT_CEILING_MS=0`), so the step's `idle_timeout` and
`timeout` bound that work. A step fails when its agent exits after Claude Code stopped a
background subagent or workflow the agent started, or left one running, and its log ends with a
line such as `Stopped: background subagent "Implement the retry" did not finish`. A background
command or monitor left over the same way only gets a line in the log
(`cut off: background command "…"`): Claude Code holds the run open until it ends and then
gives the agent another turn, so the agent has seen how it ended. Through `claude-agent-acp`,
a background command still running when the turn ends stops with the adapter, and the log names
it the same way, without failing the step. An agent cannot schedule a wake-up
(`ScheduleWakeup` or `CronCreate`): a pending one would hold its finished run open, printing
nothing, until the step's `idle_timeout` stopped it.

Jidoka starts Claude Code, Codex and Antigravity with their own permission checks and
sandboxes off. With `sandbox.enabled: true`, the Jidoka sandbox is the one sandbox around the
agent. On macOS an agent's own sandbox could not run inside it anyway, because Seatbelt
profiles do not nest.

#### Reading denials on macOS

When a step fails or times out on macOS, the runner appends what the sandbox denied to that
step's output:

```text
jidoka: sandbox denied 2 operations during this step:
  file-read-data /Users/me/.npmrc (node)
  file-write-create /Users/me/.cache/tool/index (tool)
Allow paths with sandbox.read / sandbox.write in runner.yaml.
```

File denials come first, because `sandbox.read` and `sandbox.write` can allow them. Every
sandboxed process is also denied a few harmless system lookups, which come after the file
denials. The block names at most 17 denials and counts the rest.

macOS reports Seatbelt denials only to a live log stream, not to `log show`. If the runner
cannot read the stream, the block gives the exact `log stream` command for the step instead.
Run that command, then run the job again. To watch every sandboxed step on the runner, run:

```sh
log stream --style compact --predicate 'senderImagePath ENDSWITH "/Sandbox" AND eventMessage CONTAINS "jidoka-"'
```

On Linux there is no such block. The step's own error names the path that was missing or
read-only.

#### Sharing caches between runs

Each run has a private `HOME`, so every run downloads its Go modules and npm packages again.
To share a cache, add its directory to `sandbox.write` and point the tool at it through `env`:

```yaml
env: [GOMODCACHE, npm_config_cache, XDG_CACHE_HOME]

sandbox:
  enabled: true
  write: [~/go/pkg/mod, ~/.npm, ~/.cache]
```

```sh
export GOMODCACHE=~/go/pkg/mod npm_config_cache=~/.npm XDG_CACHE_HOME=~/.cache
```

A cache in `sandbox.write` is shared by every run. A step in one run can then change what a
step in a later run builds with. Share a cache only between runs you trust equally. A path in
`sandbox.read` exposes the cache without that risk, but most tools fail when they cannot write
their cache. On Linux, create the cache directories before you start the runner.

A [warm workspace](#warm-workspaces) gives each run its own copy of a project's dependencies
instead, so no run can change what a later run builds with.

### Running steps as another user

On Linux, a local runner that runs as root can give each of the runs it holds at once an OS
user of its own, and start the run's steps as that user. Name a user without privileges for
each slot in `runner.yaml`:

```yaml
slots: 2
step_users: [jidoka-step-1, jidoka-step-2]
```

The runner looks the users up when it starts. It refuses to start when `step_users` names
fewer users than `slots`, names a user twice, or names two users with the same UID. It also
refuses when a user does not exist, when a user is root, or when the runner does not run as
root. Only root can start a process as another user, and the kernel then clears every
capability, so a step keeps none.

A run takes a user that no other running run holds, and gives it back when it ends. Its steps
run as that user, with its primary group and no other groups. So does the git the runner runs
on the run's workspace. The user owns its run's workspace, control directory, private home and
private `TMPDIR`, and nothing else the runner writes. Every user can read and write `/tmp`, so
without the sandbox the runner points `TMPDIR` at a directory in the run, as the sandbox does.
The runner makes `data_directory` and `data_directory/work` mode `0711`, so a user can reach
its own run but cannot list the others. Every directory above `data_directory` must let each
user pass through, or the runner refuses to start.

Before a run's first step, the runner kills every process of the run's user and waits until
none is left. It does the same again when the run ends, before it removes the run's directory.
So a process that a step detached does not outlive its run, and a process that a crashed
runner left behind is gone before the next run starts. If a process of the user is still
running after the kill, the run fails and does not start beside it. Name users that nothing
else on the machine uses, because the runner kills every process they run.

A step that runs as another user cannot read what the runner keeps to its own user: the
runner's token, its data, the control plane's files and the logins in the runner's home. Keep
`token_file` readable only by the runner's user. `step_users` cannot be combined with `login`,
because a step that runs as another user cannot use the runner user's logins.

Two runs that go at the same time run as two users. A step in one run cannot:

- read or change the other run's workspace;
- read the environment of the other run's processes, with its forge token and the values of
  `env`;
- signal or trace the other run's processes.

It does not stop everything:

- A step shares the machine's network with every other run. It can reach any service that
  listens on the machine, such as a control plane's API on `127.0.0.1`, which still asks for
  a token.
- A step can read whatever its user can read on the machine, and the command line of every
  process.
- Without the sandbox, a tool that writes to `/tmp` itself rather than to `TMPDIR` leaves files
  there that outlive the run, and other runs can read them unless the tool makes them private.

With `sandbox.enabled: true` as well, bwrap runs as each run's user and confines each step to
its own run. The startup check then runs bwrap as each step user, so it fails when one of them
cannot make user namespaces, even where root can. The sandbox leaves out any path to read that
the run's user cannot reach.

[One container](docker.md) runs a local runner this way, with a step user for each slot.

### Which jobs a runner takes

When a local runner starts, it looks for `agy`, `claude`, `codex` and `pi` on its `PATH`.
It takes only jobs whose pipeline's agents all use a harness it found, so a job that needs
Antigravity waits for a runner that has it instead of failing on one that doesn't. An agent
with its own `command` is not checked. Install a harness and restart the runner for it to
count.

An [`acp` agent](factory.md#any-agent-that-speaks-acp) names its program, and a runner offers
only the programs `acp:` lists, by the name it finds on `PATH`:

```yaml
control_plane: http://10.0.0.5:7331
acp: [opencode, gemini]
```

The runner offers `acp:opencode` when it finds `opencode`, takes the jobs whose agents run it,
and warns at start about each program it does not find. A name is letters, digits and `. _ -`,
with no path. Install the program, sign it in or set its key in `env:`, and restart the runner.

A Docker runner probes its image at startup for `agy`, `claude`, `codex`, `pi` and each
program `acp:` lists (unless `docker.harnesses` lists them explicitly, with each program as
`acp:<program>`, such as `acp:opencode`), so it reports the image's harnesses on the Runners
page and only takes jobs its image can run. `acp:` and `docker.harnesses` together are an
error, since a runner with `docker.harnesses` does not probe its image.

A Kubernetes runner takes any job whose `runs_on` labels it advertises, because its image decides which harnesses exist.
So does an E2B runner. Neither takes `acp:`.

### Targeting hosts with labels

Set `labels:` in `runner.yaml` to advertise host capabilities such as `macos`, `gpu`, `vpc`, or `k8s`. Labels are trimmed, lowercased, deduplicated, and validated to `[a-z0-9][a-z0-9._-]*`.

```yaml
control_plane: http://10.0.0.5:7331
labels: [macos, arm64, xcode-16]
```

A pipeline (via `runs_on:` in `factory/pipelines/*.yaml`) or a job/automation request (via `runs_on` in the API or automation front matter) can require one or more labels. A runner claims a job only when it advertises **every** label in the job's `runs_on` list. Jobs with no `runs_on` match any runner.

A runner's first contact with its token sets the most it may claim: its labels and its
[isolation](#isolation). Later it may claim fewer labels or weaker isolation, but never a label
or a stronger isolation its first contact did not, so a stolen runner token cannot take runs
meant for other runners. The control plane refuses such a runner, and its log says why. To give
a runner a new label, an admin removes it on the Runners page once it has stopped, or
regenerates its token, and it registers again with what `runner.yaml` says now.

Each runner's card on the Runners page shows its harnesses, and its kind, isolation and labels on one line, as
`runner.yaml` spells them. When no online runner can run a pipeline, Home's Needs you says which harness, label or
[isolation](#isolation) is missing. The Runners page says what queued runs wait for and links the queued jobs that need a
label no online runner has, and the job's page says what it waits for. A
`jidoka agent <name>` call in a shell comment does not count.

## Docker runner

Run each job in an ephemeral, hardened container on a single Linux or macOS host, without
Kubernetes. Add a `docker:` block to `runner.yaml` (leaving out `docker:`, `kubernetes:` and
`e2b:` keeps the bare-metal local runner unchanged).

```yaml
control_plane: http://10.0.0.5:7331
token_file: .jidoka/runner.token
data_directory: .jidoka/runner
slots: 2
credentials:
  - name: ANTHROPIC_API_KEY
    hosts: [api.anthropic.com]

docker:
  image: ghcr.io/leonberner/jidoka-runner:latest
  runtime: ""            # default vanilla Docker (runc); set "runsc" for gVisor
  network: ""            # Docker network; unset reaches what the host reaches (see Network)
  allowed_hosts: []      # the only hosts steps may reach, such as [registry.npmjs.org]; see Network
  memory: "4g"           # default container memory limit
  cpus: 2                # default CPU limit
  pids_limit: 512        # prevent fork bombs
  env: []                # more variables for steps, which can read them
  # harnesses: [claude, codex, "acp:opencode"]  # optional; probed from the image when omitted
```

### Hardened defaults

Every Docker run starts a fresh container with:

- `--rm` so containers are removed as soon as the run finishes
- non-root `--user` matching the runner user (or `1000:1000` if started as root)
- `--read-only` root filesystem
- `--cap-drop=ALL` and `--security-opt=no-new-privileges`
- `--pids-limit` (default `512`), `--memory` (default `4g`), and `--cpus` (default `2`)
- isolated per-run mounts for workspace, control directory, home, `/tmp`, and exchange (never
  mounting the host user's home directory)
- placeholders for the forge token and [`credentials`](credentials.md#keep-keys-out-of-steps), whose
  values never enter the container
- the values of `env` passed through process environment (`-e NAME`), never on the command line or
  in `request.json`

Step output and progress stream live to the control plane as `events.jsonl` is written inside
the run's mounted exchange directory, just like the local runner. Cancelling a job or hitting
the run timeout runs `docker rm -f` so no orphan container remains.

Docker runners do not support `login: true`.

### 1-line gVisor upgrade (`runtime: runsc`)

By default, Docker uses its standard OCI runtime (`runc`). On Linux, Jidoka logs a note at
startup when `runtime` is unset to remind operators that `runc` is active and `runtime: runsc`
is available for untrusted repositories.

To run containers under gVisor:

1. Install `runsc` and register it in `/etc/docker/daemon.json` (`runsc install && systemctl reload docker`).
2. Set one line in `runner.yaml`:

   ```yaml
   docker:
     image: ghcr.io/leonberner/jidoka-runner:latest
     runtime: runsc
   ```

`jidoka runner check` and `jidoka runner start` verify via `docker info` that Docker
reports the configured runtime installed before taking work, and report `docker (runsc)` on
the Runners page (or `docker` with the default runtime).

### Checking and starting

Set `GH_TOKEN` (unless the control plane uses a GitHub App) and any variables listed in
`credentials` and `env`, then run:

```sh
jidoka runner check --repo owner/name --config runner.yaml
```

```sh
jidoka runner start --config runner.yaml
```

### Network

With `network` unset, each container joins Docker's default bridge and reaches whatever the host
reaches: the internet, the host's local network and, on a cloud VM, the metadata address
`169.254.169.254`, which can hand out the VM's own credentials. The runner warns at startup when
`network` is unset.

The runner serves a proxy that steps reach HTTPS hosts through, and that fills in their
[credentials](credentials.md#keep-keys-out-of-steps). On Linux it listens on the gateway of the
container's network, so the runner has to run on the machine Docker runs on, outside a container,
and the host's firewall must let the network reach it. On macOS, containers reach it through
`host.docker.internal`. The proxy refuses internal addresses, the metadata address included, apart
from a credential's hosts, the forge and what `allowed_hosts` names.

A container on a bridge with a way out can go around the proxy. To restrict outbound traffic, use an
internal network, where the proxy is the only way out, and list what steps may reach:

```sh
docker network create --internal jidoka-egress
```

```yaml
docker:
  image: ghcr.io/leonberner/jidoka-runner:latest
  network: jidoka-egress
  allowed_hosts: [registry.npmjs.org, "*.golang.org"]
```

The forge and the hosts of `credentials` are always allowed. With no `allowed_hosts`, steps reach any
public HTTPS host. Without an internal network, `allowed_hosts` binds only tools that use the proxy,
and the runner warns. An internal network needs a Linux host: on macOS its containers cannot reach
the runner, and it refuses to start.

To keep the default bridge but block the metadata address, drop it in Docker's `DOCKER-USER`
chain, which Docker leaves to you and checks before its own rules:

```sh
sudo iptables -I DOCKER-USER -d 169.254.169.254 -j DROP
```

Make the rule persistent with your distribution's firewall tooling. On AWS, requiring IMDSv2 with
a hop limit of 1 also keeps containers on a bridge from reading the metadata service.

## Warm workspaces

A runner can keep each project's warm workspace: the workspace and home that the project's setup
left at the default branch. Each later run of the project starts from a copy of it, with the clone
and the installed dependencies in place. `jidoka checkout` then fetches instead of cloning, and
the agent's first install finds everything there. Turn it on in `runner.yaml`:

```yaml
warm_workspaces: true
```

It is off by default, because a warm workspace takes as much disk as the project's clone and
dependencies. A local or Docker runner keeps one for each project in `data_directory/warm/`, and
`jidoka runner check` prints how much they take. A Kubernetes runner keeps them
[as images](#warm-workspaces-on-kubernetes), and an E2B runner
[as snapshots](#warm-workspaces-on-e2b).

A project declares its setup in `.jidoka/setup.yaml` on its default branch:

```yaml
run: |
  npm ci
  go mod download
key: [package-lock.json, go.sum]
```

When the setup file or a file in `key` changes on the default branch, the next run builds a new
warm workspace, and the runner removes the project's old one.

An [eval job](configuration.md#trying-a-factory-change-on-past-jobs)'s runs start empty, without
the warm workspace: it is built at the default branch's tip, which may hold the change the job it
replays made.

### How a runner builds a warm workspace

A run that comes with a key the runner keeps nothing for builds the warm workspace before its
first step:

1. The runner clones the repository at the default branch's tip with the run's token, as
   `jidoka checkout` does.
2. It runs the setup in the workspace, in the run's own isolation. A local runner runs it in the
   run's sandbox and as its step user. A Docker runner runs it in a container of its image, with
   the same hardening as a run's. The setup gets no forge token and none of the variables in
   `env`.
3. It checks what the setup left. `git status` must show nothing, so add what the setup makes,
   such as `node_modules/`, to `.gitignore`. No file may hold the run's token or the value of a
   variable in `env`.

Two runs that need the same new warm workspace at once build it once. The second run waits for
the build and starts from a copy of it.

A run never fails because of its warm workspace. When the setup fails, or what it left does not
pass the checks, the runner keeps nothing and the run starts with an empty workspace. The first
step's output starts with a line that says how the run started:

```text
Warm workspace 3f2a91c from main@1a2b3c4 (built in 2m10s)
Warm workspace 3f2a91c from main@1a2b3c4 (kept from an earlier run)
No warm workspace 3f2a91c: the setup left changes git does not ignore, such as dist/app.js. Add what it makes to .gitignore. The run starts empty.
```

### What a run gets

Each run gets its own copy of the warm workspace and its home. The runner copies with `cp -c` on
macOS and `cp --reflink=auto` on Linux. On a file system that can clone files, such as APFS, Btrfs
or XFS, a copy shares the warm workspace's blocks until a run changes a file. What a run changes
never reaches the warm workspace or a later run, and no step ever gets the warm workspace itself.

A Docker runner keeps the warm workspaces of each image apart, by the image's name and ID. After
you change the image, the runner builds again, and removes the old image's warm workspaces when it
next starts. A local runner keeps one set. After you upgrade a tool the setup uses, such as
Node.js, remove `data_directory/warm/` so that the next runs build again.

### Warm workspaces on Kubernetes

A Kubernetes runner keeps a warm workspace as an image, since its Jobs share no disk and every
cluster can pull one. Name a repository for them:

```yaml
warm_workspaces: true
kubernetes:
  warm_repository: registry.example.com/jidoka-warm
  volume_size: 4Gi
```

1. The runner creates a Job for the setup, under gVisor and behind the egress proxy as a run's is.
   One container clones the repository through the egress proxy, which holds the run's token, or
   `GH_TOKEN` from the Secret. The setup runs in the next container, which gets neither the token
   nor anything of `env` or `credentials`.
2. The runner reads what the setup left out of the Pod and pushes it as it reads: the runner image
   with one more layer. It stores none of it on its own disk.
3. A run's Pod first runs that image in a container that copies the workspace and home into the
   run's own volumes, before the Pod gets its request or any key of the Secret. The other containers run the runner
   image as always.

The runner needs to pull and push in `warm_repository` and to pull the runner image. It signs in as
`docker` does, from `config.json` in `DOCKER_CONFIG` or `~/.docker`. For a runner in the cluster,
mount a Secret that holds one and set `DOCKER_CONFIG` to its directory. The nodes need to pull from
the repository, as they pull the runner image. Use a repository in the same registry as the runner
image if you can: the registry then shares the runner image's layers, and the runner does not copy
them.

`volume_size` limits the workspace and the home each, to 2 GiB unless you set it. Raise it when a
project's dependencies need more. A setup that outgrows it leaves the run cold.

The image's tag is a hash of the runner image and the key, so a new runner image or a new key
builds again. Runners that share a repository and a runner image share what they built. The runner
deletes no image, so set a retention rule on the repository. A run whose image is gone, or that its
node cannot pull, starts cold. Runs go to nodes of the architecture the setup ran on.

Keep `warm_repository` private and let only the runner push to it. An image holds the project's
source, and a run starts from whatever the tag holds.

Jidoka has not yet built or pulled a warm workspace's image on a real cluster.

### Warm workspaces on E2B

An E2B runner keeps a warm workspace as an E2B
[snapshot](https://docs.e2b.dev/sandbox/snapshots), since its runs share no disk with it:

1. The runner creates a sandbox for the setup from `template`, with the same `allowed_hosts` as a
   run's. One process clones the repository with the run's token and ends. The next runs the
   setup without the token. Nothing in `env` enters this sandbox.
2. It checks that the clone holds no token and that `git status` shows nothing after the setup.
3. It takes a snapshot of the sandbox's disk and kills the sandbox. The snapshot never holds the
   sandbox's memory, where the token was. If E2B cannot take a snapshot of the disk alone for
   your team, runs start cold and say so.
4. Each run gets a new sandbox created from the snapshot. The snapshot holds the whole disk, so
   what the setup wrote outside the workspace and home, such as in `/tmp`, is there too.

The template needs envd 0.5.0 or later and a `jidoka` of the runner's version.
`data_directory/e2b-warm.json` names the snapshot of each project. A new key or a new `template`
builds again, and the runner deletes the old snapshot once no run goes from it. After you rebuild a template under the same
name, stop the runner, remove that file and start it again.

E2B keeps a snapshot until someone deletes it. When the runner starts, it deletes each of its own
snapshots that the file does not name, or all of them without `warm_workspaces`. Before you
retire a runner or move it to another host or `data_directory`, start it once without
`warm_workspaces`. If someone deletes a snapshot the runner uses, the next run starts cold and the
one after it builds again.

Jidoka has not yet taken a snapshot on real E2B. The calls follow E2B's API description and its
SDK.

## Kubernetes runner

The runner is a process in the cluster that starts one gVisor Job per run, streaming
activity while it runs.

```yaml
control_plane: http://jidoka-control-plane.jidoka-system.svc:7341
token_file: /etc/jidoka/token/token
data_directory: /var/lib/jidoka-runner
slots: 4

kubernetes:
  context: my-cluster
  namespace: jidoka-runners
  image: "registry.example/runner@sha256:..."
  secret: jidoka-agent
  proxy_url: http://jidoka-egress:3128
  # allowed_hosts: [registry.example.com]

# Keys of the Secret that steps never get. The egress proxy fills them in.
credentials:
  - name: ANTHROPIC_API_KEY
    hosts: [api.anthropic.com]

# Keys of the Secret that steps get as they are.
env: []
```

The cluster needs a `gvisor` RuntimeClass and a CNI that enforces NetworkPolicy.

1.  Install the namespace, network policies and egress proxy:

    ```sh
    jidoka kubernetes install --config runner.yaml
    ```

2.  Create the one Secret. It holds `GH_TOKEN`, unless the control plane uses a
    [GitHub App](github-app.md), and a key for each name in `credentials` and `env`. The egress
    proxy waits until it holds every key in `credentials`, and holds `GH_TOKEN` too. Steps get the
    keys in `env`, and a [placeholder](credentials.md#keep-keys-out-of-steps) for the forge token and
    each credential, which the proxy fills in for that run alone. A key that `runner.yaml` does not
    name reaches nothing. Before each run the runner checks
    that the Secret exists and asks only for its name. Kubernetes cannot grant a name-only
    read, so the runner's role may `get` the Secret, and a Job it creates could mount it anyway:
    treat the runner's service account as able to read it.

    ```sh
    kubectl -n jidoka-runners create secret generic jidoka-agent \
      --from-literal=GH_TOKEN=... --from-literal=ANTHROPIC_API_KEY=...
    ```

3.  Run the same check, then start the runner:

    ```sh
    jidoka runner check --repo owner/name --config runner.yaml
    ```

After you change `credentials`, run `jidoka kubernetes install` again. Until then the runner starts
no run. A new value in the Secret needs neither: Kubernetes updates the proxy's copy within a minute
or so. The proxy forgets its runs and makes a new certificate when it restarts, which an install
can cause, so the runs that are going fail and say why. Install while no run is going.

The runner registers each run with the proxy through `kubectl exec` into the proxy's Pod, so its
role needs `pods/exec` there, as `deploy/kubernetes/runner-daemon` grants.

Kubernetes runners have no `login` option. The egress proxy allows the model providers, the
common package registries and GitHub's hosts (`github.com`, `api.github.com`,
`codeload.github.com` and `uploads.github.com`). To allow more hosts, such as a
[Forgejo](forgejo.md) server or a private package registry, add them to `allowed_hosts` and run
`kubernetes install` again.

The proxy is not the only way out. The `agent-isolation` NetworkPolicy also lets a step query the
cluster's DNS (`kube-dns`, and a node-local cache at `169.254.20.10`), which looks up any name on
the internet for it. A step can carry data out in the names it looks up, so treat DNS as a path
out of the cluster for whatever a run can read. Steps need DNS only to find the proxy. To close
the path, have the cluster's resolver answer the agent namespace only for the cluster's own names,
or watch the queries that come from it.

### Running the runner in the cluster

`deploy/kubernetes/runner-daemon` holds a Deployment, its RBAC and its `runner.yaml`. It uses
the control plane image. Before first use, apply the overlay and create these Secrets:

| Secret | Namespace | Holds |
| --- | --- | --- |
| `jidoka-github` | `jidoka-system` | `GH_TOKEN` for the control plane |
| `jidoka-runner-token` | `jidoka-system` | `token`, from `jidoka token create <name> --runner` |
| `jidoka-agent` | `jidoka-runners` | `GH_TOKEN` and a key for each name in `credentials` and `env` |

## E2B runner

An E2B runner runs each run in its own [E2B](https://e2b.dev) sandbox. A sandbox is a
Firecracker microVM that E2B hosts, so the run gets its own kernel and the runner's machine
runs no step. The runner is a small process anywhere that can reach both the control plane
and E2B's API. It needs neither Docker nor a cluster.

```yaml
control_plane: https://jidoka.example.com
token_file: .jidoka/runner.token
data_directory: .jidoka/runner
slots: 4
env: [ANTHROPIC_API_KEY]

e2b:
  template: jidoka-runner
  # allowed_hosts: [github.com, "*.github.com", "*.githubusercontent.com", api.anthropic.com]
```

Set `E2B_API_KEY` in the runner's environment. The key stays with the runner: it goes only to
E2B's API, and never into a sandbox. `runner.yaml` refuses it in `env`.
Unless the control plane uses a GitHub App, set `GH_TOKEN` too. A run without a token of its own
uses it.

For each run, the runner:

1. Creates a sandbox from `template`, with an E2B timeout of the run's timeout plus two minutes.
2. Copies `request.json` into `/home/user/jidoka`, without the run's token.
3. Starts `jidoka inside e2b`, with the run's token and the values of `env` as the process's
   environment. They are never written to a file.
4. Streams the run's events to the control plane as the sandbox prints them. When the stream
   breaks, the runner connects to the process again and reads what it missed from the event
   log in the sandbox.
5. Reads `result.json` and kills the sandbox, whether the run succeeded, failed, timed out or was
   cancelled.

A runner that crashed can leave sandboxes running. When it starts again, it kills every
sandbox marked with its runner ID, which comes from its host name and its data directory. A
sandbox no runner kills ends at its own E2B timeout.

E2B runners have no `login` and no `sandbox` block. The runner does not probe the template for
harnesses, so it takes any run, as a Kubernetes runner does. A step that needs a harness the
template lacks fails. A GitHub App token lasts one hour, and a sandbox cannot ask for a new
one, so an E2B run refuses a timeout longer than that, as a Docker run does.

### Building the template

The template is the runner image as an E2B template. `jidoka` must be on `PATH`, as
`/usr/local/bin/jidoka` is in `ghcr.io/leonberner/jidoka-runner`. With E2B's JavaScript SDK:

```js
import { Template } from 'e2b'

const template = Template().fromImage('ghcr.io/leonberner/jidoka-runner:latest')

await Template.build(template, 'jidoka-runner', { cpuCount: 2, memoryMB: 4096 })
```

The template sets each sandbox's CPUs and memory. Jidoka has not yet built this template or run
a job against real E2B. Treat these steps as a starting point.

Then check the runner and start it:

```sh
jidoka runner check --repo owner/name --config runner.yaml
```

```sh
jidoka runner start --config runner.yaml
```

### What allowed_hosts can restrict

Without `allowed_hosts`, a sandbox reaches the whole internet. With it, the runner asks E2B to
deny `0.0.0.0/0` and allow only the listed hosts. A name may start with `*.` to cover its
subdomains. E2B's rules are weaker than a Kubernetes runner's egress proxy, which allows only
HTTPS to listed hosts with public addresses:

- A host name matches only HTTP on port 80, by its `Host` header, and TLS on port 443, by its
  SNI. Other ports match only IP addresses and CIDR blocks. Rules do not cover QUIC or other
  UDP.
- With a host name in the list, E2B also allows all traffic to its DNS server, `8.8.8.8`.
- A blocked TCP connection can look open inside the sandbox. A tool sees a hang or a reset, not
  a refusal.
- Allowing a host on a shared CDN or object store can allow other destinations on the same
  endpoint.
- There is no default list. Name your forge's and model providers' hosts yourself.

Like the proxy, `allowed_hosts` does not stop data leaving through an allowed service.

### What it costs

E2B bills each sandbox by the second while it runs, from create to kill. Prices on
[e2b.dev/pricing](https://e2b.dev/pricing) in December 2026:

| Item | Price |
| --- | --- |
| CPU | $0.000014 per vCPU-second ($0.0504 per vCPU-hour) |
| Memory | $0.0000045 per GiB-second ($0.0162 per GiB-hour) |
| Disk | Free |
| Hobby plan | $0 a month, $100 of credits once, sandboxes of at most one hour, 10 at once |
| Pro plan | $150 a month plus usage, sandboxes of at most 24 hours, 100 at once |

A sandbox has at most 8 vCPUs and 8 GiB. A 20-minute run on 2 vCPUs and 4 GiB costs
2 × 1,200 × $0.000014 + 4 × 1,200 × $0.0000045 = $0.0336 + $0.0216 = $0.0552, about 5.5 cents.

A sandbox lives for the run's timeout plus two minutes. On Hobby, keep the pipeline's `timeout`
or `server.run_timeout` at 58 minutes or less, or E2B can end the sandbox before the run does.
Set `slots` to at most the plan's sandboxes at once, less any you use for other work.

## Runners with a browser

An agent doing frontend work takes screenshots of the screens it changes with Playwright and
headless Chromium. The runner image has no browser, so give the runners that have one the
`browser` label:

```yaml
labels: [browser]
```

A frontend pipeline names that label in `runs_on`, as the
[`frontend.yaml`](../examples/pipelines/frontend.yaml) recipe does, so its jobs wait for such a
runner. Give the label only to Linux runners. Jidoka never loosens the macOS Seatbelt profile so
that a browser can start in it.

### Docker and Kubernetes runners

Use `ghcr.io/leonberner/jidoka-runner-browser`, the runner image with Chromium for Playwright and
the system libraries it needs. Build it from this repository with
`docker build --target runner-browser -f deploy/docker/Dockerfile .`.

```yaml
labels: [browser]

docker:
  image: ghcr.io/leonberner/jidoka-runner-browser:latest
```

A Kubernetes runner names it in `kubernetes.image` instead. The browsers are in `/ms-playwright`,
and the image sets `PLAYWRIGHT_BROWSERS_PATH=/ms-playwright`, which reaches every step. Playwright
finds them there on the container's read-only root filesystem, with the run's private `HOME`.

### A local runner on Linux

Install Chromium for Playwright and its system libraries outside any home directory, since a
step's `HOME` is the run's own and the sandbox hides yours. Run this in a checkout of your
repository after `npm ci`, so it installs the browser of the repository's Playwright version:

```sh
sudo env PLAYWRIGHT_BROWSERS_PATH=/opt/ms-playwright npx playwright install --with-deps chromium
```

Then set `PLAYWRIGHT_BROWSERS_PATH=/opt/ms-playwright` in the runner's environment, for example in
`/etc/jidoka/runner.env` for `deploy/systemd/jidoka-runner.service`, and restart the runner.
Steps get the variable, and a sandboxed step can read `/opt`.

### The browser's own sandbox

Under bubblewrap or in a container, Chromium starts with `--no-sandbox`, because the run's
sandbox is the boundary. Playwright passes it unless a test sets `chromiumSandbox: true`, so
leave that unset.

### When a repository uses another Playwright version

Each Playwright version looks for its own Chromium build. The image has the browser of
`PLAYWRIGHT_VERSION` in `deploy/docker/Dockerfile`, the version Jidoka's own web app tests with.
A repository on another version fails with `Executable doesn't exist at /ms-playwright/...`.
Have the step install that version's browser into the run's home first:

```sh
export PLAYWRIGHT_BROWSERS_PATH="$HOME/.cache/ms-playwright"
npx playwright install chromium
```

The image already has the system libraries. The download comes from `cdn.playwright.dev`, so a
Kubernetes runner needs it in `allowed_hosts`.

## Isolation

Each runner gives one isolation level: how strongly it keeps a run from the machine it runs
on and from other runs. The level follows from `runner.yaml`, and no key sets it by hand. The
levels are ordered, weakest first:

| Level | Runner | What stands between a run and the host |
| --- | --- | --- |
| `none` | Local without the sandbox | Nothing: steps run as processes of the runner's user |
| `process` | Local with `sandbox.enabled: true` | The Seatbelt profile on macOS, or bubblewrap's namespaces on Linux, around each step |
| `container` | Docker with the default runtime, or any `runtime` but `runsc` | A hardened container on the host's kernel |
| `gvisor` | Docker with `runtime: runsc`, and every Kubernetes runner | A container under gVisor, whose own kernel handles the run's system calls |
| `microvm` | Every E2B runner | A Firecracker microVM for each run, which E2B hosts |

A pipeline names the least level it may run under with `isolation:`:

```yaml
# factory/pipelines/untrusted.yaml
description: Work on issues that anyone can open.
extends: default
isolation: gvisor
```

A runner takes a job only when its level is at least the pipeline's, so a `gvisor` runner also
takes `container` pipelines, but a `container` runner never takes a `gvisor` one. A pipeline
without `isolation:` runs on any runner. A runner of your own that leaves `isolation` out of
its [hello](runner-protocol.md#hello), or names a level the control plane does not know,
counts as `none`.
The control plane takes the level a runner reports on trust, as it takes its labels, so
give runner tokens only to runners whose configuration you control.

When no online runner gives the level a queued job needs, the job waits rather than running
with less. The Runners page says how many runs wait and for which level ("1 run is waiting for a
runner with at least gVisor isolation"), the job's page says it too, and Home's Needs you
names each pipeline no online runner can run. To start them, connect a runner that gives the
level, such as a Docker runner with `runtime: runsc` for `gvisor`, or lower the pipeline's
`isolation:`.

## Watching the fleet

The Runners page has a card for every runner that has asked for work: where it runs, its
[isolation](#isolation), its labels, the agent harnesses it has, and a box for each slot with the job it holds or idle. It also says how many
runs are waiting for a free slot and how long the oldest has waited. A runner that has
made no contact for 90 seconds shows as not responding. Revoking a runner's token removes
it from the list.

A runner taken out of service, such as an old laptop, stays listed as not responding. Remove
it from the Runners page, or with the `RemoveRunner` procedure of the
[API contract](adr/0003-api-contract.md), once it holds no running job:

```sh
curl -X POST -H "Authorization: Bearer $JIDOKA_TOKEN" -H "Content-Type: application/json" \
  -d '{"name": "old-laptop"}' \
  http://127.0.0.1:7331/api/jidoka.v1.RunnerService/RemoveRunner
```

Removing a runner that is online or still holds a run fails with `failed_precondition`. A removed
runner that asks for work again comes back. `ListRunners` in the same service lists every runner
and the queue.

## When a runner is lost

A run has a 10-minute lease, renewed every 30 seconds. If a runner dies and does not come back,
the lease expires, the run is marked interrupted, and the job starts again from the first step on
any runner. The old steps can then overlap with the new run. Git rejects the push from
whichever falls behind. Unpushed work is lost.

A local runner that starts again does not wait for the lease. Before it takes a run, it looks in
its `data_directory` for the runs it lost, and for each one:

1. It stops the processes the run left. Each step's processes carry a random marker, which the
   runner writes to `runs/<run id>/process-owners` before the step starts. The runner stops the
   processes with a recorded marker, the rest of their process groups and everything they started.
2. It tells the control plane that the run is lost. The run is marked interrupted at once, and the
   job starts again as the `runner_lost` [retry policy](factory.md#retries) says.
3. It removes the run's files.

The runner logs one line for each lost run. When it cannot confirm that the processes stopped, or
cannot reach the control plane, it keeps the run's files and tries again the next time it starts.
The lease then decides when the job runs again.

A process that removes the marker from its environment can escape this. On macOS the runner also
misses a step in which only programs that come with the system are running, such as `/bin/sleep`,
because macOS hides their environment. Use [`step_users`](#running-steps-as-another-user) or the systemd unit on Linux
to stop everything.
