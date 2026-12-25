# Access

Nobody gets more from Jidoka than from the forge. Before Jidoka shows or writes something for a person,
it asks the forge what that person's own account may do. [Security](../SECURITY.md#who-can-do-what)
lists what each role can do.

## Who reads a repository's jobs

A person sees only what is of the repositories that their own linked account may read
([ADR 0027](adr/0027-the-forge-decides-who-may-read-a-repositorys-jobs.md)).

- **The rest.** Jidoka leaves the rest out of lists, counts and insights. A request for one of its
  jobs or runs gets the answer that there is none. The web app, the API, MCP and live updates all
  go by this.
- **API tokens.** A team member's API token reads what that member may.
- **No account.** Someone with no linked account, or whose account is gone, sees no repository.
- **Delay.** Jidoka keeps the forge's answer for an hour. When someone loses or gets access on the
  forge, the change can take that long to count.
- **Forge down.** While the forge is down, Jidoka keeps the last answer for up to two hours. After
  that, or when there is no answer, Jidoka hides the repository.
- **Exceptions.** An admin of Jidoka, and a token made on the host with `jidoka token`, read every
  repository. The one token with no exception is a [forge access token](other-agents.md). Jidoka asks
  the forge about its owner, even when that owner is an admin.
- **Pipelines.** A pipeline's definition and the factory's changes are not of a repository, so
  everyone who is signed in reads them.

