# Sandbox and isolation

**Isolation** is how strongly a runner keeps a run from the machine that it runs on and from other
runs. A local runner runs each step as a process of its own OS user, with nothing in between. Two
options make a local runner stronger:

- **The sandbox**: the runner runs every step under a Seatbelt profile on macOS, or under
  bubblewrap on Linux. A sandboxed step can write only its own run and the paths that you allow.
- **Step users**: on Linux, a runner that runs as root runs each run's steps as an OS user of its
  own. A step cannot read another run's workspace or environment, or signal its processes.

A Docker or Kubernetes [runner](runners.md) gives a stronger level with containers. A pipeline
names the least level that its jobs may run under, and the control plane holds a job until a runner
gives that level. [Runner security](runner-security.md) says what each level does not stop.

## Prepare a Linux host for the sandbox

On Linux the sandbox uses bubblewrap, the `bwrap` that the runner finds on its `PATH` when it
starts. bwrap needs unprivileged user namespaces, and it mounts a fresh `/proc` for each step.

1. Install the `bubblewrap` package, for example with `apt-get install bubblewrap`.
2. On Debian, if `kernel.unprivileged_userns_clone` is `0`, set it to `1`.
3. On Ubuntu 23.10 and later, add an AppArmor profile for bwrap in `/etc/apparmor.d/bwrap`:

   ```text
   abi <abi/4.0>,
   include <tunables/global>

   profile bwrap /usr/bin/bwrap flags=(unconfined) {
     userns,
     include if exists <local/bwrap>
   }
   ```

   These versions set `kernel.apparmor_restrict_unprivileged_userns` to `1`. It allows user
   namespaces only to a program whose AppArmor profile permits them, and Ubuntu 24.04 ships no
   such profile for bwrap.
4. On Ubuntu, load the profile with `apparmor_parser -r /etc/apparmor.d/bwrap`.
5. If you run the runner under a systemd unit of your own, leave out `ProtectKernelTunables`,
   `ProtectKernelLogs` and `ProtectHostname`. `deploy/systemd/tsune-runner.service` leaves all
   three out.

bwrap cannot mount `/proc` when parts of the runner's own `/proc` are covered. An unprivileged
container covers them, and so does each of the three systemd settings.

## Turn on the sandbox

