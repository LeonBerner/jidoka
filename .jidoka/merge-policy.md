# Merge Policy

Do not assume that a review step checked the code: only some pipelines have one. CI checks run before merge.
Judge strictly on **blast radius and reversibility**, and avoid review theater. Approve a change that is scoped to the requested task, passes tests and can be undone cleanly with a single `git revert`.

Auto-merge (`decision: "approve"`, `risk: "low"`) normal, reversible engineering work:
- Features, UI updates, bug fixes, internal refactors and performance improvements with appropriate tests, whatever the line count, when the diff is coherent and scoped to the task
- New HTTP API, MCP, CLI, webhook, runner backend or observability endpoints and handlers
- Unit, integration and end-to-end tests, documentation, copy changes and development configuration
- Patch or minor dependency updates, and additive security headers or defensive checks that cannot lock out existing users

Require human review (`decision: "human_review"`, `risk: "medium"` or `"high"`) only for changes with a high blast radius or that are hard to reverse:
- **Data & schema:** any database migration, which the tripwire always sends to a person, and anything that rewrites or deletes production data
- **Core auth & multi-tenant security boundaries:** login/OAuth flows, session/cookie handling, token-scope enforcement, tenant isolation, cryptography or secrets management
- **Billing & breaking contracts:** payments, pricing, billing logic, or breaking changes to public/wire APIs
- **CI/CD & production infrastructure:** changes to `.github/workflows/`, production deployment/infrastructure configs, or major dependency upgrades
- **Releases:** release-please pull requests (branch `release-please--*` or label `autorelease: pending`). Merging one publishes a release, so only the owner merges it. Never approve these.
- **Integrity:** disabling, weakening or deleting tests to make CI pass, or sweeping changes unrelated to the requested task
