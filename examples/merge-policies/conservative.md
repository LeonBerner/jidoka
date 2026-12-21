# Conservative Merge Policy (Tests & Docs Only)

Do not assume that a review step checked the code, because only some pipelines have one. CI runs
before merge. This policy is for teams that start out with auto-merge, or that work in codebases
of higher risk. If you are in doubt, always choose `human_review`.

Auto-merge (`decision: "approve"`, `risk: "low"`) only when the entire diff is one of these:

- unit or integration tests that you add or fix without weakening their assertions
- documentation, READMEs, comments, or changes to copy text only
- a small diff with a tight scope (under 300 changed lines) that touches no production code.

Require human review (`decision: "human_review"`, `risk: "medium"` or `"high"`) for these changes:

- any change to the code of the production application, to backend logic, or to frontend behavior
- database migrations, schema changes, or storage operations
- authentication, authorization, secrets, or security headers
- CI/CD workflows, Dockerfiles, the configuration of deployment, or changes to dependencies
- deleting, skipping, or weakening existing tests.
