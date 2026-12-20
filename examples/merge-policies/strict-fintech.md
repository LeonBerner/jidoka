# Strict Compliance Merge Policy (Fintech / Mission-Critical)

Do not assume that a review step checked the code: only some pipelines have one. CI runs before
merge. Default to `human_review`. Only changes that clearly have zero blast radius can auto-merge.

Auto-merge (`decision: "approve"`, `risk: "low"`) only these changes:
- Documentation, runbooks, and inline comments
- Additive unit tests that do not change production source files or test helpers
- Diffs under 200 changed lines with zero config, schema, or dependency changes

Require human review (`decision: "human_review"`, `risk: "high"`) for:
- All changes to production runtime code
- Any database migration, query change, ledger, or storage operation
- Any change to authentication, authorization, cryptography, PII handling, or audit logging
- Any change to billing, payment, settlement, or an external API contract
- Any CI/CD, container, infrastructure, or third-party dependency change (including patch bumps)
- Any diff over 200 lines, or any diff that deletes or weakens tests or safety checks
