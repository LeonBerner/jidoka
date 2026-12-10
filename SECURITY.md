# Security

## Reporting

Do not open a public issue for an unpatched vulnerability. Open a
[private vulnerability report](https://github.com/LeonBerner/jidoka/security/advisories/new) with the affected revision,
impact, reproduction steps, and any suggested mitigation. Do not include real
credentials or private repository data.

You should receive an acknowledgement within seven days. The maintainer will
coordinate remediation and disclosure after the report is understood.

## Supported versions

Jidoka is under active development. Only the latest release and the latest
commit on `main` receive security fixes. The Go version in `go.mod` is the minimum
supported toolchain. Dependency and toolchain minimums may increase when a security fix
requires it.

## Trust model

**A step can do whatever the GitHub login allows.** Issue text, PR comments and repository
files can be written by outsiders, and that text can steer an agent in a step. Only signed-in users
start work, but that limits who starts work, not what an issue says. The real limits are
the login's permissions and branch protection. On a repository that accepts outside pull
requests, automatic merging needs branch protection with human review.

**Steps can read their credentials.** Every step can read its forge token
(`JIDOKA_FORGE_TOKEN`, and `GH_TOKEN` on GitHub) and every variable in the runner's `env`. Use dedicated service accounts with narrow scopes and provider spend limits. Every
`GH_TOKEN` should be fine-grained, limited to connected repositories, without admin rights,
and belong to the bot. Run output, a run's result and error, gate details and tracker comments
show `***` in place of the forge token, the values of a local runner's `env`, and tokens of a
known shape: GitHub, Anthropic and OpenAI keys, Jidoka tokens, AWS key IDs and private key
blocks. A Docker, Kubernetes or E2B runner masks the forge token and those shapes, but cannot
tell which of its container's variables hold secrets. Masking hides an accident, not a step
that wants a secret out: it can encode the value, or send it over the network.

**One token reaches many repositories.** A prompt injection in one repository can reach any
other repository the token covers. Run one deployment per trust domain. A
[GitHub App](docs/github-app.md) removes this: each run's token reaches its own repository
alone, cannot change workflows or settings, and expires after an hour. The app's private key
stays on the control plane.

**Jidoka tokens are powerful.** A person's token can read run history and assign work that
tells an agent to reveal its runner's credentials. Treat it as equal to the GitHub login and the
model credential. A runner's token (`--runner`) can only take runs, which carry their GitHub
token, and report on its own runs. It takes only the runs that the labels and isolation of its
first contact match, so a stolen one cannot claim runs meant for other runners. Give each person and runner their own, so it can be revoked
with `jidoka token revoke`. Tokens are stored as hashes.

**People are known by their account ID.** A login can be renamed and then taken by someone
else, so Jidoka never decides who someone is by it. A GitHub sign-in, an invite,
`auth.bootstrap_admin` and the `allowed_users` of GitHub and Forgejo issues name each person by
the numeric user ID their forge gives them, and Linear's `allowed_users` by Linear's user ID. An
invite is redeemed only through its link.

**The control plane may face the internet.** The [Cloud Run deploy](docs/cloud-run.md) gives
it a public HTTPS address, and the [VM deploy](docs/vm-deployment.md) keeps it on `127.0.0.1`,
reached over SSH. Both are supported. With a public `server.public_url`, the control plane
refuses to start unless the address is `https://`, so tokens and sessions never cross the
internet in the clear, and GitHub sign-in is on (`auth.github.enabled`) or
`auth.allow_token_only_public: true` says token sign-in alone is intended. Every route needs a
session or a token, except `/healthz`, which then reports no version, sign-in, and the web
app's own files. Sign-in attempts are limited per address across every replica, session
cookies are `Secure` and `__Host-` over HTTPS, and tokens can be scoped, made to expire and
revoked. A control plane that listens beyond `127.0.0.1` without `server.public_url` gets none
of these checks, so set it to the address people use. A public control plane is as exposed as
any sign-in page: run the latest release, which is the only one that gets security fixes.

**Linear is read by polling.** Jidoka calls Linear; Linear never calls Jidoka, so
nothing about Linear needs a public route. The Linear app's client secret and its token stay
in the control plane's environment and memory, and the agent never gets them or any other way
to write to Linear. Only the Linear users in `linear.allowed_users` can start a job, and the
issue's text becomes its prompt.
See [Linear](docs/linear.md).

**Local runners.** By default, a step can read and write anything its OS user can. Concurrent
runs under one OS user can read each other's files and environments, and the agent has open
network access. Use a dedicated OS account. If a runner shares an OS user with the control
plane, an agent can read and change its database. The [VM setup](docs/vm-deployment.md) runs
the runner as `jidoka-runner`, apart from the control plane's `jidoka`.

**The local sandbox.** `sandbox.enabled: true` in `runner.yaml` runs every step under a
Seatbelt profile on macOS and under bubblewrap on Linux. It is off by default, and the
[VM setup](docs/vm-deployment.md) turns it on, with the agents installed where no step can
change them. With it on, a
step cannot read other runs, `.jidoka/`, the runner's token or your home directory, apart from
the home directories on its `PATH` and the paths you allow. It cannot reach container engines.
On macOS it also cannot reach a Unix socket, such as an ssh agent, outside its run and its
`sandbox.write` paths. See [Sandboxing local runs](docs/runners.md#sandboxing-local-runs) for
what a step can read and write. The sandbox has these gaps:

- The network is open. A step can reach any host over IP, so it can send out whatever it can
  read. It can also reach services that listen on the host's `localhost`.
- On macOS, a step can list the host's processes with tools such as `pgrep` and `lsof`, and
  read the metadata of any path, such as its size and dates, even where it cannot read the
  contents. On Linux, a step sees only its own processes, and a path outside the sandbox is
  missing.
- On Linux, a step can reach a Unix socket at any path it can see, the paths in `sandbox.read`
  included. It shares the host's network, so it can also reach an abstract Unix socket, which
  has no path, such as an X server's.
- On Linux, a denied path is hidden only if it exists when the step starts.
- The keychain is not closed off on macOS. The profile allows the macOS security services that
  TLS needs, and a step's keychain queries reach them. Do not rely on the sandbox to hide
  keychain items from a step.
- A runner that runs as root gives its steps root's access to every file they can see, such as
  `/etc/shadow` on Linux. Run the runner as its own unprivileged user.
- With `login: true` and the sandbox, a step can read and use the logins the runner copied into
  its private home, and it can send them out over the open network. The runner copies only the
  Codex and Pi login files and the paths you list in `login.copy`, and never copies anything
  back, so a step cannot change your real home. A Codex or Pi login that refreshes inside a run
  can still invalidate your own copy. See [Login mode](docs/credentials.md#login-mode).
- `login: true` without the sandbox gives a step your real home, as it did before. The sandbox
  is what keeps a login run away from the rest of your home.

The sandbox protects against accidents and against an agent that reads local secrets. It does
not protect against a kernel exploit. For untrusted repositories, use the Docker runner with
`runtime: runsc` (gVisor), the Kubernetes runner or the E2B runner.

**Kubernetes runners.** Each run is a gVisor Job with no service account token. An init
container with no credentials proves the network is locked down before the Secret or the
run's GitHub token enters the Pod. The token goes only to the agent container, once it starts,
and is removed from the shared volume as soon as the run reads it. The egress proxy blocks all but listed hosts. It does not stop data leaving through
an allowed service, such as a push to another repository on `github.com`.

**E2B runners.** Each run is its own E2B sandbox, a Firecracker microVM that E2B hosts, which
the runner kills when the run ends. The E2B API key stays with the runner: it goes only to E2B's
API, never into a sandbox, and `runner.yaml` refuses it in `env`. The run's token and `env`
values reach only that run's sandbox, as its process's environment, and `request.json` holds no
token. A sandbox reaches the whole internet unless `allowed_hosts` is set. Even then, E2B matches
a host name only for HTTP on port 80 and TLS on port 443, allows all traffic to its DNS server
`8.8.8.8`, and does not cover QUIC. Allowing a host on a shared CDN can allow other destinations on it.
This is weaker than the Kubernetes egress proxy. See
[What allowed_hosts can restrict](docs/runners.md#what-allowed_hosts-can-restrict). E2B, as the
host, can see what a run does.

## Local data

Jidoka state defaults to `.jidoka/` beside its config. Protect this directory and keep
it out of git, which `jidoka init` does with `.gitignore`. It holds the job database,
run history and the runner token.
