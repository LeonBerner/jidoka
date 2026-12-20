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

This section says what Jidoka enforces today and what it leaves to you. Where Jidoka does not
protect something, it says so.

### Who can do what

| Who | Can | Cannot |
| --- | --- | --- |
| Admin | Everything a member can, plus settings, projects, tokens, the team, runners, evals and deleting jobs | Take runs |
| Member | Everything a viewer can, plus cancel jobs. In a repository their own forge account may write to: start, rerun and reply to jobs, decide gates, merge held pull requests and save automations | Change settings, tokens or the team. Have Jidoka write where they may not |
| Viewer | In a repository their own forge account may read: read its jobs, with their prompts, output, events and saved patches, and its insights and automations. Also runners and pipelines | Start, stop or decide anything. Read settings, tokens or the team. Read what is of another repository |
| Runner token | Take runs it matches and report on the runs it holds | Anything a person can do |
| Anyone who can write on a tracker or forge | Write issue text, comments and files that a step's agent reads | Start a job or reply to one, unless they are a team member who may write to the repository or, on Linear, in `linear.allowed_users` |

**Nobody reads more in Jidoka than on the forge.** A person sees only what is of the repositories
their own linked account may read
([ADR 0027](docs/adr/0027-the-forge-decides-who-may-read-a-repositorys-jobs.md)):

- The rest is left out of lists, counts and insights, and asking for one of its jobs or runs answers
  that there is none. The web app, the API, MCP and live updates all go by this. A team member's API
  token reads what that member may.
- Someone with no linked account, or whose account is gone, sees no repository.
- An answer stands for an hour, so someone who loses or gets access on the forge can wait that long
  for it to count. While the forge is down the last answer stands for up to two hours. After that, or
  when there is none, the repository is hidden.
- An admin of Jidoka, and a token made on the host with `jidoka token`, read every repository.
- A pipeline's definition and the factory's changes are not of a repository, so everyone signed in
  reads them.

