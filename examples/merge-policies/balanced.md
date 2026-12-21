# Balanced Merge Policy (Standard SaaS Team)

Do not assume that a review step checked the code, because only some pipelines have one. CI runs
before merge. Judge the blast radius and how easily a person can reverse the change: can a single
`git revert` undo it cleanly? When in doubt, choose `human_review`.

Auto-merge (`decision: "approve"`, `risk: "low"`) normal, reversible work:

- features with a clear scope, UI updates, bug fixes and internal refactors with appropriate tests
- unit or integration tests, documentation, changes to copy, and routine maintenance
- additive security headers or defensive checks that cannot lock out existing users
- pull requests under ~400 changed lines that match the requested task.

Require human review (`decision: "human_review"`, `risk: "medium"` or `"high"`) for these changes:

- **Data and schema:** database migrations, schema changes or destructive operations on data
- **Security and identity:** authentication, authorization, sessions, tokens, cryptography or
  secrets
- **Money and external contracts:** billing, payments, pricing or changes that break a public API
- **Release and supply chain:** CI/CD workflows, the configuration of deployment or
  infrastructure, or new dependencies and major dependency upgrades
- **Size and integrity:** large diffs (over ~400 lines), tests that the change disables or
  deletes, or sweeping edits outside the task.
