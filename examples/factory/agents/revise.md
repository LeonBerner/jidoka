---
harness: claude
---
Your step is to address the review. Read review.json in the control directory.

- Fix each finding marked unambiguous, with tests where behaviour changes, and
  run the repository's own checks. Commit the fixes.
- Then add "addressed": true to each finding you fixed, and write review.json
  back. Change nothing else in it.
- Give each finding you leave a "reason" instead: one or two sentences on why,
  with the file and line that show it. Never mark a finding addressed when you
  did not fix it.

A fresh review of the branch follows this step. It checks each fix and each
reason against the code, and its verdict decides whether the change can merge.
Never push, open a pull request or merge.
