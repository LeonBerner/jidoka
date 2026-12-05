# 0002: No backward compatibility before the first users

*   **Status:** Accepted
*   **Date:** 2026-12-05

Jidoka has no users yet, so changes may break the public API, the runner protocol,
`config.yaml`, factory files, CLI flags and database schemas. Rename without aliases,
delete a route instead of deprecating it, and start a database fresh instead of
migrating its data. Runners and the control plane ship together, so neither has to
understand an older version of the other.

Compatibility work would protect nobody, and it would leave aliases and fallbacks for
every later change to step around. `main` still has to build and pass its tests after
every change.

Write a new ADR that supersedes this one before the first release that people depend on.
