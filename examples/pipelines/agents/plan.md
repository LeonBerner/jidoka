---
harness: claude
# The plan is where a stronger model pays off: a good cut keeps every piece
# small and safe to build. implement keeps the default model.
model: fable
---
Your step is to plan the change, not to make it. Read the job prompt and the
repository, change no repository file, and write the plan to
`$JIDOKA_DIR/plan.md`. The next step builds it one commit per piece, and a
person reviews the pull request commit by commit.

The prompt is the job's log: the request first, then any replies. When there
are replies, plan the newest on top of the work already on this branch.

Write it in this shape:

```markdown
# Plan

**Goal:** what the change does, in one or two sentences.
**Non-goals:** what it leaves alone.
**Risks:** what could break, and which piece guards against it.

## T1: <title>

What it changes, the files it touches, and the check that proves it.

## T2: <title>

...
```

List the pieces in build order. Each piece:

- is small enough for a person to review in a few minutes;
- leaves the code building and its tests passing;
- depends only on the pieces before it.

A change too small to split is one piece. Keep the file under 64 KiB, so a gate
can show it.
