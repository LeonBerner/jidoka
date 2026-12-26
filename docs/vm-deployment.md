# Run Tsune on a VM

A trusted Linux VM can host the control plane and a runner, or only a runner. Each one runs as
its own unprivileged account: `tsune` for the control plane and `tsune-runner` for the runner.
Nothing on the VM needs to be reachable from the internet. The control plane listens on
`127.0.0.1`, you reach the web app over SSH, and Tsune polls GitHub and Linear and takes no
webhooks.

## Install with the script

> **Note:** No release of Tsune exists yet, so the script cannot install one. The version `v0.9.0`
> below is not a release of Tsune.

Until the first release, [build from source](#build-from-source-instead).

To keep the configuration in git, make `/home/tsune` a checkout of your repository before you
run the script. `tsune init` keeps files that exist.

1. As root, on Ubuntu or Debian, run the setup script. Replace `v0.9.0` with the published release tag that you want:<!-- x-release-please-version -->

   <!-- x-release-please-start-version -->
   ```sh
   TSUNE_VERSION=v0.9.0 bash scripts/setup-vm.sh
   ```
   <!-- x-release-please-end -->

   The script prints the steps that remain. They are the steps in
   [Configure Tsune](#configure-tsune).

## Build from source instead

To run code from `main` that is not in a release yet, build Tsune on the VM. These commands do
not turn on the [sandbox](#the-sandbox-on-a-vm), which the script turns on.

1. As root, with Go and Node.js installed at the versions in
   [`.tool-versions`](../.tool-versions), run:

   ```sh
   apt-get install -y ca-certificates curl git gh
   git clone https://github.com/LeonBerner/tsune.git /usr/local/src/tsune
   cd /usr/local/src/tsune
   (cd web && npm ci && npm run build)
   go build -tags webapp -o /usr/local/bin/tsune ./cmd/tsune
   useradd --create-home --shell /bin/bash tsune
   useradd --create-home --shell /bin/bash tsune-runner
   chmod 0700 /home/tsune /home/tsune-runner
   runuser -u tsune-runner -- env HOME=/home/tsune-runner bash -c 'cd && curl -fsSLo claude-install.sh https://claude.ai/install.sh && bash claude-install.sh'
   runuser -u tsune -- env HOME=/home/tsune bash -c 'cd && tsune init'
   install -d -o tsune-runner -g tsune-runner -m 0700 /home/tsune-runner/state
   install -o tsune-runner -g tsune-runner -m 0600 /home/tsune/runner.yaml /home/tsune-runner/runner.yaml
   install -o tsune-runner -g tsune-runner -m 0600 /home/tsune/state/runner.token /home/tsune-runner/state/runner.token
   rm /home/tsune/runner.yaml /home/tsune/state/runner.token
   install -d -m 0700 /etc/tsune
   install -m 0600 /dev/null /etc/tsune/control-plane.env
   install -m 0600 /dev/null /etc/tsune/runner.env
   install -m 0644 deploy/systemd/tsune-control-plane.service deploy/systemd/tsune-runner.service /etc/systemd/system/
   systemctl daemon-reload
   systemctl enable --now tsune-control-plane
   ```

2. Continue with [Configure Tsune](#configure-tsune).

## Configure Tsune

Each step runs in the sandbox with a private home. A Claude login saved in `~/.claude` does not
reach it, so the runner needs a key or a token for the agent.

1. Run `su - tsune`. You are in `/home/tsune`.
2. In `config.yaml`, set `github.handle`, and list the repositories that jobs can work on in
   `github.repositories`.
3. Set up a [GitHub App](github-app.md). Each run then gets a token for its own repository that
   lasts an hour.
4. Put the app's key at `/home/tsune/state/github-app.pem`, and add `github.app` to
   `config.yaml`. The key can also come from a
   [password manager](github-app.md#read-the-key-from-a-password-manager).
5. Run `exit`, and then `su - tsune-runner`. You are in `/home/tsune-runner`.
6. In `runner.yaml`, keep `ANTHROPIC_API_KEY` in `credentials`. For a Claude subscription, run
   `/opt/tsune-agents/.local/bin/claude setup-token`, and name `CLAUDE_CODE_OAUTH_TOKEN` there
   instead.
7. Run `exit`. As root, put the key or the token in `/etc/tsune/runner.env`. The runner keeps
   it from the steps, as [Credentials](credentials.md) describes.
8. Without a GitHub App, put `GH_TOKEN` for the bot in both files that
   [Credential files](#credential-files) lists.
9. Without a GitHub App, check that the runner reaches a repository:
   `su - tsune-runner -c 'set -a; . /etc/tsune/runner.env; tsune runner check --repo owner/name'`.
10. Restart the control plane, start the runner and check both services:

    ```sh
    systemctl restart tsune-control-plane
    systemctl enable --now tsune-runner
    systemctl status tsune-control-plane tsune-runner
    ```

## Reach the web app

1. On your own computer, open an SSH tunnel to the VM, and leave it open:

   ```sh
   ssh -N -L 7331:127.0.0.1:7331 USER@VM_HOST
   ```

   `-N` runs no command on the VM. `-L` sends `127.0.0.1:7331` on your computer to the same
   address on the VM.
2. On the VM, create a token for yourself. The command prints it once, so copy it:

   ```sh
   su - tsune -c 'tsune token create your-name'
   ```

3. Open `http://127.0.0.1:7331` and sign in with the token.

To make the tunnel command short, add the VM to `~/.ssh/config`:

```text
Host tsune
  HostName VM_HOST
  User root
  LocalForward 7331 127.0.0.1:7331
```

Then `ssh -N tsune` opens the tunnel.

## Check that it works

1. Open the Runners page. It shows the runner, with its free slots.
2. Run `systemctl status tsune-control-plane tsune-runner`. It shows both services as active.
3. To follow the runner as it works, run `journalctl -u tsune-runner -f`. For the control plane,
   run `journalctl -u tsune-control-plane -f`.
4. Select New job, pick a repository and give it a small prompt, such as adding a section to the
   README. The job page shows each step as it runs.
5. Wait for the pull request at the end of the job. If the project's `auto_merge` is on, the pull
   request merges when its checks pass. Otherwise it waits for a person.

If the job fails, the job page shows which step failed and why.

## Apply a configuration change

1. Edit `config.yaml` or the files under `factory/` as the `tsune` user.
2. Reload the control plane:

   ```sh
   su - tsune -c 'cd && tsune reload'
   ```

   The reload does not restart the control plane or interrupt running jobs.
3. If the change is in a setting that
   [needs a restart](configuration.md#settings-that-need-a-restart), restart the service instead.
   `tsune reload` names any setting that needs one.
4. If you changed a file in `/etc/tsune/`, restart the service that reads it.

## Add a runner on another machine

1. On the control plane, set `listen` to a private address.
2. If you do not set `public_url`, also set `auth.allow_token_only_public: true`. To put HTTPS in
   front instead, read [Reach Tsune from another device](remote-access.md).
3. Create a token for the runner with `tsune token create <name> --runner`.
4. On the other machine, set `control_plane` and `token_file` in `runner.yaml`. If you set
   `public_url`, use its name or an IP address, because
   [another name gets 421](runners.md#the-address-of-the-control-plane).
   [Runners](runners.md) describes the other settings.

The runner dials out, so it needs no inbound route.

## Give an existing runner its own user

An install from before the runner had its own user runs both services as `tsune`.

1. As root, run the setup script again, from a release that has `tsune-runner`. The script
   installs the units from the release that you name.
2. Add `sandbox: {enabled: true}` to `/home/tsune-runner/runner.yaml`. A `runner.yaml` that the
   script moves keeps its own `sandbox` setting.
3. Give the runner a credential, as in [Configure Tsune](#configure-tsune).
4. Restart the runner with `systemctl restart tsune-runner`.
5. When nothing uses them, remove `/home/tsune/.claude` and `/home/tsune/.codex`.

The script creates `tsune-runner` and installs Claude Code and Codex under `/opt/tsune-agents`.
It moves `runner.yaml` and the runner's token, and removes the old `/usr/local/bin/claude` and
`codex` links. It also installs the hardened services.

## Replace a lost runner token

Do this only when `/home/tsune-runner/state/runner.token` is missing, because the old token `local` stops
working.

1. As root, make a new token:

   ```sh
   su - tsune -c 'tsune init'
   ```

   If this stops and prints a command that makes a token, run `su - tsune`, that command, and `exit`.
2. Move the new token to the runner, and restart the runner:

   ```sh
   install -o tsune-runner -g tsune-runner -m 0600 /home/tsune/state/runner.token /home/tsune-runner/state/runner.token
   rm -f /home/tsune/runner.yaml /home/tsune/state/runner.token
   systemctl restart tsune-runner
   ```

   The first step makes a `runner.yaml` that the runner does not use, so this step removes it.

The setup script also makes a new token `local` each time that it runs, and moves it to the runner.

## Update Claude Code and Codex

1. As root, run the setup script again.

Claude Code and Codex do not update themselves, because the runner's user cannot write where they
are installed.

## Upgrade Tsune

1. To install a GitHub release, keep a copy of the old binary as root, and update in place with
   `tsune update`:

   ```sh
   cp -p /usr/local/bin/tsune /usr/local/bin/tsune.previous
   tsune update
   ```

2. To install a binary that you built yourself instead, keep a copy of the old binary. Copy the
   new one in place with the same owner and mode:

   ```sh
   cp -p /usr/local/bin/tsune /usr/local/bin/tsune.previous
   install -o root -g root -m 0755 ./tsune /usr/local/bin/tsune
   ```

3. When no job is `running`, restart both services. Check that `tsune version` prints the new version
   and that the control plane answers:

   ```sh
   systemctl restart tsune-control-plane tsune-runner
   tsune version
   curl -fsS http://127.0.0.1:7331/healthz
   ```

### Upgrade a build from source

1. Pull, build and restart both services:

   ```sh
   cd /usr/local/src/tsune && git pull --ff-only
   (cd web && npm ci && npm run build)
   go build -tags webapp -o /usr/local/bin/tsune ./cmd/tsune
   systemctl restart tsune-control-plane tsune-runner
   ```

### Roll back

1. Install the previous binary, and restart both services:

   ```sh
   install -o root -g root -m 0755 /usr/local/bin/tsune.previous /usr/local/bin/tsune
   systemctl restart tsune-control-plane tsune-runner
   ```

## Back up

1. Back up `state/jobs.db` with a consistent SQLite copy.
2. Back up your factory directory.

If you put the copy into a new `state/` folder, also write the line `*` in `state/.gitignore`. Without that
file, Tsune takes the folder for one of yours and stops.

GitHub holds the branches and the pull requests, but not the job history or the ledger.

## Credential files

Secrets go in two files that only root can read. systemd passes them to the services. Neither file
needs a GitHub token when a GitHub App is set. [Credentials](credentials.md) describes how the
runner keeps them from steps.

| File | Holds |
| --- | --- |
| `/etc/tsune/control-plane.env` | `GH_TOKEN` for the bot and for [GitHub Issues](github-issues.md), only without a GitHub App. `LINEAR_CLIENT_ID` and `LINEAR_CLIENT_SECRET`, to [start jobs from Linear](linear.md#set-it-up) |
| `/etc/tsune/runner.env` | The variables that `credentials` and `env` name in `runner.yaml`, such as `ANTHROPIC_API_KEY`. `GH_TOKEN` only without a GitHub App |

## How it works

### Accounts

Without the sandbox, an agent can read anything its account can read. A separate account for the
runner keeps the control plane's database, its environment and its GitHub App key out of the
agent's reach.

### What the setup script does

The script installs Tsune, Git and the GitHub CLI. It installs Claude Code and Codex for the
`tsune-runner` user. It runs `tsune init` as the `tsune` user in `/home/tsune`. It moves
`runner.yaml` and the runner's token to `/home/tsune-runner`. Then it installs the hardened
systemd services, which run from those directories.

### The sandbox on a VM

The setup script turns the sandbox on, so each step runs under bubblewrap and can write only its
own run. [Sandboxing local runs](sandbox.md) lists what a step can read and write. The script:

- installs bubblewrap
- on Ubuntu 23.10 and later, installs the AppArmor profile that lets bwrap create user
  namespaces ([What bubblewrap needs on Linux](sandbox.md#prepare-a-linux-host-for-the-sandbox))
- runs `tsune init --sandbox`, which sets `sandbox.enabled: true` in `runner.yaml`
- installs Claude Code and Codex as root under `/opt/tsune-agents`, where the runner's user can
  run them but not change them. No job can then replace what a later job runs.

The runner's unit leaves out the systemd settings that would stop bwrap from mounting `/proc` for a
step.

## Limits

- If bwrap cannot sandbox a step, the runner refuses to start. `journalctl -u tsune-runner`
  shows why.
- Run one control plane for each database.