1. On Linux, [prepare the host](#prepare-a-linux-host-for-the-sandbox).
2. Add a `sandbox:` block to `runner.yaml`:

   ```yaml
   control_plane: http://10.0.0.5:7331
   token_file: state/runner.token
   data_directory: state/runner
   slots: 2
   credentials:
     - name: ANTHROPIC_API_KEY
       hosts: [api.anthropic.com]

   sandbox:
     enabled: true
     read: []    # extra paths steps may read
     write: []   # extra paths steps may read and write
     reach: []   # private addresses that the runner's proxy opens
     deny: []    # extra paths that no step may read or write
   ```

3. If the runner runs Claude Code, put `CLAUDE_CODE_OAUTH_TOKEN` or `ANTHROPIC_API_KEY` in
   `credentials`. A step with a private `HOME` does not find your keychain login.
4. On macOS, open an ordinary terminal for the runner, not one inside another sandbox. Seatbelt
   profiles do not nest.
5. Run `tsune runner check`. If the check fails, read
   [The startup check](#the-startup-check).
6. Run `tsune runner start`. The Runners page shows the runner as `local (seatbelt)` on macOS and
   as `local (bubblewrap)` on Linux.

The sandbox is off by default. To run steps without it, set `sandbox.enabled: false`.

## Let steps read or write a path

**Warning:** Name the narrowest folder that a step needs. `sandbox.read: [~]` also opens the logins of
agents, such as `~/.codex/auth.json`, and your SSH keys. `sandbox.write: [/tmp]` lets a step use the sockets
that other programs keep there.

1. Add the path to `sandbox.read` if steps only read it, or to `sandbox.write` if they also write
   it.
2. On Linux, create the path before the step starts. A step sees it only if it exists then.
3. Restart the runner.

[Sandbox settings](#sandbox-settings) says how the runner reads a path. Neither setting opens a
[protected path](#protected-paths).

## Close a path to every step

The runner protects its own files by itself. Other files need an entry, such as these:

- the database, when `server.database` names a file outside the `state/` folder beside `runner.yaml`
- the private key of the GitHub App and the key of `server.tls_key`, when the control plane is on the
  same machine

1. Add the path to `sandbox.deny`. If you can, name the folder and not one file:

   ```yaml
   sandbox:
     enabled: true
     read: [~/projects]
     deny: [~/projects/secrets]
   ```

2. Restart the runner.

## Let steps reach a private address

With the sandbox on, the runner's proxy refuses each address that is not public, such as `localhost`
or a machine on your network. A refused step gets a message like this one, and the runner's log has it
too:

```text
a step cannot reach "forge.home:3000", because its address is not public. The setting sandbox.reach can open this host and port
```

**Caution:** Do not rely on the proxy alone to protect a service on your network. A step can go around
it.

1. Add the host and the port to `sandbox.reach`:

   ```yaml
   sandbox:
     enabled: true
     reach: [forge.home:3000, localhost:11434]
   ```

2. Restart the runner.

The forge of a job and the hosts in `credentials` need no entry.
[What the proxy opens](#what-the-proxy-opens) gives the rules.

## Read what the sandbox denied on macOS

When a step fails or times out on macOS, the runner appends what the sandbox denied to that step's
output:

```text
tsune: sandbox denied 2 operations during this step:
  file-read-data /Users/me/.npmrc (node)
  file-write-create /Users/me/.cache/tool/index (tool)
Allow paths with sandbox.read / sandbox.write in runner.yaml.
```

File denials come first, because `sandbox.read` and `sandbox.write` can allow them. Every
sandboxed process is also denied a few harmless system lookups, which come after the file denials.
The block names at most 17 denials and counts the rest.

The last line says so when a denied path is one that no setting opens.

1. Read the file denials in the block.
2. [Allow each path](#let-steps-read-or-write-a-path) that the step needs.
3. If the block gives a `log stream` command in place of the denials, run that command.
4. Run the job again.

To watch every sandboxed step on the runner, run:

```sh
log stream --style compact --predicate 'senderImagePath ENDSWITH "/Sandbox" AND eventMessage CONTAINS "tsune-"'
```

macOS reports Seatbelt denials only to a live log stream, not to `log show`. If the runner cannot
read the stream, the block gives the exact `log stream` command for the step instead.

On Linux there is no such block. The step's own error names the path that was missing or read-only.

## Share caches between runs

Each run has a private `HOME`, so every run downloads its Go modules and npm packages again. A
cache in `sandbox.write` stops that, but every run shares it. A step in one run can then change
what a step in a later run builds with. Share a cache only between runs that you trust equally. A
[warm workspace](warm-workspaces.md) gives each run its own copy of a project's dependencies
instead, so no run can change what a later run builds with.

1. Add each cache directory to `sandbox.write`, and name the tools' variables in `env`:

   ```yaml
   env: [GOMODCACHE, npm_config_cache, XDG_CACHE_HOME]

   sandbox:
     enabled: true
     write: [~/go/pkg/mod, ~/.npm, ~/.cache]
   ```

2. On Linux, create the cache directories.
3. Point the tools at the caches in the runner's environment:

   ```sh
   export GOMODCACHE=~/go/pkg/mod npm_config_cache=~/.npm XDG_CACHE_HOME=~/.cache
   ```

4. Start the runner.

A path in `sandbox.read` exposes a cache without that risk, but most tools fail when they cannot
write their cache.

## Run steps as another user

This works only on Linux, with a runner that runs as root.

**Warning:** Name only users that nothing else on the machine uses. The runner kills every process that
a step user runs.

1. Create one OS user without privileges for each slot.
2. In `runner.yaml`, set `data_directory` to a directory that each user can pass through, such as
   `/var/lib/tsune-runner`. The default is in `~/.tsune`, which only its owner can pass through. If a
   user cannot reach the directory, the runner refuses to start.
3. Make `token_file` readable only by the runner's user.
4. Name the users in `runner.yaml`, one for each slot:

   ```yaml
   slots: 2
   data_directory: /var/lib/tsune-runner
   step_users: [tsune-step-1, tsune-step-2]
   ```

5. Start the runner as root. The runner looks the users up when it starts.

[One container](docker.md) runs a local runner this way, with a step user for each slot.

## Require an isolation level

1. Set `isolation:` in the pipeline to the least level that its jobs may run under:

   ```yaml
   # factory/pipelines/untrusted.yaml
   description: Work on issues that anyone can open.
   extends: default
   isolation: gvisor
   ```

2. Connect a runner that gives the level, such as a
   [Docker runner with `runtime: runsc`](runners.md#run-docker-steps-under-gvisor) for `gvisor`.

## Reference

### Isolation levels

A runner's level follows from its `runner.yaml`. No key sets it by hand. The levels are ordered,
weakest first:

| Level | Runner | What stands between a run and the host |
| --- | --- | --- |
| `none` | Local without the sandbox | Nothing: steps run as processes of the runner's user |
| `process` | Local with `sandbox.enabled: true` | The Seatbelt profile on macOS, or bubblewrap's namespaces on Linux, around each step |
| `container` | Docker with the default runtime, or any `runtime` but `runsc` | A hardened container on the host's kernel |
| `gvisor` | Docker with `runtime: runsc`, and every Kubernetes runner | A container under gVisor, whose own kernel handles the run's system calls |
| `microvm` | None of Tsune's own. A [runner of your own](runner-protocol.md) may report it | A virtual machine for each run |

`step_users` does not change a runner's level. A local runner with step users and no sandbox is
`none`.

### Sandbox settings

| Key | Meaning |
| --- | --- |
| `sandbox.enabled` | Run every step in the sandbox. Default `false` |
| `sandbox.read` | More paths that steps can read |
| `sandbox.write` | More paths that steps can read and write |
| `sandbox.reach` | The private addresses that the runner's proxy opens, each as `host:port` |
| `sandbox.deny` | More paths that no step can read or write, whatever the other settings say |
| `step_users` | One OS user for each slot. Linux only, and the runner must run as root |

The runner reads each path in `sandbox.read`, `sandbox.write` and `sandbox.deny` by these rules:

- A path can start with `~`.
- A relative path is read from the directory of `runner.yaml`.
- A path does not have to exist when the runner starts. On Linux, a step sees it only if it exists
  when the step starts.
- The runner resolves symlinks when it loads the file, so on macOS `/tmp` becomes `/private/tmp`.

### What a sandboxed step can read

- the system. On macOS, that is `/bin`, `/sbin`, `/usr`, `/System`, `/Library`, `/opt`,
  `/private/etc`, `/private/var/db` and `/dev`. On Linux, it is `/usr`, `/bin`, `/sbin`, the `/lib`
  directories, `/etc` and `/opt`.
- the file that `/etc/resolv.conf` links to, so that DNS works
- every directory on its `PATH`, and the install directory of each program linked from one. The
  exception is a directory that contains your home directory, the run or a
  [protected path](#protected-paths), or that is in a protected path.
- the `tsune` binary, and on macOS the active Xcode or Command Line Tools directory
- the paths in `sandbox.read`

### What a sandboxed step can read and write

- its own run: the workspace, the control directory, the private `HOME` and a private `TMPDIR`
- the paths in `sandbox.write`

The step cannot change `bin/`, `agents/`, `prompts/`, `scripts/`, `skills/` and `certificates/` in
the control directory. A step that could change them could stand in for `tsune merge`, or tell a
later agent what to do.

### What a sandboxed step cannot read

- your home directory, other than its directories on `PATH` and the paths in `sandbox.read` and
  `sandbox.write`
- other runs, and the rest of the runner's `data_directory`
- the [protected paths](#protected-paths), such as the runner's token file
- the sockets and state of Docker Desktop, OrbStack, Colima, Lima, Rancher Desktop and Podman, and
  on Linux of Docker, containerd and Podman under `/run`. This holds even when `sandbox.read` or
  `sandbox.write` covers them. A step that reached one could start a container outside the
  sandbox.

### Protected paths

A **protected path** is a file or a folder that no sandboxed step can read or write, whatever
`sandbox.read` says. The list of the [push guard](push-guard.md) is another one. The runner protects:

- its settings file, and `config.yaml` and `state/` beside it, also when they do not exist yet
- `token_file`, and each `file` in `credentials`
- `data_directory`, except the folder of the step's own run
- the folder `~/.tsune`, and what a link directly in it leads to. Only a linked `factory` can still be read
- each path in `sandbox.deny`

The runner looks for these links when it starts. If you add one, restart the runner.

| Setting | What the runner does |
| --- | --- |
| `sandbox.write` has a folder around a protected path, or a path in one | It does not start. Name another folder |
| `login.copy` has a folder around a protected path, or a path in one | It does not start, because a step can read the copy. Name another path |
| `sandbox.read` has a protected path, or a path in one | It starts and prints a warning. The path stays closed |
| `sandbox.read` has a folder around a protected path | It starts. A step can read the rest of the folder |

If an entry of `sandbox.deny` does not exist, the runner prints a warning, because the name can be wrong. It
closes the path if it appears later.

Do not install a program in a protected folder such as `~/.tsune`, because a step cannot run it from there.
If `tsune` itself is in such a folder, the runner prints a warning. Install it in another folder.

The socket in the runner's `SSH_AUTH_SOCK` is closed too, but it does not stop the runner. For example,
`sandbox.write: [/tmp/my-cache]` and an SSH agent in `/tmp` work together. A step cannot use the socket, also
when `sandbox.write` has a folder around it. [Limits](#limits) has the exceptions on Linux. If `env` has
`SSH_AUTH_SOCK`, a step gets the variable, but it still cannot use the socket.

### Paths that a step can read but not write

Some files decide what Tsune does. The runner does not start when `sandbox.write` names one of these paths, a
folder around it, or a path in it:

- `factory/` beside the settings file, and `~/.tsune/factory`
- the `tsune` program that runs

A step can read them. The exception is a path in a protected folder, such as `~/.tsune`.

If the runner does not start after an update, look at the two paths in the message. Then name a narrower
folder in `sandbox.write`, such as `~/work/cache` in place of `~/work`. You can also move `factory/` or
`tsune` out of the folder.

### What a sandboxed step can reach

- **IP**: any host, including services that listen on the host's `localhost`. The runner's proxy
  [refuses private addresses](#what-the-proxy-opens), but a step can connect without the proxy.
- **Unix sockets on macOS**: no socket outside its run and its `sandbox.write` paths, except the
  DNS responder. A local tmux server or gpg agent stays out of reach only while no path in
  `sandbox.write` has its socket. Do not name `/tmp` there.
- **Unix sockets on Linux**: a socket at any path that the step can see, the paths in
  `sandbox.read` included. Keep the socket of a gpg agent or a tmux server out of them.
- **The SSH agent**: never the socket in the runner's `SSH_AUTH_SOCK`, in any path. The runner does not
  know the socket of another agent.
- **Abstract Unix sockets on Linux**: a Linux step shares the host's network. So it can
  reach an abstract Unix socket, which has no path, such as an X server's.

### What the proxy opens

The runner sets the variables that send tools to its proxy
([What a local step gets](runners.md#what-a-local-step-gets)). With the sandbox on, the proxy
looks up each host. It connects only to an address that it checked:

| Destination | What the proxy does |
| --- | --- |
| A host with only public addresses | Opens it |
| A host with an address that is not public | Refuses it, unless `sandbox.reach` names this host and port |
| The forge of the run, and the hosts in `credentials` | Opens them at their own port, without a check of the address |
| The address in `control_plane` | Refuses it when it is private or on this machine, whatever `sandbox.reach` says |

- **One name.** An entry opens the name or the address that it gives, and no other name for the same
  machine. `localhost:11434` does not open `127.0.0.1:11434`.
- **`localhost`.** Most tools go to `localhost` without the proxy. An entry such as `localhost:11434` is
  for the tools that ask the proxy anyway.
- **The control plane.** The runner does not start when an entry shows the address in `control_plane`.
  For a name, the proxy compares the addresses at each connection. It takes all addresses of this
  machine as one.
- **Credentials.** The proxy does not check a host in `credentials`. Never name the control plane there.
- **The log.** The runner logs at most 20 different refusals for each run, and does not repeat one.

Some tools do not show why the proxy refused an HTTPS host, such as `curl`, `git` and `fetch` of Node.
Then read the runner's log.

## How it works

### The sandbox around a step

On macOS the runner runs each step under a Seatbelt profile through `/usr/bin/sandbox-exec`. On
Linux it runs the step under bwrap. The sandbox wraps the whole step: its `sh -c` process and every
process that the step starts. The runner saves and restores a checkpoint with git on the workspace,
and that git runs inside the same sandbox.

### How a step sees the sandbox on Linux

A step under bubblewrap starts on an empty root that holds only what it can read or write:

- A path that it cannot read is missing, so a tool reports `No such file or directory`.
- A path that it can only read is on a `Read-only file system`.
- A denied file or directory inside a path that it can read looks empty.
- A path is denied only if it exists when the step starts.

The step has its own process namespace. It sees only its own processes. When the runner stops it,
every process in the namespace stops too, including one that detached.

### Logins in the sandbox

The sandbox is the same with and without `login: true`. With `login: true` and the sandbox, the
step keeps its private `HOME`. Before the first step, the runner copies files from your home into
it. It copies the Codex and Pi login files, and any paths that you list under `login.copy`. It
does this outside the sandbox. It copies contents only, refuses symbolic links and never copies
anything back.

A step then reads the logins in its private `HOME`. It still cannot read or write anything in your
real home: not `~/.claude/settings.json`, `~/.claude.json`, `~/.ssh`, `~/.aws` or
`~/Library/Keychains`. Claude Code and Antigravity keep their logins in the keychain, so give them
a token in `credentials`. [Login mode](credentials.md#login-mode) says what the runner copies, and
what a token refresh inside a run costs.

### The agents' own sandboxes

Tsune starts Claude Code, Codex and Antigravity with their own permission checks and sandboxes
off. With `sandbox.enabled: true`, the Tsune sandbox is the one sandbox around the agent. On macOS
an agent's own sandbox could not run inside it anyway, because Seatbelt profiles do not nest.

### The startup check

`tsune runner check` and `tsune runner start` run a trivial command in the sandbox before they
take any work. If the command fails, the runner refuses to start and gives the reason. It never runs
steps without the sandbox instead.

| Host | The check fails when |
| --- | --- |
| macOS | The runner already runs inside another sandbox, because Seatbelt profiles do not nest. Start the runner from an ordinary terminal |
| Linux | `bwrap` is not on the runner's `PATH`, user namespaces are blocked, or bwrap cannot mount `/proc`. The message includes bwrap's own error. See [Prepare a Linux host for the sandbox](#prepare-a-linux-host-for-the-sandbox) |

With `step_users`, the check runs bwrap as each step user. It then fails when one of them cannot
make user namespaces, even where root can.

### Step users

Only root can start a process as another user. The kernel then clears every capability, so a step
keeps none. When the runner starts, it refuses `step_users` in each of these cases:

- `step_users` names fewer users than `slots`.
- It names a user twice, or two users with the same UID.
- A user does not exist, or is root.
- The runner does not run as root.
- A user cannot reach `data_directory`.

A run takes a user that no other running run holds, and gives it back when it ends. The run's steps
run as that user, with its primary group and no other groups. The git that the runner runs on the
run's workspace does too. The user owns its run's workspace, control directory, private home and
private `TMPDIR`, and nothing else that the runner writes.

Every user can read and write `/tmp`, so without the sandbox the runner points
`TMPDIR` at a directory in the run, as the sandbox does. The runner makes `data_directory` and
`data_directory/work` mode `0711`. A user can then reach its own run, but cannot list the others.

Before a run's first step, the runner kills every process of the run's user and waits until none is
left. It does the same again when the run ends, before it removes the run's directory. So
a process that a step detached does not outlive its run. A process that a crashed runner left
behind is gone before the next run starts. If a process of the user still runs after the kill, the
run fails and does not start beside it.

A step that runs as another user cannot read what the runner keeps to its own user. That is the
runner's token, its data, the control plane's files and the logins in the runner's home. Two runs
that go at the same time run as two users. A step in one run cannot:

- read or change the other run's workspace
- read the environment of the other run's processes, with its forge token and the values of `env`
- signal or trace the other run's processes

With `sandbox.enabled: true` as well, bwrap runs as each run's user and confines each step to its
own run. The sandbox leaves out any path to read that the run's user cannot reach.

### How a runner matches a pipeline's level

A runner takes a job only when its level is at least the pipeline's. So a `gvisor`
runner also takes `container` pipelines, but a `container` runner never takes a `gvisor` one. A
pipeline without `isolation:` runs on any runner. A runner of your own counts as `none` when it
leaves `isolation` out of its [hello](runner-protocol.md#hello). It also counts as `none` when it
names a level that the control plane does not know.

When no online runner gives the level that a queued job needs, the job waits, and does not run with
less. The Runners page says how many runs wait, and for which level:
"1 run is waiting for a runner with at least gVisor isolation". The job's page says it too.
Home's Needs you names each pipeline that no online runner can run. To start the jobs, connect a
runner that gives the level, or lower the pipeline's `isolation:`.

## Limits

- **Hard links**: a protected path is closed by its name. If a hard link to a protected file already
  exists in a folder that a step can read, the step can read the file there. A step cannot make such a
  link. A bind mount on Linux can give a protected file a second name in the same way. Remove the other name,
  or keep it out of `sandbox.read` and `sandbox.write`.
- **Protected paths that change on Linux**: a protected file or folder is hidden only if it exists when the
  step starts. If you make or replace it while a step runs, that step can possibly read the new one. Stop the
  runner first. A folder that was there from the start also hides each file that appears in it later.
- **The SSH agent on Linux**: the socket is not safe when `sandbox.write` has a folder around the path in
  `SSH_AUTH_SOCK`. The same holds for a folder around a link in that path. Keep the path out of `sandbox.write`.
- **Container engines on Linux**: the folder of an engine is hidden only if it exists when the step starts. If
  that folder is a link, or has a link above it, a step with `sandbox.write` around the link can replace it.
  If you install an engine, stop the runner first. If you can, keep `~/.local`, `~/.config` and other folders
  around an engine out of `sandbox.write`, and name a narrower folder.
- **Moves around a container engine or the SSH agent on Linux**: when `sandbox.write` has a folder around one of
  them, a step cannot rename a file from one side of that folder to the other. `mv` copies the file, but some
  tools fail. Name a narrower folder in `sandbox.write`, such as `~/.local/share/my-tool`.
- **Subvolumes of btrfs**: the sandbox possibly does not protect a path in a subvolume that a step can read
  as a whole. Name a narrower folder in `sandbox.read`.
- **A factory in another place**: the runner does not read `config.yaml`, so it does not know
  `server.factory`. It also does not follow the links in the factory or deeper in `~/.tsune`. Keep these
  folders out of `sandbox.write`, and add a secret one to `sandbox.deny`.
- **A link that starts `tsune` on Linux**: the runner knows the program, but not the link that started it. Keep
  the folder of the link out of `sandbox.write`.
- **What the tests do not run on Linux**: they run the protected paths and the SSH agent in a real sandbox. For
  the folders of container engines, they check only the arguments of `bwrap`.
- **Reported levels**: the control plane takes the level that a runner reports on trust, as it
  takes its labels. Give runner tokens only to runners whose configuration you control.
- **Network**: a sandboxed step can reach any host over IP, and on Linux some Unix sockets, as
  [What a sandboxed step can reach](#what-a-sandboxed-step-can-reach) says. The proxy stops only the
  tools that use it.
- **`localhost` in a step**: tools do not use the proxy for `localhost`, the names below it,
  `127.0.0.1`, `0.0.0.0` and `::1`. So a test can call its own server, and `sandbox.reach` does not
  close these addresses.
- **A forge or a credential on this machine**: tools must ask the proxy for its host. So the proxy also
  refuses each other server at that host, such as one that a test starts. With a forge at `127.0.0.1`,
  use `localhost` in the test. With a forge at `localhost` or a name below it, use `127.0.0.1`.
- **A control plane behind another address**: the runner knows only the address in `control_plane`. If
  that is the name of a proxy in front of the server, the runner does not know where the server itself
  listens. Do not put that address in `sandbox.reach`.
- **Sites beside the control plane**: when `control_plane` leads to this machine, the proxy refuses each
  site on this machine at the same port, such as a second site behind the same HTTPS proxy. When it leads
  to another machine, `sandbox.reach` cannot open another site at that same address and port. Give that
  site another port or address. The forge and the hosts in `credentials` still work there.
- **A proxy in front of the runner**: the runner sends each connection of a step through its own
  `HTTPS_PROXY`, also for plain HTTP, and does not use its `HTTP_PROXY`. That proxy then looks up the
  names. The runner then refuses only `localhost` and an address in the text of the request. That
  proxy decides if a name can lead to a private address or to the control plane. The runner checks a
  host in its own `NO_PROXY` itself. If the proxy cannot reach a host in `sandbox.reach`, add the host
  to the runner's `NO_PROXY`.
- **Public addresses in your network**: a machine at home can have a public IPv6 address. The proxy
  opens that address like each other public one.
- **DNS that gives private addresses**: some VPNs and network filters answer each name with a private
  address. The proxy then refuses almost every host, and the sandbox is nearly unusable. Turn that
  feature off for this machine, or name each host in `sandbox.reach`.
- **More gaps**: [Runner security](runner-security.md#the-local-sandbox) lists what else the sandbox
  does not stop.
- **Other runners**: the runner rejects `runner.yaml` when the sandbox is on together with a
  `docker:` or `kubernetes:` block. Those runners isolate steps in containers or pods.
- **Other hosts**: the runner rejects `runner.yaml` when the sandbox is on and the host is not
  macOS or Linux.
- **Step users and logins**: `step_users` cannot be combined with `login`, because a step that runs
  as another user cannot use the runner user's logins.
- **What step users do not stop**: a step shares the machine's network with every other run. It
  can reach any service that listens on the machine, such as a control plane's API on `127.0.0.1`,
  which still asks for a token. It can read whatever its user can read on the machine, and the
  command line of every process.
- **`/tmp` with step users**: without the sandbox, a tool that writes to `/tmp` itself, and not to
  `TMPDIR`, leaves files there that outlive the run. Other runs can read them unless the tool makes
  them private.
- **Browsers on macOS**: Tsune never loosens the Seatbelt profile so that a browser can start in
  it. See [Runners with a browser](runners.md#runners-with-a-browser).
