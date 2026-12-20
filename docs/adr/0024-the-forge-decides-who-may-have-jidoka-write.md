# 0024: The forge decides who may have Jidoka write

*   **Status:** Accepted
*   **Date:** 2026-12-16

## Context

Jidoka pushes, opens pull requests and merges with one account of its own, which can write to every
repository it works on. A team member who could only read a repository could start a job there,
approve its gate and merge its pull request. Jidoka lent its write access to anyone on the team.
GitHub and Forgejo issues kept a second list of people, `allowed_users`, that nobody updated when
someone lost access on the forge.

## Options

| | The forge's own permission (chosen) | Access per project in Jidoka | Act with each person's token |
| --- | --- | --- | --- |
| Who decides | The repository's admins, on the forge | Jidoka's admins, again | The forge |
| When someone loses access | Counts within minutes | When somebody remembers | At once |
| What Jidoka keeps | A linked account ID for each member | A table of people and projects | A token for each person |
| A job that outlives its person's session | Works | Works | Needs a refresh token kept for them |

## Decision

- **Every job acts for someone** (`jobs.ActsFor`). That is a team member, an app whose labels the
  config allows, a tracker whose users have no forge account, or the operator. It is an ID, never a
  login. A rerun or a reply changes it to whoever asked. A comment on the pull request that has
  the job run again does the same, and a linked job takes its parent's.
- **One check, `access.Checker` in `internal/jobs/access`, answers for every path.** It fails
  closed: an unknown person, no linked account and no answer are refusals. The engine asks it in
  `Start` and `Signal`, which every job source and the API go through, so a new source cannot skip
  it. Merging from the web app and saving an automation ask it in the control plane.
- **Jidoka asks it again before it writes**:
  - as a run starts
  - before each step of a runner that asks for a token
  - at each heartbeat
  - in `guardedPull` before a merge.
- **Each RPC declares `(jidoka.v1.forge_permission)`** next to `(jidoka.v1.access)`. A test refuses
  an RPC without one. The test calls each RPC that writes as four members:
  - one who can write
  - one who cannot
  - one with no linked account
  - one about whom the forge does not answer.
- **A label covers what its sender read.** An issue starts nothing if its text possibly changed
  after the label went on, unless its author can write too.
- **Jidoka keeps the starter apart from who a job acts for.** The job's first event records the
  starter, for two uses. The job's commits and pull request name them. A merge from the web app
  leaves out their own approval where the forge requires reviews. Someone who replies later must not
  become the one whose approval does not count.
- **The check does not ask about admins and the operator.** They can change the config and the
  factory, which reach every repository anyway.

## Alternatives considered

- **Check only when a job starts.** A job can wait days at a gate, and its person can leave
  meanwhile.
- **Freeze the issue's text at the label.** Neither forge serves an issue's title and body as they
  were at a moment. GitHub says when they last changed, which is enough to refuse.
- **Let an outsider's comments in, marked as untrusted.** Text can steer an agent, even text that
  the agent's prompt says not to trust. Leaving them out costs a person one reply.

## Consequences

- `allowed_users` is gone from GitHub and Forgejo issues. A person who hands over issues must be a
  member with a linked account.
- Forgejo does not say when an issue's text changed, so a label there starts a job only on an issue
  whose author can write.
- While the forge is down, members start nothing and Jidoka merges nothing.
- Docker and Kubernetes runners ask for no token between steps. After a refusal, their runs stop
  at the next heartbeat, not before the next step.

- No job checks out someone else's pull request head. A job source that does must also check the
  head's author or the fork's owner with `Checker.MayWrite`.
