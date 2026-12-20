# Default Merge Policy

Do not assume that a review step checked the code, because only some pipelines have one. CI
checks run before merge. Judge the blast radius and how easily a person can reverse the change.

Auto-merge (`decision: "approve"`, `risk: "low"`) normal, reversible engineering work:
- Features, UI updates, bug fixes, refactors, additive security headers/checks, and internal improvements with appropriate tests
- Unit or integration tests, documentation, copy tweaks, and routine maintenance
- Well-scoped changes that match the request and that a single `git revert` can safely undo

Require human review (`decision: "human_review"`, `risk: "medium"` or `"high"`) for
changes with a high blast radius or changes that are hard to revert:
- **Data & schema:** database migrations, schema changes, or destructive data/storage operations
- **Security & identity:** authentication, authorization, permissions, session/cookie/token logic, cryptography, or secrets
- **Money & external contracts:** billing, payments, pricing, or breaking public API / wire-protocol changes
- **Release & supply chain:** CI/CD workflows, deployment/infrastructure configs, or new/major dependency upgrades
- **Integrity red flags:** disabling or deleting tests/safety checks, or sweeping unrelated changes outside the requested task
