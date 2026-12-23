# Run Jidoka on a VM

A trusted Linux VM can host the control plane and a runner, or only a runner. Each one runs as
its own unprivileged account: `jidoka` for the control plane and `jidoka-runner` for the runner.
Nothing on the VM needs to be reachable from the internet. The control plane listens on
`127.0.0.1`, you reach the web app over SSH, and Jidoka polls GitHub and Linear and takes no
webhooks.

## Install with the script

To keep the configuration in git, make `/home/jidoka` a checkout of your repository before you
run the script. `jidoka init` keeps files that exist.

1. As root, on Ubuntu or Debian, run the setup script. Replace `v0.9.0` with the published release tag that you want:<!-- x-release-please-version -->

   <!-- x-release-please-start-version -->
   ```sh
   JIDOKA_VERSION=v0.9.0 bash scripts/setup-vm.sh
   ```
   <!-- x-release-please-end -->

   The script prints the steps that remain. They are the steps in
   [Configure Jidoka](#configure-jidoka).

## Build from source instead

To run code from `main` that is not in a release yet, build Jidoka on the VM. These commands do
not turn on the [sandbox](#the-sandbox-on-a-vm), which the script turns on.

1. As root, with Go and Node.js installed at the versions in
   [`.tool-versions`](../.tool-versions), run:

   ```sh
   apt-get install -y ca-certificates curl git gh
   git clone https://github.com/LeonBerner/jidoka.git /usr/local/src/jidoka
   cd /usr/local/src/jidoka
   (cd internal/controlplane/web && npm ci && npm run build)
   go build -tags webapp -o /usr/local/bin/jidoka ./cmd/jidoka
   useradd --create-home --shell /bin/bash jidoka
   useradd --create-home --shell /bin/bash jidoka-runner
   chmod 0700 /home/jidoka /home/jidoka-runner
   runuser -u jidoka-runner -- env HOME=/home/jidoka-runner bash -c 'cd && curl -fsSLo claude-install.sh https://claude.ai/install.sh && bash claude-install.sh'
   runuser -u jidoka -- env HOME=/home/jidoka bash -c 'cd && jidoka init'
   install -d -o jidoka-runner -g jidoka-runner -m 0700 /home/jidoka-runner/.jidoka
   install -o jidoka-runner -g jidoka-runner -m 0600 /home/jidoka/runner.yaml /home/jidoka-runner/runner.yaml
   install -o jidoka-runner -g jidoka-runner -m 0600 /home/jidoka/.jidoka/runner.token /home/jidoka-runner/.jidoka/runner.token
   rm /home/jidoka/runner.yaml /home/jidoka/.jidoka/runner.token
   install -d -m 0700 /etc/jidoka
   install -m 0600 /dev/null /etc/jidoka/control-plane.env
   install -m 0600 /dev/null /etc/jidoka/runner.env
   install -m 0644 deploy/systemd/jidoka-control-plane.service deploy/systemd/jidoka-runner.service /etc/systemd/system/
   systemctl daemon-reload
   systemctl enable --now jidoka-control-plane
   ```

2. Continue with [Configure Jidoka](#configure-jidoka).

## Configure Jidoka

Each step runs in the sandbox with a private home. A Claude login saved in `~/.claude` does not
reach it, so the runner needs a key or a token for the agent.

1. Run `su - jidoka`. You are in `/home/jidoka`.
2. In `config.yaml`, set `github.handle`, and list the repositories that jobs can work on in
   `github.repositories`.
3. Set up a [GitHub App](github-app.md). Each run then gets a token for its own repository that
   lasts an hour.
4. Put the app's key at `/home/jidoka/.jidoka/github-app.pem`, and add `github.app` to
   `config.yaml`. The key can also come from a
   [password manager](github-app.md#read-the-key-from-a-password-manager).
5. Run `exit`, and then `su - jidoka-runner`. You are in `/home/jidoka-runner`.
6. In `runner.yaml`, keep `ANTHROPIC_API_KEY` in `credentials`. For a Claude subscription, run
   `/opt/jidoka-agents/.local/bin/claude setup-token`, and name `CLAUDE_CODE_OAUTH_TOKEN` there
   instead.
7. Run `exit`. As root, put the key or the token in `/etc/jidoka/runner.env`. The runner keeps
   it from the steps, as [Credentials](credentials.md) describes.
8. Without a GitHub App, put `GH_TOKEN` for the bot in both files that
   [Credential files](#credential-files) lists.
9. Without a GitHub App, check that the runner reaches a repository:
   `su - jidoka-runner -c 'set -a; . /etc/jidoka/runner.env; jidoka runner check --repo owner/name'`.
10. Restart the control plane, start the runner and check both services:

    ```sh
    systemctl restart jidoka-control-plane
    systemctl enable --now jidoka-runner
    systemctl status jidoka-control-plane jidoka-runner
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
   su - jidoka -c 'jidoka token create your-name'
   ```

3. Open `http://127.0.0.1:7331` and sign in with the token.

To make the tunnel command short, add the VM to `~/.ssh/config`:

```text
Host jidoka
  HostName VM_HOST
  User root
  LocalForward 7331 127.0.0.1:7331
```

Then `ssh -N jidoka` opens the tunnel.

## Check that it works

1. Open the Runners page. It shows the runner, with its free slots.
2. Run `systemctl status jidoka-control-plane jidoka-runner`. It shows both services as active.
3. To follow the runner as it works, run `journalctl -u jidoka-runner -f`. For the control plane,
   run `journalctl -u jidoka-control-plane -f`.
4. Select New job, pick a repository and give it a small prompt, such as adding a section to the
   README. The job page shows each step as it runs.
5. Wait for the pull request at the end of the job. If the project's `auto_merge` is on, the pull
   request merges when its checks pass. Otherwise it waits for a person.

If the job fails, the job page shows which step failed and why.

## Apply a configuration change

1. Edit `config.yaml` or the files under `factory/` as the `jidoka` user.
2. Reload the control plane:

   ```sh
   su - jidoka -c 'cd && jidoka reload'
   ```

   The reload does not restart the control plane or interrupt running jobs.
3. If the change is in a setting that [needs a restart](#settings-that-need-a-restart), restart
   the service instead. `jidoka reload` names any setting that needs one.

## Add a runner on another machine

1. On the control plane, set `listen` to a private address.
2. If you do not set `public_url`, also set `auth.allow_token_only_public: true`. To put HTTPS in
   front instead, read [Reach Jidoka from another device](remote-access.md).
3. Create a token for the runner with `jidoka token create <name> --runner`.
4. On the other machine, set `control_plane` and `token_file` in `runner.yaml`.
   [Runners](runners.md) describes the other settings.

The runner dials out, so it needs no inbound route.

## Give an existing runner its own user

An install from before the runner had its own user runs both services as `jidoka`.

1. As root, run the setup script again, from a release that has `jidoka-runner`. The script
   installs the units from the release that you name.
2. Add `sandbox: {enabled: true}` to `/home/jidoka-runner/runner.yaml`. A `runner.yaml` that the
   script moves keeps its own `sandbox` setting.
3. Give the runner a credential, as in [Configure Jidoka](#configure-jidoka).
4. Restart the runner with `systemctl restart jidoka-runner`.
5. When nothing uses them, remove `/home/jidoka/.claude` and `/home/jidoka/.codex`.

The script creates `jidoka-runner` and installs Claude Code and Codex under `/opt/jidoka-agents`.
It moves `runner.yaml` and the runner's token, and removes the old `/usr/local/bin/claude` and
`codex` links. It also installs the hardened services.

## Update Claude Code and Codex

1. As root, run the setup script again.

Claude Code and Codex do not update themselves, because the runner's user cannot write where they
are installed.

## Upgrade Jidoka

1. To install a GitHub release, keep a copy of the old binary as root, and update in place with
   `jidoka update`:

   ```sh
   cp -p /usr/local/bin/jidoka /usr/local/bin/jidoka.previous
   jidoka update
   ```

2. To install a binary that you built yourself instead, keep a copy of the old binary. Copy the
   new one in place with the same owner and mode:

   ```sh
   cp -p /usr/local/bin/jidoka /usr/local/bin/jidoka.previous
   install -o root -g root -m 0755 ./jidoka /usr/local/bin/jidoka
   ```

3. When no job is `running`, restart both services, and check that `/healthz` reports the new
   version:

   ```sh
   systemctl restart jidoka-control-plane jidoka-runner
   curl -fsS http://127.0.0.1:7331/healthz
   ```

4. List the tokens:

   ```sh
   su - jidoka -c 'jidoka token list'
   ```

5. If the runner's token shows the role `any`, give the runner a token with the runner role. The
   commands write it to the runner's token file and restart the runner. Then they revoke the old
   token by its name, here `local`:

   ```sh
   su - jidoka -c 'jidoka token create local-runner --runner' | \
     runuser -u jidoka-runner -- sh -c 'umask 077; cat > /home/jidoka-runner/.jidoka/runner.token'
   systemctl restart jidoka-runner
   su - jidoka -c 'jidoka token revoke local'
   ```

A token made before tokens had roles shows the role `any`. It still takes runs, but it can also
sign in to the web app and use the API.

### Upgrade a build from source

1. Pull, build and restart both services:

   ```sh
   cd /usr/local/src/jidoka && git pull --ff-only
   (cd internal/controlplane/web && npm ci && npm run build)
   go build -tags webapp -o /usr/local/bin/jidoka ./cmd/jidoka
   systemctl restart jidoka-control-plane jidoka-runner
   ```

### Roll back

1. Install the previous binary, and restart both services:

   ```sh
   install -o root -g root -m 0755 /usr/local/bin/jidoka.previous /usr/local/bin/jidoka
   systemctl restart jidoka-control-plane jidoka-runner
   ```

## Back up

1. Back up `.jidoka/jobs.db` with a consistent SQLite copy.
2. Back up your factory directory.

GitHub holds the branches and the pull requests, but not the job history or the ledger.

## Credential files

Secrets go in two files that only root can read. systemd passes them to the services. Neither file
needs a GitHub token when a GitHub App is set. [Credentials](credentials.md) describes how the
runner keeps them from steps.

| File | Holds |
| --- | --- |
| `/etc/jidoka/control-plane.env` | `GH_TOKEN` for the bot and for [GitHub Issues](github-issues.md), only without a GitHub App. `LINEAR_CLIENT_ID` and `LINEAR_CLIENT_SECRET`, to [start jobs from Linear](linear.md#set-it-up) |
| `/etc/jidoka/runner.env` | The variables that `credentials` and `env` name in `runner.yaml`, such as `ANTHROPIC_API_KEY`. `GH_TOKEN` only without a GitHub App |

## Settings that need a restart

A reload applies changes to `config.yaml` and to the files under `factory/`. In `config.yaml`
these include the repositories, automations, GitHub Issues, the Linear mapping, a project's
`auto_merge` and `github.steward_retries`. A change to these settings still needs a restart:

- `server.listen`, `server.public_url`, `server.trusted_proxies` and `server.database`
- `server.tls_cert` and `server.tls_key`
- `auth.*`
- `notify.webhook`
- `/etc/jidoka/*.env`

## How it works

### Accounts

Without the sandbox, an agent can read anything its account can read. A separate account for the
runner keeps the control plane's database, its environment and its GitHub App key out of the
agent's reach.

### What the setup script does

The script installs Jidoka, Git and the GitHub CLI. It installs Claude Code and Codex for the
`jidoka-runner` user. It runs `jidoka init` as the `jidoka` user in `/home/jidoka`. It moves
`runner.yaml` and the runner's token to `/home/jidoka-runner`. Then it installs the hardened
systemd services, which run from those directories.

### The sandbox on a VM

The setup script turns the sandbox on, so each step runs under bubblewrap and can write only its
own run. [Sandboxing local runs](sandbox.md) lists what a step can read and write. The script:

- installs bubblewrap
- on Ubuntu 23.10 and later, installs the AppArmor profile that lets bwrap create user
  namespaces ([What bubblewrap needs on Linux](sandbox.md#prepare-a-linux-host-for-the-sandbox))
- runs `jidoka init --sandbox`, which sets `sandbox.enabled: true` in `runner.yaml`
- installs Claude Code and Codex as root under `/opt/jidoka-agents`, where the runner's user can
  run them but not change them. No job can then replace what a later job runs.

The runner's unit leaves out the systemd settings that would stop bwrap from mounting `/proc` for a
step.

## Limits

- If bwrap cannot sandbox a step, the runner refuses to start. `journalctl -u jidoka-runner`
  shows why.
- Run one control plane for each database.