Whoever may read a repository reads everything its steps printed, with the secrets in
[What a step holds](#what-a-step-holds) masked. On a public repository that is every member and viewer
with a linked account there, so do not make someone a viewer who should not see such output. That
includes the name of the project's [home repository](docs/configuration.md#home-repositories) and what
a run quotes from it: Jidoka does not ask whether a reader of the job may read the home repository too.
In the same way, whoever may read a home repository sees what its jobs quote from the projects they read,
and whoever may read a project sees what a linked job there quotes from the home's other projects.

**Nobody gets more from Jidoka than from the forge.** Jidoka writes with its own account, which may
do more than the person who asks. So before it acts, it asks the forge whether that person's own
linked account may write to the repository
([ADR 0024](docs/adr/0024-the-forge-decides-who-may-have-jidoka-write.md)):

- When the project has a home repository, it asks in the same places whether that person may read it.
- A run in a home repository gets a token only for the projects that person may read. Jidoka asks as
  the run starts and each time it makes new tokens, with an answer that may be an hour old, which is
  how long such a token lasts.
- A [linked job of work planned in a home repository](docs/factory.md#the-other-linked-jobs-of-the-same-work)
  reads the home's other projects in the same way, and the open branches of the work's other linked
  jobs in them. That code is another agent's and not reviewed, and a step that runs it runs it with
  what the run already has. An ordinary job, a merge gate run and an eval job read no project but
  their home. A private project can end up quoted in a pull request of a public project of the same
  home, so start and reload warn about each such pair, as they do about a private home.
- A [trigger step with `from`](docs/factory.md#linked-jobs-from-a-file) starts the linked jobs that a
  file a step wrote lists. Jidoka starts them only in the job's own repository and the projects that
  name it as their home repository, only with the pipelines and at most as many as the step says,
  and asks about each repository as each job starts. An entry can list jobs that start when its
  own job's pull request opens or merges. Those are checked with the rest, `max` counts them, and
  each is checked against the home repository again when it starts, so a project taken out of the
  home since the plan gets none. A job that acts for the operator, for a tracker
  such as Linear or for an app in `allowed_apps` is not asked about, so for it the projects of the
  home repository are the only limit on where its plan can start work. Text in an issue can steer a
  plan, so put a [gate](docs/factory.md#approval-gates) before such a trigger, and name a project's
  home repository only where that is fine. The gate shows the jobs the file lists, as they stood when
  the run paused, and a step that changes the file after the gate starts none of them.
- The issue a plan works on is named in its linked jobs' pull requests, and their merges are listed
  in one comment on it. A pull request in a public project never names the issue of a home that is
  not public, nor when Jidoka cannot tell, and a comment on a public issue names no pull request of a
  repository that is not public.
- It asks when someone starts, reruns or replies to a job, decides a gate, merges a held pull
  request, or saves or runs an automation, and at each scheduled start and linked job. A team
  member's API token counts as that member.
- It asks again as each run starts, before each step of a local runner, at each heartbeat of a
  running run, and before Jidoka merges. A run stops when its person loses write access.
- No linked account is a refusal, and so is no answer from the forge. A run that is already going
  is not stopped for lack of an answer, but a local runner starts no further step without one. A
  forge's answer is kept for a short time, so a change can take that long to count.
- An admin of Jidoka is not asked about, nor is a token made on the host with `jidoka token`, nor
  a Linear user in `linear.allowed_users`. Give those only to people who may write everywhere.
- Someone who may not read the repository is told that the job or automation does not exist.
- The audit log has each refusal as `forge.write.refused`, with who, where and why. One that
  repeats, such as a schedule's, is there once an hour.

**An approval covers what was there.** A gate's approval keeps the commit the job's branch had, and
a push before the next run starts cancels it. A label covers the issue's title and description as
they were when it went on.

**People are known by their account ID.** A login can be renamed and then taken by someone
else, so Jidoka never decides who someone is by it. A GitHub sign-in, an invite,
`auth.bootstrap_admin` and a label on a GitHub or Forgejo issue name each person by the numeric
user ID their forge gives them, and Linear's `allowed_users` by Linear's user ID. An
invite is redeemed only through its link.

**A proxy's word counts only with its secret.** With `auth.proxy.header`, the proxy in front
signs in the member a header names, by GitHub user ID with `match: github-id` or by email with
`match: email`. `match` has no default, and `github-id` is refused with a header that holds a
login, since a person can rename their login to another member's user ID; that check knows
header names, not what they hold. Jidoka takes the header only with `JIDOKA_PROXY_SECRET`,
since an agent's step or a forwarded peer can share the proxy's address, and also only from
`server.trusted_proxies` when that lists any address. The secret does not make an address safe
to trust for `X-Forwarded-For`, so a proxy on Jidoka's own machine leaves the list empty. It
removes the header from every other request, adds no member from it, and refuses a person who
is not one. The secret proves only that a request came through the proxy, not who set the
header, so the proxy must replace a header the browser sent on every path. An email is only as
sure as the proxy's sign-in, and an address can be given to someone else later. Use
`github-id` when the proxy can send the GitHub user ID, and `email` otherwise. See
[Sign people in at the proxy](docs/remote-access.md#sign-people-in-at-the-proxy).

**Tokens belong to people.** A token belongs to whoever was shown its secret. Disabling that
person revokes their tokens and ends their sessions, and a role change revokes any token the
new role could not hold. Only admins make tokens. Tokens are stored as hashes, and can be
scoped (`read` or `run`), made to expire and revoked with `jidoka token revoke`. A token made
with `jidoka token create` belongs to no one, so revoke it by hand when its holder leaves.

### What a step holds

**On a local, Docker or Kubernetes runner, steps hold placeholders.** Issue text, comments and repository files
can be written by outsiders, and that text can steer the agent in a step. So the runner keeps the
forge token and every key in its `credentials` to itself. A step sees a random placeholder in each
variable (`JIDOKA_FORGE_TOKEN`, `GH_TOKEN`, `ANTHROPIC_API_KEY`), and the runner's egress proxy puts
the value in a request only when it goes to a host that credential is bound to. The placeholders
work for one run. See [Keep keys out of steps](docs/credentials.md#keep-keys-out-of-steps).

| Runner | The forge token | Model keys and other secrets |
| --- | --- | --- |
| Local with the sandbox or `step_users`, and [one container](docs/docker.md) | Kept from steps | Kept, when in `credentials`. A step can read what is in `env` |
| Docker | Kept from steps | The same |
| Local with neither | A placeholder, but a step runs as the runner's own user, so it can read the runner's files and process. The runner warns at start | The same |
| Kubernetes | Kept from steps | Kept, when in `credentials`. A step can read what is in `env` |
| E2B | Steps can read it | Steps can read them |

**A step can still use what it cannot read.** While its run lasts, a step can spend on the model key
and do whatever its forge token allows, whatever the factory and Jidoka's merge rules say. What it
cannot do is take the credential away and use it later or elsewhere. The proxy hides a value that a
host sends back, but only where it appears as it is, not where the host encodes it. So limit what
each credential allows:

- Use a dedicated bot account. Give it write access, not admin, so it cannot get around branch
  protection.
- Make every `GH_TOKEN` fine-grained and limited to the connected repositories.
- Set spend limits with each model provider.

**An agent's token only reads, where the forge can make one.** An agent, whether an `agent:` step
or one a script starts with `jidoka agent`, gets a second token for the job's repository that only
reads, so the forge refuses a push, a comment or a merge it makes itself. Only `run:` steps, such as
the one that runs `jidoka push` and `jidoka pr open`, hold the token that writes. With a
[GitHub App](docs/github-app.md) the control plane makes it. Without one the runner's
`JIDOKA_READ_TOKEN` is it, and without that, and on Forgejo, agents keep the token that writes. A
script holds the token that writes while its agent runs, and a later step runs what an agent left in
the workspace, so this makes a deliberate push harder, not impossible. See
[Which token an agent gets](docs/credentials.md#which-token-an-agent-gets).

**One token reaches many repositories.** A prompt injection in one repository can reach any
other repository the token covers. Run one deployment per trust domain. A
[GitHub App](docs/github-app.md) removes this: each run's token reaches its own repository
alone, cannot change workflows or settings, and expires after an hour. The app's private key
stays on the control plane.

**A run reads its home repository, or the projects of one, and no other repository.** A run whose project has a
[home repository](docs/configuration.md#home-repositories) gets a second token for it. With a GitHub
App that token can only read code, there and nowhere else. Without one it is the runner's `GH_TOKEN`,
and on Forgejo the bot's own token, so a step can write to the home repository wherever that token
can. The table above holds for both tokens. Only the operator, or an admin in Settings, chooses the
home repository, and a job starts only when whoever it acts for may read it. Someone who merges into
the home repository writes text that steers the agents of every project that uses it, so protect its
default branch like code. An agent can also quote it in a pull request: Jidoka warns when a public
project has a private home repository, and does not prevent it.

A run of a job in a home repository can read the projects that name it, each when a step asks for it
([The projects of a home repository](docs/factory.md#the-projects-of-a-home-repository)). With a
GitHub App, one token for each owner reads the code of those projects and does nothing else. Without
one, and on Forgejo, the same holds as for a home repository's token. A merged pull request in the
home repository cannot add a repository to that list: only the operator and admins say which projects
name a home repository. Text in a project reaches the agents of its home repository's jobs, so whoever can
merge into a project can steer a job in its home repository. Such a job still writes only to the home
repository.

**Output is masked, not sealed.** Run output, a run's result and error, gate details and
tracker comments show `***` in place of the forge token, the values in `credentials` and a local runner's `env`,
and tokens of a known shape: GitHub, Anthropic and OpenAI keys, Jidoka tokens, AWS key IDs and
private key blocks. A Docker, Kubernetes or E2B runner masks the forge token and those shapes,
but cannot tell which of its container's variables hold secrets. Masking hides an accident, not
a step that wants a secret out: it can encode the value, commit it, or send it over the network.

### How a pull request merges

**The control plane decides a merge. A run can only ask.** The merge gate runs as a
[merge gate run](docs/adr/0019-the-merge-gate-runs-as-a-run-of-its-own.md): a run of its own,
in a fresh workspace at the head of the pull request the job's earlier run opened. The control
plane takes a hand-off only from that run, and then:

- takes the merge rules from the factory's own `jidoka merge` step, not from what the run
  reported;
- merges only the head it gave the run, or the merge its own branch update made from it when the
  pull request's diff still makes the same edits, so a commit pushed after that holds the pull
  request for a person;
- waits for the forge's checks to pass, and never merges past one that failed;
- runs the tripwire on the diff the forge reports. A change to CI workflows, agent settings,
  the merge policy, formal checks or migrations, or a newly skipped test, holds the pull request
  for a person whatever the merge gate said;
- merges only with the project's `auto_merge` on, read again before every merge.

The merge gate's approval and the review's verdict are what the run asks for. They come from
agents that read the change they judge, so treat them as judgment, not proof. The deterministic
checks above, and the forge's branch protection, are what hold whatever the agents say.

**A person who merges from Jidoka gets no way around the base branch's rules.** Jidoka's account
makes the merge, so first GitHub must say that the pull request can merge, that no required review
is missing and that every required check passed. Jidoka asks for the last two by themselves:
GitHub does not document whether its merge state leaves out rules the asking app may bypass.
Forgejo checks its own rules when it merges. Never put Jidoka's app or login on
[a ruleset's bypass list](docs/github-app.md#keep-the-app-off-every-bypass-list).

**Auto-merge is off for a project until you turn it on.** With it off, a person merges every pull
request. Only an admin can turn it on.
Jidoka does not read whether branch protection requires a review. The setup checks on the
Settings page warn when a default branch has no branch protection, and when the bot's login is
an admin and can get around it. Before you turn a project's auto-merge on, protect its default branch with
required checks. On a repository whose issues or pull requests outsiders can write, leave
auto-merge off, or require a review in branch protection, so the forge refuses any merge that
no person approved.

### The control plane on a network

The control plane may face the internet. The [VM deploy](docs/vm-deployment.md) keeps it on
`127.0.0.1`, reached over SSH, [one container](docs/docker.md) publishes it on the host's
`127.0.0.1` only, and [Kubernetes](docs/local-factory/continuous-deployment.md) reaches it through
an authenticated port-forward. All three are supported. Publish the one container more widely only
behind HTTPS, with a public `server.public_url`. With a public `server.public_url`, the control
plane refuses to start unless:

- the address is `https://`, so tokens and sessions never cross the internet in the clear; and
- GitHub sign-in is on (`auth.github.enabled`), or `auth.allow_token_only_public: true` says
  token sign-in alone is intended.

Every route needs a session, a token or the proxy's header, except `/healthz`, which then
reports no version, sign-in, and the web app's own files. Sign-in attempts are limited per address
across every replica, and session cookies are `Secure` and `__Host-` over HTTPS. The address comes
from `X-Forwarded-For` only where an address in `server.trusted_proxies` wrote it, and anything that
connects from a trusted address can name any address. So trust no address that an agent step can
connect from ([Trust only your proxy](docs/remote-access.md#trust-only-your-proxy)). A control plane that
listens beyond `127.0.0.1` without `server.public_url` cannot check the Host of a request, so
it refuses to start unless `auth.allow_token_only_public: true` says token sign-in at any
address is intended. Set `server.public_url` to the address people use instead. A public control plane is as exposed as any sign-in page, so run the
latest release.

**Linear is read by polling.** Jidoka calls Linear; Linear never calls Jidoka, so nothing about
Linear needs a public route. The Linear app's client secret and its token stay in the control
plane's environment and memory, and the agent never gets them or any other way to write to
Linear. Only the Linear users in `linear.allowed_users` can start a job, and the issue's text
becomes its prompt. See [Linear](docs/linear.md).

### Runners

**A runner token takes runs, and each run carries its forge token.** A stolen runner token can
take the runs its runner would have taken, and read their credentials. A runner names its own
[labels](docs/runners.md#targeting-hosts-with-labels) and [isolation](docs/runners.md#isolation),
and the control plane takes both on trust. What a runner token claims on its first contact is
the most it may ever claim, so a stolen one cannot take runs meant for runners with other
labels or stronger isolation. Give each runner its own token, keep it on the machine that
runner runs on, and revoke it when the machine goes.

**`runs_on` chooses runners. It is not a boundary of its own.** A pipeline's `runs_on` labels
always apply. A job or an automation can add labels, but never drop the pipeline's. So a
pipeline with `runs_on: [deploy]` runs only on runners whose token first claimed `deploy`, and
keeps deploy credentials off other runners as long as only those machines hold such a token.
A pipeline's `isolation:` is a floor that no job can lower.

Each kind of runner keeps a run from its host differently:

| Runner | Isolation | What stands between a step and the host | What it does not stop |
| --- | --- | --- | --- |
| Local | `none` | Nothing. A step reads and writes anything the runner's OS user can | Concurrent runs read each other's files and environments. The network is open |
| Local with `step_users` (Linux) | `none` | Each run going at once runs its steps as an OS user of its own, without the runner's token, data or logins, and cannot reach the other runs. The runner kills that user's processes before and after each run | Every process's command line, and files a tool leaves in `/tmp` rather than `TMPDIR`. The network is open |
| Local with the sandbox | `process` | Seatbelt on macOS, bubblewrap on Linux, around each step. See [The local sandbox](#the-local-sandbox) | The gaps listed there. A kernel exploit |
| [One container](docs/docker.md) | `none`, or `process` with its sandbox | The container, and each run going at once runs its steps as a `jidoka-step-N` user of its own, which cannot read `/data`, the runner's token, the control plane's environment or another run | Steps share one container while they run. The network is open |
| Docker | `container` | A hardened container for each run, on the host's kernel | A kernel exploit. The network is open, a cloud metadata address included, unless you set `docker.network` ([Network](docs/runners.md#network)) |
| Docker with `runtime: runsc` | `gvisor` | The same container under gVisor | The network is open, a cloud metadata address included, unless you set `docker.network` |
| Kubernetes | `gvisor` | A gVisor Job for each run, behind an egress proxy | Data leaving through an allowed host or the cluster's DNS |
| E2B | `microvm` | A Firecracker microVM for each run, which E2B hosts | See [E2B runners](#e2b-runners) |

For repositories you do not trust, use the Docker runner with `runtime: runsc`, the Kubernetes
runner or the E2B runner, and set the pipeline's `isolation:` so its jobs never run on less.

**The egress proxy is not a firewall by itself.** It listens on `127.0.0.1` for a local runner and on
the Docker network's gateway for a Docker runner, and serves only a run that has its password. On a
Docker runner it refuses internal addresses, a cloud metadata address included, and with
`docker.allowed_hosts` every host not listed. A container on a network that is not internal can go
around it. See [Network](docs/runners.md#network).

**Local runners.** Use a dedicated OS account. If a runner shares an OS user with the control
plane, an agent can read and change its database. The [VM setup](docs/vm-deployment.md) runs
the runner as `jidoka-runner`, apart from the control plane's `jidoka`, and turns the sandbox on.

**A project's setup runs at its default branch, without secrets.** A runner that keeps warm
workspaces runs a repository's [`.jidoka/setup.yaml`](docs/factory.md#warm-workspaces) and keeps
what it leaves for the project's later runs. The control plane reads the setup only at the tip
of the default branch, so neither a pull request nor a job's branch can change the setup that a
run starts from. The setup runs with no forge token and nothing of `runner.yaml`'s `env` and
`credentials`. Each run starts from its own copy, and two projects never share a warm workspace.
Whoever can push to the default branch chooses what the setup runs, as they choose the code each
run builds. An E2B runner clones in the sandbox the setup then runs in. The process that holds
the clone's token ends before the setup starts, no file holds the token, and the snapshot the
runner keeps leaves out the sandbox's memory. A Kubernetes runner clones in a container of its
own, pushes the result as an image and starts runs from it, so whoever can push to
`kubernetes.warm_repository` also chooses what they start from. Its setup goes through the
cluster's egress proxy with a password of its own, which picks no credential, and the clone's
password is gone before it starts. A dependency that
the setup installs is in every later run of the project until the key changes, so protect the
default branch.

#### The local sandbox

`sandbox.enabled: true` in `runner.yaml` runs every step under a Seatbelt profile on macOS and
under bubblewrap on Linux. It is off by default, and the [VM setup](docs/vm-deployment.md) turns
it on, with the agents installed where no step can change them. With it on, a step cannot read
other runs, `.jidoka/`, the runner's token or your home directory, apart from the home
directories on its `PATH` and the paths you allow. It cannot reach container engines. On macOS
it also cannot reach a Unix socket, such as an ssh agent, outside its run and its
`sandbox.write` paths. See [Sandboxing local runs](docs/runners.md#sandboxing-local-runs) for
what a step can read and write. The sandbox has these gaps:

- The network is open. A step can reach any host over IP, so it can send out whatever it can
  read. It can also reach services that listen on the host's `localhost`.
- On macOS, a step can list the host's processes with tools such as `pgrep` and `lsof`, and
  read the metadata of any path, such as its size and dates, even where it cannot read the
  contents. On Linux, a step sees only its own processes, and a path outside the sandbox is
  missing.
- On macOS, a step can read the environment that any process of the same user started with, and no
  Seatbelt rule stops it. `jidoka start` and `jidoka runner` hide their own: they take it through a
  pipe and start over without it. The shell, service manager or other program that started them
  with a secret in its environment still shows it. So on macOS, name a file with `file:` in
  `credentials` instead of exporting the key, and run the control plane as another user.
- On Linux, a step can reach a Unix socket at any path it can see, the paths in `sandbox.read`
  included. It shares the host's network, so it can also reach an abstract Unix socket, which
  has no path, such as an X server's.
- On Linux, a denied path is hidden only if it exists when the step starts.
- The keychain is not closed off on macOS. The profile allows the macOS security services that
  TLS needs, and a step's keychain queries reach them. Do not rely on the sandbox to hide
  keychain items from a step.
- A runner that runs as root gives its steps root's access to every file they can see, such as
  `/etc/shadow` on Linux, unless it sets `step_users`. Run the runner as its own unprivileged
  user.
- With `login: true` and the sandbox, a step can read and use the logins the runner copied into
  its private home, and it can send them out over the open network. The runner copies only the
  Codex and Pi login files and the paths you list in `login.copy`, and never copies anything
  back, so a step cannot change your real home. A Codex or Pi login that refreshes inside a run
  can still invalidate your own copy. See [Login mode](docs/credentials.md#login-mode).
- `login: true` without the sandbox gives a step your real home. The sandbox is what keeps a
  login run away from the rest of your home.

The sandbox protects against accidents and against an agent that reads local secrets. It does
not protect against a kernel exploit.

#### Kubernetes runners

Each run is a gVisor Job with no service account token. An init container proves the network is
locked down before any step runs, and before the keys in `env` enter the Pod. The run's forge tokens
and the keys in `credentials` never do: the egress proxy holds them, and a step gets placeholders.
Before the Job starts, the runner registers the run with the proxy through `kubectl exec`: a random
password, and each token and key with a placeholder of its own and its hosts. The proxy fills them in
only for a request with that run's password, and forgets the run once its Job is gone. Steps reach
the proxy's port for runs, never the one it takes registrations on. A proxy that restarts forgets
its runs and its certificate, so the runs that are going fail. The egress proxy blocks all but listed hosts. It does not
stop data leaving through an allowed service, such as a push to another repository on
`github.com`, or in the names a step looks up in the cluster's DNS. See
[Kubernetes runner](docs/runners.md#kubernetes-runner).

#### E2B runners

Each run is its own E2B sandbox, a Firecracker microVM that E2B hosts, which the runner kills
when the run ends. The E2B API key stays with the runner: it goes only to E2B's API, never into
a sandbox, and `runner.yaml` refuses it in `env`. The run's token and `env` values reach only
that run's sandbox, as its process's environment, and `request.json` holds no token. A sandbox
reaches the whole internet unless `allowed_hosts` is set. Even then, E2B matches a host name
only for HTTP on port 80 and TLS on port 443, allows all traffic to its DNS server `8.8.8.8`,
and does not cover QUIC. Allowing a host on a shared CDN can allow other destinations on it.
This is weaker than the Kubernetes egress proxy. See
[What allowed_hosts can restrict](docs/runners.md#what-allowed_hosts-can-restrict). E2B, as the
host, can see what a run does.

### Releases

The `Release` workflow signs each release's `checksums.txt` with an Ed25519 key. `jidoka update`
checks that signature against the public key built into the binary before it downloads the
archive, then checks the archive's SHA-256 against `checksums.txt`. It refuses a release older
than the running one unless you pass `--allow-downgrade`.

What is not checked:

- v0.2.0 and earlier were published before signing. Their `checksums.txt` has no signature, and
  their `jidoka update` does not check one, so check your first update from them by hand.
- `install.sh` checks the archive's SHA-256 against `checksums.txt`, but not the signature.
  When the GitHub CLI is signed in, it also checks that this repository's release workflow
  built the archive. Without it, that check is skipped and says so.
- Container images carry build provenance in the registry, but nothing in Jidoka checks it when
  you pull. Check it with `gh attestation verify oci://<image> --repo LeonBerner/jidoka`.

## Local data

Jidoka state defaults to `.jidoka/` beside its config. Protect this directory and keep
it out of git, which `jidoka init` does with `.gitignore`. It holds the job database,
run history and the runner token.