Whoever may read a repository reads everything that its steps printed. Jidoka masks the secrets
in [What a step holds](../SECURITY.md#what-a-step-holds). On a public repository, that reader is every member and
viewer with a linked account there. Do not make someone a viewer if they must not see such
output.

That output includes the name of the project's [home repository](home-repository.md), and
what a run quotes from it. Jidoka does not ask whether a reader of the job may also read the home
repository. In the same way, whoever may read a home repository sees what its jobs quote from the
projects that they read. Whoever may read a project sees what a linked job there quotes from the
home's other projects.

The page of a job leaves out each linked job in a repository that the person may not read. The output
of a step and a gate still show every job in a plan's file.

## Who has Jidoka write

Jidoka writes with its own account, which can do more than the person who asks. Before it acts,
Jidoka asks the forge whether that person's own linked account may write to the repository
([ADR 0024](adr/0024-the-forge-decides-who-may-have-jidoka-write.md)). When the project has a
home repository, Jidoka asks in the same places whether that person may read it.

Jidoka asks at these times:

- when someone starts, reruns or replies to a job, or decides a gate
- when someone merges a held pull request, or saves or runs an automation
- at each scheduled start, and at each linked job
- as each run starts, before each step of a local runner, and at each heartbeat of an active run
- before Jidoka merges

A team member's API token counts as that member. A run stops when its person loses write access.

The answers work in these ways:

- **No account.** Jidoka refuses when the person has no linked account.
- **No answer.** Jidoka refuses when the forge gives no answer. Jidoka does not stop an active run
  for lack of an answer, but a local runner starts no further step without one.
- **Delay.** Jidoka keeps a forge's answer for a short time, so a change can take that long to
  count.
- **Exceptions.** Jidoka does not ask about an admin of Jidoka, a token made on the host with
  `jidoka token`, or a Linear user in `linear.allowed_users`. Give those only to people who may
  write everywhere.
- **Hidden jobs.** If someone may not read the repository, Jidoka tells them that the job or the
  automation does not exist.
- **Audit.** The audit log records each refusal as `forge.write.refused`, with who, where and why.
  A refusal that repeats, such as a schedule's, appears there once an hour.

## Home repositories and their projects

The same rule covers what a run reads in a home repository and its projects.

- **Projects of a home.** A run in a home repository gets a token only for the projects that its
  person may read. Jidoka asks as the run starts, and each time it makes new tokens. The answer can
  be up to an hour old, which is how long such a token lasts.
- **Linked jobs of a plan.** A
  [linked job of work planned in a home repository](home-repository.md#the-other-linked-jobs-of-the-same-work)
  reads the home's other projects in the same way. It also reads the open branches of the work's
  other linked jobs in those projects. That code is another agent's, and nobody reviewed it. A
  step that runs it runs it with what the run already has.
- **Other jobs.** An ordinary job, a merge gate run and an eval job read no project but their
  home.
- **Public and private.** A pull request of a public project can quote a private project of the
  same home. So start and reload warn about each such pair, as they do about a private home.

## Plans that start linked jobs

A [trigger step with `from`](linked-jobs.md#linked-jobs-from-a-file) starts the linked jobs in
a file that a step wrote. Jidoka limits them in these ways:

- It starts them only in the job's own repository, and in the projects that name that repository
  as their home repository.
- It uses only the pipelines that the step names, and starts at most as many jobs as the step
  says.
- It asks about each repository as each job starts.
- An entry can list jobs that start when its own job's pull request opens or merges. Jidoka checks
  those jobs with the rest, and `max` counts them.
- Jidoka checks each of those jobs against the home repository again when it starts. So a project
  removed from the home since the plan gets none.

Jidoka does not ask about a job that acts for the operator, for a tracker such as Linear, or for
an app in `allowed_apps`. For such a job, the projects of the home repository are the only limit
on where its plan can start work.

Text in an issue can steer a plan. Put a [gate](gates.md#pause-a-job-for-approval) before
such a trigger, and name a project's home repository only where that is fine. The gate shows the
jobs in the file as they stood when the run paused. If a step changes the file after the gate, none
of those jobs start.

The linked jobs' pull requests name the issue that their plan works on. One comment on that issue
lists their merges. A pull request in a public project never names the issue of a home that is not
public. It also does not name the issue when Jidoka cannot tell whether the home is public. A
comment on a public issue names no pull request of a repository that is not public.

## Approvals

An approval covers what was there. A gate's approval keeps the commit that the job's branch had,
and a push before the next run starts cancels the approval. A label covers the issue's title and
description as they were when the label went on.

## People and accounts

Jidoka knows people by their account ID. Because a person can rename a login and someone else can
then take it, Jidoka never decides who someone is by their login.

- A GitHub sign-in, an invite and `auth.bootstrap_admin` name a person by their numeric user ID on
  the forge. A label on a GitHub or Forgejo issue does too.
- Linear's `allowed_users` names each person by Linear's user ID.
- A person can redeem an invite only through its link.

## Sign-in through a proxy

A proxy's word counts only with its secret. With `auth.proxy.header`, the proxy in front signs in
the member that a header names. See
[Sign people in at the proxy](remote-access.md#sign-people-in-at-the-proxy).

| Setting | The header holds | Use it |
| --- | --- | --- |
| `match: github-id` | A GitHub user ID | When the proxy can send the GitHub user ID |
| `match: email` | An email | Otherwise |

- **No default.** `match` has no default.
- **Logins.** Jidoka refuses `github-id` with a header that holds a login, because a person can
  rename their login to another member's user ID. That check knows header names, not what they
  hold.
- **The secret.** Jidoka takes the header only with `JIDOKA_PROXY_SECRET`, because an agent's step
  or a forwarded peer can share the proxy's address.
- **Trusted addresses.** When `server.trusted_proxies` lists any address, Jidoka also takes the
  header only from those addresses. The secret does not make an address safe to trust for
  `X-Forwarded-For`, so a proxy on Jidoka's own machine leaves the list empty.
- **Other requests.** Jidoka removes the header from every other request. It adds no member from
  the header, and it refuses a person who is not a member.
- **What the secret proves.** The secret proves only that a request came through the proxy, not who
  set the header. So the proxy must replace a header that the browser sent, on every path.
- **Emails.** An email is only as sure as the proxy's sign-in, and an address can go to someone
  else later.

## Tokens

Tokens belong to people. A token belongs to the person that Jidoka showed its secret to.

- When someone disables that person, Jidoka revokes their tokens and ends their sessions.
- A role change revokes any token that the new role could not hold.
- Only admins make tokens.
- Jidoka stores tokens as hashes.
- You can scope a token (`read` or `run`), make it expire, and revoke it with
  `jidoka token revoke`.
- A token made with `jidoka token create` belongs to no one, so revoke it by hand when its holder
  leaves.
