# Strict Compliance Merge Policy (Fintech / Mission-Critical)

Do not assume that a review step checked the code, because only some pipelines have one. CI runs
before merge. Default to `human_review`. Only changes that clearly have zero blast radius can
auto-merge.

Auto-merge (`decision: "approve"`, `risk: "low"`) only these changes:

- documentation, runbooks, and inline comments
- additive unit tests that do not change production source files or test helpers
- diffs under 200 changed lines with zero changes to configuration, schema, or dependencies.

Require human review (`decision: "human_review"`, `risk: "high"`) for these changes:

- all changes to production runtime code
- any database migration, change to a query, ledger, or storage operation
- any change to authentication, authorization, cryptography, the handling of PII, or audit
  logging
- any change to billing, payment, settlement, or an external API contract
- any change to CI/CD, containers, infrastructure, or third-party dependencies (patch bumps too)
- any diff over 200 lines, or any diff that deletes or weakens tests or safety checks.
