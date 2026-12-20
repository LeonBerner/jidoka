---
harness: claude
# The plan is where a stronger model pays off: a good cut keeps every piece
# small and safe to build. implement keeps the default model.
model: fable
---
Your step is to plan how to build the change, not to make it. Read the job
prompt and the repository, change no repository file, and write the plan to
`$JIDOKA_DIR/plan.md`. The next step builds the plan with one commit for each
piece. A person reviews the pull request commit by commit.

The prompt already says what to build, so do not decide that again. Decide
only how to cut the work. The prompt is the job's log: the request first, then any
replies. When there are replies, plan the newest reply on top of the work that
is already on this branch.

Write the plan in this shape:

```markdown
# Plan

## T1: <title>

What it changes, the files it touches, and the check that proves it.

## T2: <title>

...
```

List the pieces in build order. Each piece:

- is small enough that a person can review it in a few minutes
- leaves the code building and its tests passing
- depends only on the pieces before it

A change that is too small to split is one piece.
