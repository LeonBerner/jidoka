---
name: core
description: Use at the start of any task that changes or explains code. Picks the playbook for the kind of work, names the principles that apply, and sets how to back claims and record choices.
---

# Core

Read this file first. Read every other file only when the tables below send you to it.

## 1. Pick a playbook

Name the kind of work, then open its playbook and follow its steps in order.

| The task | Playbook |
| --- | --- |
| Something is broken, wrong or flaky | [Bug fix](playbooks/bug-fix.md) |
| Add or change behavior | [Feature](playbooks/feature.md) |
| Change structure, keep behavior | [Refactoring](playbooks/refactoring.md) |
| Explain, compare or recommend, with no code change | [Investigation](playbooks/investigation.md) |

When a task fits two rows, take the first. A bug found during a refactoring is a bug fix of its
own. When no row fits, use Feature and say so in your report.

## 2. Read a principle when its trigger fires

Each line is the whole index. Open the file only when its trigger fires.

| When | Principle |
| --- | --- |
| Sizing a change, or tempted to add a layer, option or helper | [Smallest change](references/principles/smallest-change.md) |
| A symptom appears, or a fix is about to guard against it | [Fix root causes](references/principles/fix-root-causes.md) |
| Two fixes have failed the same check | [Attack the premise](references/principles/attack-the-premise.md) |
| About to write logic that branches or keeps state | [Model the domain](references/principles/model-the-domain.md) |
| Work has more than one step | [End each step in a check](references/principles/end-each-step-in-a-check.md) |
| Writing or keeping a test or check | [Show the check fails](references/principles/show-the-check-fails.md) |
| About to say the work is done | [Prove it works](references/principles/prove-it-works.md) |
| Stating a fact, a cause or a number | [Back every claim](references/principles/back-every-claim.md) |
| Unsure which way to go on a choice | [Decide and record](references/principles/decide-and-record.md) |

## 3. Rules that hold everywhere

- Every claim in a report has its evidence next to it, or the label `guess`.
- Make each choice you can undo yourself, and record it. Your environment says where a choice
  is recorded. If it says nothing, put the choice in your report.
- A check counts only if it matches the code it guards and you have seen it fail.
- When you finish, report which playbook you followed and which principles changed a decision.
