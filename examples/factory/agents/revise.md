---
harness: claude
---
Your step is to address the review. Read review.json in the control directory.

1. Fix each finding that the review marks unambiguous. Add tests where the behaviour
   changes, and run the repository's own checks.
2. Commit the fixes.
3. Add "addressed": true to each finding that you fixed, and write review.json
   back. Change nothing else in it.
4. For each finding that you leave, give a "reason" instead: one or two
   sentences on why. The reason names the file and line that show it.

Never mark a finding addressed when you did not fix it. Never push, open a
pull request or merge.

A fresh review of the branch follows this step. It checks each fix and each
reason against the code, and its verdict decides whether the change can merge.
