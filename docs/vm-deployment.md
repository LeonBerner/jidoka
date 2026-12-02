# Run Jidoka on a VM

A VM can host the control plane and a runner, or only a runner. Use a dedicated unprivileged
account on a trusted Linux VM. Nothing on the VM needs to be reachable from the internet:
the control plane listens on `127.0.0.1`, you reach the UI over SSH, and Jidoka polls
GitHub and Linear rather than taking webhooks.

## Set up with the script

As root, on Ubuntu or Debian, replacing `v0.5.0` with the published release tag you want:

```sh
JIDOKA_VERSION=v0.5.0 bash scripts/setup-vm.sh
```

It installs Jidoka, Git, the GitHub CLI, Claude Code and Codex, runs `jidoka init` as the
`jidoka` user in `/home/jidoka`, and installs the systemd services, which run from that
directory. It prints the remaining steps. To keep the config in git, make `/home/jidoka`
a checkout of your repository before running the script; `init` keeps files that exist.

## Or build from source

To run code from `main` that is not in a release yet, build it on the VM instead. As root,
with Go installed:

```sh
apt-get install -y ca-certificates curl git gh
git clone https://github.com/LeonBerner/jidoka.git /usr/local/src/jidoka
cd /usr/local/src/jidoka
go build -o /usr/local/bin/jidoka ./cmd/jidoka
useradd --create-home --shell /bin/bash jidoka
runuser -u jidoka -- env HOME=/home/jidoka bash -c 'curl -fsSL https://claude.ai/install.sh | bash'
ln -sfn /home/jidoka/.local/bin/claude /usr/local/bin/claude
runuser -u jidoka -- env HOME=/home/jidoka bash -c 'cd && jidoka init'
install -d -m 0700 /etc/jidoka
install -m 0600 /dev/null /etc/jidoka/control-plane.env
install -m 0600 /dev/null /etc/jidoka/runner.env
install -m 0644 deploy/systemd/jidoka-control-plane.service deploy/systemd/jidoka-runner.service /etc/systemd/system/
systemctl daemon-reload
systemctl enable --now jidoka-control-plane
```

To update later, pull, build and restart both services:

```sh
cd /usr/local/src/jidoka && git pull --ff-only && go build -o /usr/local/bin/jidoka ./cmd/jidoka
systemctl restart jidoka-control-plane jidoka-runner
```

## Configure it

As the `jidoka` user (`su - jidoka`), in `/home/jidoka`:

1.  In `config.yaml`, set `github.handle` and list the repositories jobs may work on in
    `github.repositories`.
2.  Set up a [GitHub App](github-app.md), so each run gets a token for its own repository
    that lasts an hour. Put its key at `/home/jidoka/.jidoka/github-app.pem` and add
    `github.app` to `config.yaml`.
3.  Choose how the agent signs in. To use a Claude login, set `env: []` and `login: true`
    in `runner.yaml`, then run `claude` once as the `jidoka` user and sign in. To use an
    API key instead, keep `env: [ANTHROPIC_API_KEY]` and put the key in
    `/etc/jidoka/runner.env`. See [Credentials](credentials.md).

Then, as root, start the runner and check both services:

```sh
systemctl restart jidoka-control-plane
systemctl enable --now jidoka-runner
systemctl status jidoka-control-plane jidoka-runner
```

Later edits to `config.yaml` (repositories, automations, GitHub Issues, Linear mapping,
`github.auto_merge`, `github.steward_retries`) or files under `factory/` can be applied live
without restarting the control plane or interrupting running jobs:

```sh
su - jidoka -c 'cd && jidoka reload'
```

Changes to `server.listen`, `server.public_url`, `server.trusted_proxy_hops`,
`server.database`, `server.tls_cert`, `server.tls_key`, `auth.*`, `notify.webhook`, or
`/etc/jidoka/*.env` still require a service restart (`jidoka reload` names any setting
that needs one).

## Credentials

Secrets go in two files that only root can read. systemd passes them to the services.
Neither needs a GitHub token when a GitHub App is set.

