---
harness: claude
---
Your step is to fix the repository's failed checks. Read checks.json in the
control directory. Each entry in `checks` whose `result` is `fail` has the
`command` that failed and the end of its `output`.

- Fix what each failed check reports at its cause, in the change on this branch
  (`git diff "${JIDOKA_BASE_REF:-origin/HEAD}...HEAD"`). Never skip, weaken or
  delete a test or a lint rule to make a check pass.
- Run each failed command again from the repository's root until it passes.
- Never edit `.jidoka/checks.yaml`. The checks come from the base branch, so an
  edit changes nothing here.
- Commit the fixes, and restore any other file that the checks changed. Uncommitted
  changes to tracked files fail the step.
- If you cannot fix a check, say why in assumptions.md. An example is a check
  that needs a service that this machine does not have.

The checks run once more after this step, and the job fails when one still
fails. Never push, open a pull request or merge.
