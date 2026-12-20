# Conservative Merge Policy (Tests & Docs Only)

Do not assume a review step checked the code: only some pipelines have one. CI runs before merge.
This policy is for teams that start out with auto-merge, or that work in higher-risk codebases.
If you are in doubt, always choose `human_review`.

Auto-merge (`decision: "approve"`, `risk: "low"`) only when the entire diff is:
- Unit or integration tests (tests that you add or fix without weakening their assertions)
- Documentation, READMEs, comments, or copy-only text tweaks
- Small, tightly scoped diffs (under 300 changed lines) that touch no production code

Require human review (`decision: "human_review"`, `risk: "medium"` or `"high"`) for:
- Any change to production application code, backend logic, or frontend behavior
- Database migrations, schema changes, or storage operations
- Authentication, authorization, secrets, or security headers
- CI/CD workflows, Dockerfiles, deployment configs, or dependency changes
- Deleting, skipping, or weakening existing tests
