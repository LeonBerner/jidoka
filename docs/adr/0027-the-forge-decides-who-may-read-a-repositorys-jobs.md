# 0027: The forge decides who may read a repository's jobs

*   **Status:** Accepted, amended by [0037](0037-no-mcp-server.md)
*   **Date:** 2026-12-17

## Context

A job's prompt, output, patch and screenshots hold its repository's code. Every signed-in person
could read every job, so Jidoka showed a private repository to people that the forge keeps out of
it. [ADR 0024](0024-the-forge-decides-who-may-have-jidoka-write.md) settled the same question for
writes, and linked people to their forge accounts.

Jidoka asks about reading far more often than about writing. Take 30 people and 40 projects, with
a question about each person on each project every five minutes. That is 14,400 calls an hour,
and a GitHub installation token has 5,000.

## Options

| | Repositories in the query (chosen) | Filter the answer in the API | Mirror the forge's access in the database |
| --- | --- | --- | --- |
| Pages, totals and counts | Right | Wrong: a page comes back short, and a count tells of hidden jobs | Right |
| Figures of insights | Computed from what is left | Cannot be taken apart again | Computed from what is left |
| Calls to the forge | For people who read something | For people who read something | For everyone, all the time |

## Decision

- **`access.Checker.Readable` answers which repositories a person can read**, and `MayRead` for
  one. Admins and the operator read every one, as they write to every one.
- **The stores' list and facts queries take a `jobs.Repos`**, and so do the functions of insights.
  It is an argument and not a field of a filter. Its zero value is no repository, so a caller that
  forgets it does not compile or shows nothing.
- **One job or run that the caller cannot read is `NOT_FOUND`**, as one that does not exist. With
  no answer to go by, it is `UNAVAILABLE`, so a link does not look dead while the forge is down.
- **A write to a job or an automation that the caller cannot read gets the same refusal**, before
  anything that depends on its state. The audit log has the refusal, with the repository. Jidoka
  tells someone who can read the repository why they cannot write.
- **To move an automation, a person needs two kinds of access.** The person needs read access to
  the repository that it leaves, and write access to the one that it is saved to. Jidoka
 does less in the repository that it leaves,
  as when someone deletes the automation or cancels a job. Those actions need read access too. To
  run an automation in another repository, a person needs the same.
- **Each RPC that shows something of a repository declares `FORGE_PERMISSION_READ`**. A test calls
  each RPC as four members:
  - one who can read
  - one who cannot
  - one who has no linked account
  - one about whom the forge does not answer.

  MCP runs the same procedures.
- **An answer stands for an hour, and so does a no.** That rule bounds the calls, whatever the
  forge supports:

  | 30 people, 40 projects, all active | Calls an hour |
  | --- | --- |
  | Whether each repository is public | 40 |
  | Each person on each private repository | at most 1,200 |
  | Whether each account exists, when a repository is public | at most 30 |

  Jidoka asks GitHub with the last answer's ETag, and GitHub does not count an unchanged answer.
  The budget does not depend on the ETag, because an ETag might not outlive the installation token
  that it came with. A person about whom the forge answers "not found" can cost three calls,
  because Jidoka follows a rename. A control plane with several API processes asks from each.
- **People who read nothing cost nothing**, because only a read asks the forge.
- **A read outlives a short outage.** While the forge fails with an error that can pass, the last
  answer stands for up to two hours. Jidoka asks the forge again once a minute. A refusal for good
  hides the repository at once.

## Alternatives considered

- **Keep a no for a few seconds, as writes do.** Someone who cannot read 40 repositories would cost
  40 calls each time a screen opens.
- **Answer `PERMISSION_DENIED` for one job.** It would confirm that the job exists.
- **Show hidden jobs without their title.** A count per project already tells who works on what.
  Runners do count them (`hidden_jobs`), or a full runner would look idle.

## Consequences

- Someone who gets or loses access on the forge can wait an hour for Jidoka to follow. Writes still
  follow within minutes, and what a write finds counts for reading at once.
- A member or viewer with no linked account sees an empty Jidoka. The empty jobs list says why.
- Lists hide a repository whose forge gives no answer, without an error. The control plane's log
  says so once an hour.

- The first screen someone opens asks about every project, eight at a time.
- A new query that lists jobs must take a `jobs.Repos`, and a new RPC must declare what it reads.
