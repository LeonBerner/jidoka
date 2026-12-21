# 0021: One label tracker for every forge's issues, over a port each forge fills

*   **Status:** Accepted
*   **Date:** 2026-12-15

## Context

GitHub Issues (`internal/sources/github_issues.go`) and Forgejo issues
(`internal/forge/forgejo/issues.go`) implemented the same workflow twice:

1. List the open issues that carry the trigger label.
2. Read who put each label on from the issue's timeline.
3. Start (open, label, claim, comment).
4. Read replies with Jidoka's marker left out.
5. Hand back, fail, finish and read states.

Even the comments were the same text. Each copy had its own tests of the same behaviour.

GitHub Issues also ran a third GitHub client of its own, next to `ghclient` in the GitHub forge.
That client had `doJSON`, `Link` paging, a detector for rate limits and a token per repository.

Planned work changes that workflow: pull request comments and `/jidoka` commands that start a
fix run (#360), and forge permissions and attribution (#339 to #342). With two copies, each such
change needs two edits and two sets of tests.

## Decision

- **One core, `internal/forge/labeltracker`.** `labeltracker.Tracker` implements
  `tracker.Tracker` once. It decides which issues are Jidoka's and who gave them. It also owns
  the start and the milestones, replies, states, the marker, and the warnings about the claim and
  the status that it logs once.
- **A thin port per forge, `labeltracker.Host`.** It lists labelled issues, the label events of
  an issue, and the repository's comments. It reads an issue, opens or closes it, sets a status,
  adds and removes labels, comments and assigns. Each adapter builds its tracker:
  `github.NewIssues` and `forgejo.NewIssues`.
- **Two hooks that every host fills.** The hooks are methods, not optional interfaces.
  `SetStatus` does nothing on Forgejo, which has no issue status. `NamedAt` returns nothing on
  GitHub, whose timeline keeps the name that a label had. Forgejo's rename rule is its `NamedAt`
  over `tracker.LabelNames`. The rule is that a label put on before it took its current name
  counts for no one.
- **Not the Forge port.** Issue intake is a tracker concern. `forge.Forge` stays what the engine
  and steps need from a code host. The core lives under `internal/forge` so that it can use
  `RepoRef` and the forge error kinds. `internal/archtest` lets it import only `internal/forge`
  and `internal/tracker`.
- **GitHub's issues go through `gh`.** The GitHub host calls `ghclient.REST`, so GitHub has one
  client. It has one token rule (an installation token per repository, or `GH_TOKEN`), one error
  classification and one redaction. A poll costs about `3 × repositories + jobs watched`
  REST calls. We measured the cost on 2026-12-15:
  - A `gh api` call on fakegh took 9.3 ms (median of 6 rounds of 40, range 9.0 to 12.0 ms). The
    same call in process took 0.09 ms.
  - The real `gh` starts in about 30 ms (20 runs). It opens a new TLS connection to
    api.github.com in about 50 ms (5 runs), and a kept-alive client reuses that connection.

  Each call therefore costs about 80 ms more on GitHub. For a poll of 5 repositories and 5 jobs
  every 60 s, that is about 1.6 s, and nobody waits on it.
- **Tests follow the split.** `labeltracker` tests the workflow once, against an in-memory host.
  Each adapter tests only its wire: what its fake receives and how it reads answers, including who
  put a label on (`Label.By`). `internal/sources` tests the `Poller`, and tests the pipeline-label
  rules once on `TrackerRules`.

## Alternatives considered

- **Add issue methods to `forge.Forge`.** Every forge would grow a tracker's methods that the
  engine and steps never call, and the tracker logic would still need a home.
- **Keep the HTTP client inside `internal/forge/github`.** Each call would be faster, but GitHub
  would keep two clients with two token rules and two error rules. The measured cost does not
  matter at a poll's interval.

- **Keep two copies.** Every change to the workflow, and every test of it, would happen twice.

## Consequences

- A forge whose issues a label hands over needs a `Host` of about 200 lines, mostly its wire
  types (GitHub's is 253, Forgejo's 206). It does not need a tracker of 500 to 800 lines.
- A rule about who may start work, such as a forge permission instead of `allowed_users`, is
  one change in `labeltracker` and one host method.
- `gh` must be on the control plane's `PATH` for GitHub Issues, as it already was for the GitHub
  forge.
