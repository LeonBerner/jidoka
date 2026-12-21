# 0002: No backward compatibility before the first users

*   **Status:** Accepted
*   **Date:** 2026-12-05

Jidoka has no users yet, so a change can break the public API, the runner protocol,
`config.yaml`, factory files, CLI flags and database schemas. Rename without aliases.
Delete a route instead of deprecating it. Start a database fresh instead of migrating its
data. Runners and the control plane ship together, so neither has to understand an older
version of the other.

Compatibility work would protect nobody. It would also leave aliases and fallbacks for
every later change to step around. `main` must still build and pass its tests after every
change.

Write a new ADR that supersedes this one before the first release that people depend on.