| File | Holds |
| --- | --- |
| `/etc/jidoka/control-plane.env` | `GH_TOKEN` for the bot (and [GitHub Issues](github-issues.md)), only without a GitHub App. `LINEAR_CLIENT_ID` and `LINEAR_CLIENT_SECRET`, to [start jobs from Linear](linear.md#set-it-up) |
| `/etc/jidoka/runner.env` | The variables listed in `env` in `runner.yaml`, such as `ANTHROPIC_API_KEY`. `GH_TOKEN` only without a GitHub App |

See [Credentials](credentials.md).

## Reach the UI

Keep the control plane on `127.0.0.1` and forward its port over SSH. On your own computer,
run this and leave it open:

```sh
ssh -N -L 7331:127.0.0.1:7331 USER@VM_HOST
```

`-N` runs no command on the VM, and `-L` sends `127.0.0.1:7331` on your computer to the
same address on the VM. To make it short, add the VM to `~/.ssh/config`:

```text
Host jidoka
  HostName VM_HOST
  User root
  LocalForward 7331 127.0.0.1:7331
```

Then `ssh -N jidoka` opens the tunnel.

Create a token for yourself on the VM. It prints once, so copy it:

```sh
su - jidoka -c 'jidoka token create your-name'
```

Open `http://127.0.0.1:7331` and sign in with the token.

## Check it works

- The **Runners** page shows the runner, with its free slots.
- `systemctl status jidoka-control-plane jidoka-runner` shows both as active.
- `journalctl -u jidoka-runner -f` follows the runner as it works, and
  `journalctl -u jidoka-control-plane -f` follows the control plane.

For a first real job, select **New job**, pick a repository and give it a small prompt, such
as adding a section to the README. The job page shows each step as it runs, and the job
ends with a pull request, which merges once its checks pass when `github.auto_merge` is on. If it fails, the page shows which step failed and why.

## Move an old install

An install from before this layout keeps TOML config in `~/.jidoka`. To move it:

1.  Run `jidoka init` in `/home/jidoka` for the new files.
2.  Copy your settings from `~/.jidoka/config.toml` and `runner.toml` into
    `config.yaml` and `runner.yaml`, and your pipelines into `factory/pipelines/*.yaml`.
3.  Stop both services. Move `~/.jidoka/server/tickets.db` to `.jidoka/tickets.db`
    and `~/.jidoka/runner.token` to `.jidoka/runner.token`, replacing the new ones,
    so job history and tokens carry over.
4.  Start both services.

## A runner on another machine

Set `listen` to a private address on the control plane, and create a token for the runner.
On the other machine, set `control_plane` and `token_file` in `runner.yaml`. See
[Runners](runners.md). The runner dials out, so it needs no inbound route.

## Upgrade

As root, keep the old binary and update in place with `jidoka update` (or `jidoka update --nightly` for the latest nightly build from `main`; `upgrade` is an alias):

```sh
cp -p /usr/local/bin/jidoka /usr/local/bin/jidoka.previous
jidoka update            # or: jidoka update --nightly
```

If you are installing a binary you built yourself instead of a GitHub release, copy it in place with the same owner and mode:

```sh
cp -p /usr/local/bin/jidoka /usr/local/bin/jidoka.previous
install -o root -g root -m 0755 ./jidoka /usr/local/bin/jidoka
```

When no job is running, restart both services and check that `/healthz` reports the new version:

```sh
systemctl restart jidoka-control-plane jidoka-runner
curl -fsS http://127.0.0.1:7331/healthz
```

Then check the runner's token. A token made before tokens had roles shows the role `any`.
It still takes runs, but it can also sign in to the web app and use the API. List the tokens:

```sh
su - jidoka -c 'jidoka token list'
```

If the runner's token shows `any`, give the runner a token with the runner role. Write it to
the runner's token file, restart the runner, then revoke the old token by its name. Here it
is `local`:

```sh
su - jidoka -c 'umask 077; jidoka token create local-runner --runner > .jidoka/runner.token'
systemctl restart jidoka-runner
su - jidoka -c 'jidoka token revoke local'
```

To roll back, install the previous binary the same way and restart both:

```sh
install -o root -g root -m 0755 /usr/local/bin/jidoka.previous /usr/local/bin/jidoka
systemctl restart jidoka-control-plane jidoka-runner
```

## Back up

Back up `.jidoka/tickets.db` with a consistent SQLite copy, and your factory
directory. GitHub holds branches and pull requests, but not job history or the ledger.
Run one control plane per database.
