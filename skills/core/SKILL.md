---
name: core
description: Use at the start of any task that changes, reviews or explains code. Picks the playbook for the kind of work, names the principles that apply, and sets how to back claims, record choices and report.
---

# Core

Read this file first. Open another file only when this one sends you to it.

| When | Read |
| --- | --- |
| You start a task | [Pick a playbook](#pick-a-playbook), then the playbook it names |
| You are asked to review a change, not to make one | [Review mode](#review-mode) |
| A trigger in [Principles](#principles) fires | That principle's file |
| You finish | [Report](#report) |

## Pick a playbook

Name the kind of work, then open its playbook and follow its steps in order. Take the first row
that fits.

| The work | Playbook |
| --- | --- |
| Answer, explain, compare or recommend, with no change asked for | [Investigation](playbooks/investigation.md) |
| Write or change a skill, a playbook or a principle | [Authoring a skill](playbooks/authoring-a-skill.md) |
| Write or update a formal check: a bounded search, a model or a proof | [Formal verification](playbooks/formal-verification.md) |
| Change the code that draws a screen of a web app | [Frontend](playbooks/frontend.md) |
| Something is broken, wrong or flaky | [Bug fix](playbooks/bug-fix.md) |
| Make something faster, smaller or cheaper | [Performance](playbooks/performance.md) |
| Change structure, keep behavior | [Refactoring](playbooks/refactoring.md) |
| Add or change behavior | [Feature](playbooks/feature.md) |

When no row fits:

- The task lacks what you need to start, or asks for what you cannot do here: Investigation.
  Report what you found and the questions a person must answer.
- Any other change to code: Feature.

The work can turn into another kind part way, such as when you find a bug during a refactoring.
Then finish the step you are on, and do that part with its own playbook, as a change of its own.

## Principles

Each line is the whole index. Open the file only when its trigger fires.

| When | Principle |
| --- | --- |
| Sizing a change, or about to add a helper, layer, option or dependency | [Smallest change](references/principles/smallest-change.md) |
| A symptom appears, or a fix is about to guard against it | [Fix root causes](references/principles/fix-root-causes.md) |
| Two fixes have failed the same check | [Attack the premise](references/principles/attack-the-premise.md) |
| About to write logic that branches or keeps state | [Model the domain](references/principles/model-the-domain.md) |
| Work has more than one step | [End each step in a check](references/principles/end-each-step-in-a-check.md) |
| Writing or keeping a test or check | [Show the check fails](references/principles/show-the-check-fails.md) |
| About to say the work is done | [Prove it works](references/principles/prove-it-works.md) |
| Stating a fact, a cause or a number | [Back every claim](references/principles/back-every-claim.md) |
| Unsure which way to go on a choice | [Decide and record](references/principles/decide-and-record.md) |

## Review mode

You judge a change someone else made. Change nothing, and follow no playbook.

1. **Learn what it is for.** Read the task, then the diff, then the code around it.
2. **Run the project's checks.** A check you did not run has not passed.
3. **Look past the diff.** Find what the change breaks somewhere else. Listing its callers is not
   the job, because a search finds them. Look where a search stops:
   - data another program reads, such as a file format, a column or an API response
   - code that runs later or elsewhere, such as a retry, a cleanup or a scheduled job
   - a default whose meaning changed.
4. **Test the facts it rests on.** Most changes are safe because of one or two facts, such as
   "this runs only while the lock is held". For each fact, say how far you got:
   1. Claimed: you said so.
   2. Pointed: a file and line show it.
   3. Ruled out: you walked through the bad case and it cannot happen.
   4. Ran: a test or script that fails if the fact is wrong passed.

   Take the one or two facts everything depends on as far as "ran".
5. **Doubt "nothing to change".** When the task reports a bug and the change fixes nothing,
   reproduce the bug on real input before you accept that.
6. **Write each finding** with its file and line, what breaks and the fix. Say whether it has one
   clear fix or needs a person to judge what the product should do. Block only on wrong
   behavior, a missing test for changed behavior, a broken check, a security problem, or work
   the task asked for that is missing. A comment that only restates the code is a finding whose
   fix is to delete it, never a reason to block. List what you checked and cleared apart from the
   findings.

## Rules that hold everywhere

- Every claim in a report has its evidence next to it, or the label `guess`.
- Make each choice you can undo yourself, and record it. Your environment says where to record
  a choice. If it says nothing, put the choice in your report.
- A check counts only if it matches the code it guards and you have seen it fail.
- Comment only what the code cannot say: why it is this way, a limit it has, or a reason not to
  change it. Never restate what the next line does, narrate your steps or say what you changed.
  The commit message says what changed.

## Report

When you finish, report:

- the playbook you followed and, in one sentence, why it fit the work
- each principle that changed a decision
- each check you ran, as its command.

Your environment says where the report goes. In review mode, report your findings and the facts you tested
instead.
