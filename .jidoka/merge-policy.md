# Merge Policy

Judge each change by two things: its blast radius, and how easily someone can reverse it. Do not
judge the change for show. Approve a change that does the requested task, passes its tests and
can be undone with a single `git revert`.

Do not assume that a review step checked the code, because only some pipelines have one. CI checks
run before the merge.

## Approve

Approve normal engineering work that someone can reverse, with `decision: "approve"` and
`risk: "low"`. This verdict lets Jidoka merge the change by itself. This work includes:

- features, UI updates, bug fixes, internal refactors and performance improvements with the tests
  they need. The line count does not matter when the diff is coherent and does the requested task.
- new HTTP API, MCP, CLI, webhook, runner backend or observability endpoints and handlers
- unit, integration and end-to-end tests, documentation, copy changes and development
  configuration
- patch or minor dependency updates
- security headers or defensive checks that add protection and cannot lock out existing users

## Send to a person

Ask for a person's review only for a change with a high blast radius or one that is hard to
reverse. Use `decision: "human_review"` and `risk: "medium"` or `"high"` for these changes:

- **Data and schema:** any database migration, which the tripwire always sends to a person. Also
  anything that rewrites or deletes production data.
- **Core auth and boundaries between tenants:** login and OAuth flows, session and cookie
  handling, the enforcement of token scopes, tenant isolation, cryptography and secrets management.
- **Billing and breaking contracts:** payments, pricing, billing logic, and breaking changes to
  public or wire APIs.
- **CI/CD and production infrastructure:** changes to `.github/workflows/`, configs for production
  deployment or infrastructure, and major dependency upgrades.
- **Releases:** release-please pull requests, with the branch `release-please--*` or the label
  `autorelease: pending`. A merge of one publishes a release, so only the owner merges it. Never
  approve these.
- **Instructions to agents:** any change to an `AGENTS.md` file or to a page in `docs/dev/`, because
  every later agent follows them.
- **Integrity:** tests that a change disables, weakens or deletes to make CI pass. Also sweeping
  changes that the requested task does not need.
