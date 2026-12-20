# Default Merge Policy

Do not assume that a review step checked the code, because only some pipelines have one. CI
checks run before merge. Judge the blast radius and how easily a person can reverse the change.

Auto-merge (`decision: "approve"`, `risk: "low"`) normal, reversible engineering work:

- features, UI updates, bug fixes, refactors, additive security headers or checks, and internal
  improvements with appropriate tests
- unit or integration tests, documentation, changes to copy, and routine maintenance
- changes that match the request, have a clear scope, and that a single `git revert` can safely
  undo.

Require human review (`decision: "human_review"`, `risk: "medium"` or `"high"`) for changes with a
high blast radius, or changes that are hard to revert:

- **Data and schema:** database migrations, schema changes, or destructive operations on data or
  storage
- **Security and identity:** authentication, authorization, permissions, the logic of sessions,
  cookies or tokens, cryptography, or secrets
- **Money and external contracts:** billing, payments, pricing, or changes that break a public API
  or a wire protocol
- **Release and supply chain:** CI/CD workflows, the configuration of deployment or
  infrastructure, or new dependencies and major dependency upgrades
- **Integrity red flags:** tests or safety checks that the change disables or deletes, or sweeping
  changes outside the requested task.
