# Security

Report a vulnerability in Tsune privately, as the next steps say. The
[trust model](#trust-model) says what Tsune enforces today, and what it leaves to you. Where
Tsune does not protect something, the trust model says so.

## Report a vulnerability

Do not open a public issue for a vulnerability that is not patched.

1. Open a
   [private vulnerability report](https://github.com/LeonBerner/tsune/security/advisories/new).
2. Give the affected revision, the impact, the steps to reproduce it, and any mitigation that you
   suggest. Do not include real credentials or private repository data.

You should receive an acknowledgement within seven days. The maintainer will coordinate the fix
and the disclosure after they understand the report.

## Supported versions

Tsune is under active development. Only the latest release and the latest commit on `main`
receive security fixes. The Go version in `go.mod` is the minimum supported toolchain. The
minimum versions of dependencies and of the toolchain may increase when a security fix requires
it.

## Trust model

Tsune enforces some protections today, and leaves others to you. Where Tsune does not protect
something, the part below says so. Two parts have pages of their own:

- [Access](docs/access.md) says who can read and write what through Tsune.
- [Runner security](docs/runner-security.md) says what a step can reach on each kind of runner.

### Who can do what

| Who | Can | Cannot |
| --- | --- | --- |
| Admin | Everything a member can, plus settings, projects, tokens, the team, runners, evals and deleting jobs | Take runs |
| Member | Everything a viewer can, plus cancel jobs. In a repository their own forge account may write to: start, rerun and reply to jobs, decide gates, merge held pull requests and save automations | Change settings, tokens or the team. Have Tsune write where they may not |
| Viewer | In a repository their own forge account may read: read its jobs, with their prompts, output, events and saved patches, and its insights and automations. Also runners and pipelines | Start, stop or decide anything. Read settings, tokens or the team. Read what is of another repository |
| Runner token | Take runs it matches and report on the runs it holds | Anything a person can do |
| Forge access token | Read the repositories that it names on their forge, while its owner may read them there. It is for [an agent outside Tsune](docs/other-agents.md) | Anything else |
| Anyone who can write on a tracker or forge | Write issue text, comments and files that a step's agent reads | Start a job or reply to one, unless they are a team member who may write to the repository or, on Linear, in `linear.allowed_users` |

### Access through the forge

Nobody gets more from Tsune than from the forge. Tsune asks the forge what a person's own linked
account may read and write. [Access](docs/access.md) says when it asks, how long an answer counts, and
what happens when the forge gives none. Read it before you do one of these things:

- **Add a viewer or a member.** Whoever may read a repository reads everything that its steps printed.
- **Make an admin, or a token with `tsune token`.** Tsune does not ask the forge about them. It also
  does not ask whether a Linear user in `linear.allowed_users` may write.
- **Let an issue start a plan.** Text in an issue can steer a
  [plan that starts linked jobs](docs/access.md#plans-that-start-linked-jobs).

### What a step holds

On a local, Docker or Kubernetes runner, steps hold placeholders. Outsiders can write issue text,
comments and repository files, and that text can steer the agent in a step. So the runner keeps
the forge token and every key in its `credentials` to itself. A step sees a random placeholder in
each variable (`TSUNE_FORGE_TOKEN`, `GH_TOKEN`, `ANTHROPIC_API_KEY`). The runner's egress proxy
puts the value in a request only when the request goes to a host that the credential is bound to.
The placeholders work for one run, as
[Keep keys out of steps](docs/credentials.md#keep-keys-out-of-steps) says.

| Runner | The forge token | Model keys and other secrets |
| --- | --- | --- |
| Local with the sandbox or `step_users`, and [one container](docs/docker.md) | Kept from steps | Kept, when in `credentials`. A step can read what is in `env` |
| Docker | Kept from steps | The same |
| Local with neither | A placeholder, but a step runs as the runner's own user, so it can read the runner's files and process. The runner warns at start | The same |
| Kubernetes | Kept from steps | Kept, when in `credentials`. A step can read what is in `env` |

#### What a step can still use

A step can still use what it cannot read. While its run lasts, a step can spend on the model key.
It can also do whatever its forge token allows, whatever the factory and Tsune's merge rules say.
It cannot take the credential away and use it later or elsewhere. The proxy hides a value that a
host sends back, but only where the value appears as it is, not where the host encodes it.

Limit what each credential allows:

- Use a dedicated bot account. Give it write access, not admin, so that it cannot get around
  branch protection.
- Make every `GH_TOKEN` fine-grained, and limit it to the connected repositories.
- Set spend limits with each model provider.

#### An agent's token

An agent's token only reads, where the forge can make such a token. An agent gets a second token
for the job's repository, and that token only reads. This holds for an `agent:` step, and for an
agent that a script starts with `tsune agent`. So the forge refuses a push, a comment or a merge
that the agent makes itself. Only `run:` steps, such as the one that runs `tsune push` and
`tsune pr open`, hold the token that writes.

| Setup | The token that only reads |
| --- | --- |
| A [GitHub App](docs/github-app.md) | The control plane makes it |
| No app, with `TSUNE_READ_TOKEN` on the runner | The runner's `TSUNE_READ_TOKEN` |
| No app and no `TSUNE_READ_TOKEN`, or Forgejo | None. Agents keep the token that writes |

A script holds the token that writes while its agent runs. A later step runs what an agent left in
the workspace, so this makes a deliberate push harder, not impossible. See
[Which token an agent gets](docs/credentials.md#which-token-an-agent-gets).

#### One token for many repositories

One token reaches many repositories. A prompt injection in one repository can reach any other
repository that the token covers. Run one deployment per trust domain.

A [GitHub App](docs/github-app.md) removes this. Each run's token reaches its own repository
alone, cannot change workflows or settings, and expires after an hour. The app's private key stays
on the control plane.

#### The login of the GitHub CLI

The control plane uses the login that the GitHub CLI stored only after a yes from you. That login can often do
more than Tsune needs. [The login of the GitHub CLI](docs/credentials.md#the-login-of-the-github-cli) says how
to limit it.

#### Tokens for agents outside Tsune

An agent outside Tsune reads as the owner of its forge access token, and never more than that person
may read on the forge. Tsune makes no exception for admins there. The agent holds its GitHub token
itself, not a placeholder, and that token works for up to an hour wherever it goes. The limits hold
only when the agent has an OS user of its own.
[Repository access for other agents](docs/other-agents.md#limits) lists the gaps.

#### The token for the commands

With SQLite, `tsune start` keeps one full operator token on the disk, in `state/commands.token` beside
`config.yaml`. The commands on the machine use it. It can do everything that a token from
`tsune token create` can do, and it works until someone revokes it. With PostgreSQL, Tsune makes such a token
only in the file that `--commands-token-file` names. Whoever reads that file is an admin of Tsune. A lost
file, or a crash while Tsune makes the token, leaves the token active, so
[revoke a token that no file has](docs/people.md#revoke-a-token-that-no-file-has).

Only the OS user of the control plane can read the file. A command refuses a file that is a link or
that other users can read. It sends the token only to the loopback address of the control plane that runs
from the same folder. After that control plane stops or crashes, a command sends the token nowhere.
A command does not make these checks for a token that you put in `TSUNE_TOKEN` yourself. It does not see
the file, and it sends the token to the address in `TSUNE_URL` or `--url`, if you give one.

The command checks that the control plane runs before it sends the token, not at the same moment. If
the control plane ends between the two, another program on the machine could get the token at that
address. If you think that this happened,
[replace the token](docs/people.md#replace-the-token-for-the-commands-on-this-machine).

A start fails when it cannot hold that address. So while the control plane listens, no other program can
take the address, also when `server.listen` is a wildcard such as `0.0.0.0`.

Tsune does not protect the file from a program that runs as that OS user:

- **A local runner with neither the sandbox nor `step_users`.** If it shares the OS user of the control
  plane, a step can read the token. The same step can already read and change the database.
- **A local runner with the sandbox.** A step cannot read the file when `runner.yaml` is in the same
  directory as `config.yaml`, because `state/` is then a
  [protected path](docs/sandbox.md#protected-paths). If `runner.yaml` is in another directory, add the
  `state/` of the control plane to `sandbox.deny`.

To protect the file, run the runner as another OS user or turn on the sandbox. Neither one covers the
case above in which the control plane ends. A step on a local runner is also a program on the
machine. To cover that case too, run the steps in containers with a network of their own, or on another
machine.

A copy of the token works from any machine that can reach the control plane, until someone revokes it.

#### Tokens for a home repository and its projects

A run reads its home repository, or the projects of one, and no other repository. A run whose
project has a [home repository](docs/home-repository.md) gets a second token for it.

| Setup | The token for the home repository |
| --- | --- |
| A GitHub App | It can only read code, there and nowhere else |
| No app | The runner's `GH_TOKEN`. A step can write to the home repository wherever that token can |
| Forgejo | The bot's own token. A step can write to the home repository wherever that token can |

The table in [What a step holds](#what-a-step-holds) holds for both tokens. Only the operator, or
an admin in Settings, chooses the home repository. A job starts only when whoever it acts for may
read it.

Someone who merges into the home repository writes text that steers the agents of every project
that uses it. Protect its default branch like code. An agent can also quote the home repository
in a pull request. Tsune warns when a public project has a private home repository, but it does
not prevent this.

A run of a job in a home repository can read the projects that name it. It reads each project when
a step asks for it
([The projects of a home repository](docs/home-repository.md#the-projects-of-a-home-repository)).
With a GitHub App, one token for each owner reads the code of those projects and does nothing
else. Without one, and on Forgejo, the same holds as for a home repository's token.

A merged pull request in the home repository cannot add a repository to that list. Only the
operator and admins say which projects name a home repository. Text in a project reaches the agents
of its home repository's jobs. So whoever can merge into a project can steer a job in its home
repository. Such a job still writes only to the home repository.

#### Masked output

Tsune masks output, but it does not seal it. Run output, a run's result and error, gate details
and tracker comments show `***` in place of these values:

- the forge token
- the values in `credentials` and a local runner's `env`
- tokens of a known shape: GitHub, Anthropic and OpenAI keys, Tsune tokens, AWS key IDs and
  private key blocks

A Docker or Kubernetes runner masks the forge token and those shapes. It cannot tell which of its
container's variables hold secrets. Masking hides an accident, not a step that wants a secret out.
Such a step can encode the value, commit it, or send it over the network.

### Runners

What a step can reach depends on its runner. On a local runner with neither the sandbox nor
`step_users`, a step can do anything that the runner's OS user can. The sandbox is off by default.

With the sandbox on, the runner's proxy refuses private addresses, also the one in
`control_plane`. This is not a wall around the network, because a step can still connect without the
proxy.
[What the proxy opens](docs/sandbox.md#what-the-proxy-opens) gives the rules.

[Runner security](docs/runner-security.md) says what each kind of runner stops, and lists its gaps,
such as an open network and a shared kernel. It also says which runner to use for repositories that
you do not trust, and what a stolen runner token can do.

### How a pull request merges

The control plane decides a merge, and a run can only ask. The merge gate runs as a
[merge gate run](docs/adr/0019-the-merge-gate-runs-as-a-run-of-its-own.md). That is a run of its
own, in a fresh workspace at the head of the pull request that the job's earlier run opened. The
control plane takes a hand-off only from that run. Then the control plane does these things:

- It takes the merge rules from the factory's own `tsune merge` step, not from what the run
  reported.
- It merges only the head that it gave the run. It can also merge the merge that its own branch
  update made from that head, when the pull request's diff still makes the same edits. A commit
  pushed after that holds the pull request for a person.
- It waits for the forge's checks to pass, and never merges past a check that failed.
- It runs the tripwire on the diff that the forge reports. Whatever the merge gate said, a
  change to CI workflows, agent settings, the merge policy, formal checks or migrations holds the
  pull request. A newly skipped test holds it too. A held pull request waits for a person.
- It merges only with the project's `auto_merge` on, and it reads that setting again before every
  merge.

The merge gate's approval and the review's verdict are what the run asks for. They come from
agents that read the change they judge, so treat them as judgment, not proof. The deterministic
checks above and the forge's branch protection hold, whatever the agents say.

#### Merges from Tsune

A person who merges from Tsune gets no way around the base branch's rules. Tsune's account makes
the merge. So GitHub must first say that the pull request can merge, that no required
review is missing, and that every required check passed. Tsune asks for the last two on their own.
GitHub does not document whether its merge state leaves out rules that the asking app can bypass.
Forgejo checks its own rules when it merges.

Never put Tsune's app or login on
[a ruleset's bypass list](docs/github-app.md#keep-the-app-off-every-bypass-list).

#### Auto-merge

Auto-merge is off for a project until you turn it on. With it off, a person merges every pull
request. Only an admin can turn it on.

Tsune does not read whether branch protection requires a review. The setup checks on the Settings
page warn when a default branch has no branch protection. They also warn when the bot's login is
an admin and can get around it.

Before you turn on a project's auto-merge, protect its default branch with required checks. If
outsiders can write the issues or pull requests of a repository, leave auto-merge off there. Or
require a review in branch protection, so that the forge refuses any merge that no person
approved.

### The control plane on a network

The control plane may face the internet. Tsune supports these three deployments:

- The [VM deploy](docs/vm-deployment.md) keeps it on `127.0.0.1`, and you reach it over SSH.
- [One container](docs/docker.md) publishes it on the host's `127.0.0.1` only.
- [Kubernetes](docs/local-factory/continuous-deployment.md) reaches it through an authenticated
  port-forward.

Publish the one container more widely only behind HTTPS, with a public `server.public_url`. With a
public `server.public_url`, the control plane refuses to start unless both of these are true:

- The address is `https://`, so tokens and sessions never cross the internet in the clear.
- GitHub sign-in is on (`auth.github.enabled`), or `auth.allow_token_only_public: true` says that
  you intend token sign-in alone.

A control plane that listens beyond `127.0.0.1` without `server.public_url` cannot check the Host of
a request. So it refuses to start unless `auth.allow_token_only_public: true` says
that you intend token sign-in at any address. Set `server.public_url` to the address people use
instead.

Every route needs a session, a token or the proxy's header. The exceptions are `/healthz`, sign-in,
the [API revision](GLOSSARY.md) and the web app's own files. `/healthz` says only that the control
plane answers, and never gives its version.

The control plane also checks where a request comes from and which host it names. A valid token
changes neither check:

- **Origin.** The API, the runner protocol and `/forge/` refuse a request, reads included, that a
  browser marks as sent by a page of another origin. The answer is 403. Commands and runners send no
  such mark.
- **Host.** On loopback, the control plane answers only to a loopback name and the host of
  `server.public_url`. Beyond loopback with `server.public_url`, a token works only at that name, at a
  loopback name or at an IP address. The API answers 421 to any other name.

Over plain HTTP, except on loopback, a browser does not always say which page sent a read. A browser too
old to send `Sec-Fetch-Site` does not say it over HTTPS either. The origin check then lets the read pass,
but the browser does not show the answer to a page of another origin. Use HTTPS beyond loopback, and a
current browser.

- Tsune limits sign-in attempts per address, across every replica.
- Over HTTPS, session cookies are `Secure` and `__Host-`.
- Tsune takes the address from `X-Forwarded-For` only where an address in
  `server.trusted_proxies` wrote it. Anything that connects from a trusted address can name any
  address. Trust no address that an agent step can connect from
  ([Trust only your proxy](docs/remote-access.md#trust-only-your-proxy)).

A public control plane is as exposed as any sign-in page, so run the latest release.

#### Linear

Tsune reads [Linear](docs/linear.md) by polling. Tsune calls Linear, and Linear never calls
Tsune, so nothing about Linear needs a public route. The Linear app's client secret and its token
stay in the control plane's environment and memory. The agent never gets them, or any other way to
write to Linear. Only the Linear users in `linear.allowed_users` can start a job, and the issue's
text becomes its prompt.

### Releases

The `Release` workflow signs each release's `checksums.txt` with an Ed25519 key. `tsune update`
checks that signature against the public key built into the binary, before it downloads the
archive. Then it checks the archive's SHA-256 against `checksums.txt`. It refuses a release older
than the running one, unless you pass `--allow-downgrade`.

Tsune does not check these things:

- **Old releases.** v0.2.0 and earlier came out before signing. Their `checksums.txt` has no
  signature, and their `tsune update` does not check one, so check your first update from them by
  hand.
- **The install script.** `install.sh` checks the archive's SHA-256 against `checksums.txt`, but
  not the signature. When the GitHub CLI is signed in, it also checks that this repository's
  release workflow built the archive. Without the GitHub CLI, `install.sh` skips that check and
  says so.
- **Container images.** Container images carry build provenance in the registry, but nothing in
  Tsune checks it when you pull. Check it with
  `gh attestation verify oci://<image> --repo LeonBerner/tsune`.

## Local data

Tsune reads its settings only from `~/.tsune`, or from the directory of the file that `--config` names.
It never reads the directory that you are in, so a cloned repository cannot say what Tsune runs. `tsune start`
and `tsune init` make `~/.tsune` with mode `0700`.

Tsune keeps its state in `state/` in that directory. It holds the job database, the run history, the
runner token and [the token for the commands](#the-token-for-the-commands). Protect it, and keep it out
of git.

Two rules hide it from git. `tsune init` adds `/state/` to the `.gitignore` beside `config.yaml`.
Each command that writes to the folder first puts a `.gitignore` in it that hides everything. If you
save a token or a key there before the first command, write that file yourself:

```sh
mkdir -p -m 700 ~/.tsune ~/.tsune/state && echo '*' > ~/.tsune/state/.gitignore
```
