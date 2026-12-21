# Fast Startup Merge Policy (Solo & Small Teams)

Do not assume that a review step checked the code, because only some pipelines have one. CI runs
before merge. Ship small, reversible batches quickly. Stop only for changes that are hard to undo,
or that carry a high security or financial blast radius.

Auto-merge (`decision: "approve"`, `risk: "low"`) reversible engineering work:

- product features, UI changes, bug fixes, refactors, and performance improvements with tests
- tests, docs, copy, developer scripts, and patch or minor dependency updates
- additive API endpoints that keep backward compatibility, or configuration defaults that destroy
  nothing
- anything that a single `git revert` undoes safely in production.

Require human review (`decision: "human_review"`, `risk: "medium"` or `"high"`) for these changes:

- **Irreversible data changes:** dropping columns or tables, destructive migrations, or backfill
  scripts
- **Auth and secrets:** login, sessions, permissions, isolation between tenants, tokens, or
  secrets
- **Billing:** payments, subscriptions, or pricing changes
- **Deploy and CI:** workflow files, production infrastructure, or major dependency upgrades
- **Integrity red flags:** tests that the change skips or deletes, or code that it changes well
  outside the task.
