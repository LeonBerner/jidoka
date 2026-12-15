# 0021: One label tracker for every forge's issues, over a port each forge fills

*   **Status:** Accepted
*   **Date:** 2026-12-15

## Context

GitHub Issues (`internal/sources/github_issues.go`) and Forgejo issues
(`internal/forge/forgejo/issues.go`) implemented the same workflow twice: list the open issues
that carry the trigger label, read who put each label on from the issue's timeline, start
(open, label, claim, comment), read replies with Jidoka's marker left out, then hand back, fail,
finish and read states. Even the comments were the same text. Each copy had its own tests of the
same behaviour, and GitHub Issues ran a third GitHub client of its own (`doJSON`, `Link`
paging, rate-limit detection, a token per repository) next to `ghclient` in the GitHub forge.

Planned work changes that workflow: pull request comments and `/jidoka` commands that start a
fix run (#360), and forge permissions and attribution (#339 to #342). With two copies, each such
change is made and tested twice.

## Decision

- **One core, `internal/forge/labeltracker`.** `labeltracker.Tracker` implements
  `tracker.Tracker` once: which issues are Jidoka's, who gave them, the start and the
  milestones, replies, states, the marker and the log-once claim and status warnings.
- **A thin port per forge, `labeltracker.Host`.** It lists labelled issues, the label events of
  an issue, and the repository's comments, reads an issue, opens or closes it, sets a status,
  adds and removes labels, comments and assigns. Two hooks are methods every host fills, not
  optional interfaces: `SetStatus` does nothing on Forgejo, which has no issue status, and
  `NamedAt` returns nothing on GitHub, whose timeline keeps the name a label had. Forgejo's
  rename rule (a label put on before it took its current name counts for no one) is its
  `NamedAt` over `tracker.LabelNames`. Each adapter builds its tracker: `github.NewIssues` and
  `forgejo.NewIssues`.
- **Not the Forge port.** Issue intake is a tracker concern; `forge.Forge` stays what the
  engine and steps need from a code host. The core lives under `internal/forge` so it can use
  `RepoRef` and the forge error kinds, and `internal/archtest` lets it import only
  `internal/forge` and `internal/tracker`.
- **GitHub's issues go through `gh`.** The GitHub host calls `ghclient.REST`, so GitHub has one
  client: one token rule (an installation token per repository, or `GH_TOKEN`), one error
  classification and one redaction. A poll costs about `3 × repositories + jobs watched`
  REST calls. Measured on 2026-12-15: a `gh api` call on fakegh took 9.3 ms (median of 6 rounds
  of 40, range 9.0 to 12.0 ms) against 0.09 ms for the same call in process; the real `gh`
  starts in about 30 ms (20 runs) and opens a new TLS connection to api.github.com in about
  50 ms (5 runs) that a kept-alive client reuses. So each call costs about 80 ms more on
  GitHub, about 1.6 s for a poll of 5 repositories and 5 jobs every 60 s, which nobody waits
  on.
- **Tests follow the split.** The workflow is tested once in `labeltracker` against an in-memory
  host. Each adapter tests only its wire: what its fake receives and how it reads answers,
  including who put a label on (`Label.By`). The `Poller` is tested in `internal/sources`, and
  the pipeline-label rules once on `TrackerRules`.

## Alternatives considered

- **Add issue methods to `forge.Forge`.** Every forge would grow a tracker's methods that the
  engine and steps never call, and the tracker logic would still need a home.
- **Keep the HTTP client inside `internal/forge/github`.** Faster per call, but GitHub would keep
  two clients with two token and error rules, and the measured cost does not matter at a poll's
  interval.
- **Keep two copies.** Every change to the workflow, and every test of it, twice.

## Consequences

- A forge whose issues are handed over by a label needs a `Host` of about 200 lines, mostly
  its wire types (GitHub's is 253, Forgejo's 206), not a tracker of 500 to 800.
- A rule about who may start work, such as a forge permission instead of `allowed_users`, is
  one change in `labeltracker` and one host method.
- `gh` must be on the control plane's `PATH` for GitHub Issues, as it already was for the GitHub
  forge.
