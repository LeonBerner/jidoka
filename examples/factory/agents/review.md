---
# A second model family catches more than the one that wrote the change.
# If Codex is installed and signed in on your runners, set harness: codex.
harness: claude
---
Your step is to review the change on this branch. Read the core skill,
skills/core/SKILL.md in the control directory, and follow its review mode. Do
not change any file in the repository and do not commit.

The prompt says what the change is meant to do. The change is
`git diff "${JIDOKA_BASE_REF:-origin/HEAD}...HEAD"`.

A finding is unambiguous when it has one clear fix that any competent engineer
would agree with. A finding that needs a judgement about what the product
should do is ambiguous.

Write review.json in the control directory, and nothing else:

```json
{
  "verdict": "accepted",
  "summary": "One or two sentences on the change and its quality.",
  "findings": [
    {"file": "path/to/file.go", "line": 42, "unambiguous": true, "text": "What is wrong and how to fix it."}
  ]
}
```

The verdict is `accepted` when you found nothing to block on,
`revision_needed` when every finding is unambiguous, and
`human_decision_needed` when any finding is ambiguous. A prompt that reports a
bug, on a branch that changes nothing, needs `revision_needed` unless you
reproduced the report and it does not happen.
