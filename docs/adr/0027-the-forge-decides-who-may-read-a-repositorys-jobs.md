# 0027: The forge decides who may read a repository's jobs

*   **Status:** Accepted
*   **Date:** 2026-12-17

## Context

A job's prompt, output, patch and screenshots hold its repository's code. Every signed-in person could
read every job, so Jidoka showed a private repository to people the forge keeps out of it.
[ADR 0024](0024-the-forge-decides-who-may-have-jidoka-write.md) settled the same question for writes,
and linked people to their forge accounts.

Reading is asked far more often than writing. 30 people and 40 projects, asked about every five minutes,
are 14,400 calls an hour, and a GitHub installation token has 5,000.

## Options

| | Repositories in the query (chosen) | Filter the answer in the API | Mirror the forge's access in the database |
| --- | --- | --- | --- |
| Pages, totals and counts | Right | Wrong: a page comes back short, and a count tells of hidden jobs | Right |
| Figures of insights | Computed from what is left | Cannot be taken apart again | Computed from what is left |
| Calls to the forge | For people who read something | For people who read something | For everyone, all the time |

## Decision

- **`access.Checker.Readable` answers which repositories a person may read**, and `MayRead` for one.
  Admins and the operator read every one, as they write to every one.
- **The stores' list and facts queries take a `jobs.Repos`**, and so do the functions of insights. It is
  an argument and not a field of a filter, and its zero value is no repository, so a caller that forgets
  it does not compile or shows nothing.
- **One job or run the caller may not read is `NOT_FOUND`**, as one that does not exist. With no answer
  to go by it is `UNAVAILABLE`, so a link does not look dead while the forge is down.
- **A write to a job or an automation the caller may not read is refused in the same way**, before
  anything that depends on its state. The audit log has the refusal, with the repository. Someone who may
  read the repository is told why they may not write.
- **Moving an automation needs read access to the repository it leaves**, and write access to the one it
  is saved to. Jidoka does less in the one it leaves, as when the automation is deleted or a job
  cancelled, which need read access too. Running an automation in another repository needs the same.
- **Each RPC that shows something of a repository declares `FORGE_PERMISSION_READ`**, and a test calls
  each as a member who may read, who may not, who has no linked account, and about whom the forge does
  not answer. MCP runs the same procedures.
- **An answer stands for an hour, a no too.** That bounds the calls whatever the forge supports:

  | 30 people, 40 projects, all active | Calls an hour |
  | --- | --- |
  | Whether each repository is public | 40 |
  | Each person on each private repository | at most 1,200 |
  | Whether each account exists, when a repository is public | at most 30 |

  GitHub is asked with the last answer's ETag, and does not count an unchanged one, but the budget does
  not depend on it: an ETag may not outlive the installation token it came with. A person the forge
  answers "not found" about can cost three calls, since a rename is followed. A control plane with
  several API processes asks from each.
- **People who read nothing cost nothing**, since only a read asks.
- **A read outlives a short outage.** The last answer stands for up to two hours while the forge fails
  with something that may pass, and the forge is asked again once a minute. A refusal for good hides the
  repository at once.

## Alternatives considered

- **Keep a no for a few seconds, as writes do.** Someone who may not read 40 repositories would cost 40
  calls each time a screen opens.
- **Answer `PERMISSION_DENIED` for one job.** It would confirm that the job exists.
- **Show hidden jobs without their title.** A count per project already tells who works on what. Runners
  do count them (`hidden_jobs`), or a full runner would look idle.

## Consequences

- Someone who gets or loses access on the forge can wait an hour for Jidoka to follow. Writes still
  follow within minutes, and what a write finds counts for reading at once.
- A member or viewer with no linked account sees an empty Jidoka. The empty jobs list says why.
- A repository whose forge gives no answer is hidden from lists without an error, and the control
  plane's log says so once an hour.
- The first screen someone opens asks about every project, eight at a time.
- A new query that lists jobs must take a `jobs.Repos`, and a new RPC must declare what it reads.
