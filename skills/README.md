# Tsune skills

These skills make a coding agent work like a careful engineer. Tsune's agents read them at the
start of each task. `embed.go` puts the skill folders inside the `tsune` binary. They
are in effect in every factory that does not replace them, and Tsune checks them each time the
factory loads.

## Contents

One skill, [`core`](core/SKILL.md), is the router. An agent reads it at the start of a task, and
it sends the agent to one of these:

- **A playbook** for the kind of work. The playbooks are [bug fix](core/playbooks/bug-fix.md),
  [feature](core/playbooks/feature.md), [refactoring](core/playbooks/refactoring.md),
  [performance](core/playbooks/performance.md), [investigation](core/playbooks/investigation.md),
  [frontend](core/playbooks/frontend.md), [formal verification](core/playbooks/formal-verification.md)
  and [authoring a skill](core/playbooks/authoring-a-skill.md). The frontend playbook looks at the
  changed screens through screenshots.
- **A principle**, when its trigger fires. Examples are
  [fix root causes](core/references/principles/fix-root-causes.md) and
  [show the check fails](core/references/principles/show-the-check-fails.md). The router holds
  one line for each principle, and the agent opens the file only when it needs it.
- **Review mode**, when the agent judges a change and does not make one. In review mode the agent
  looks for what the change breaks outside the diff. It also tests the facts that the change's
  safety rests on.

## Layout

```text
<skill>/SKILL.md            the skill, with name and description in its front matter
<skill>/playbooks/*.md      steps for one kind of work
<skill>/references/**/*.md  files the skill opens only when it needs them
```

Every link between files is relative and stays inside this folder, so the links still work in a
factory. `go test ./internal/archtest` checks that.

## How the skills fit an environment

The skills never ask a person directly. They say "decide and record the choice", and your
environment says what recording means. An interactive session asks you. A headless session writes
the choice down.

At the end, the agent reports the playbook that it followed and why. It also reports the
principles that changed a decision, and the checks that it ran. Your environment says where that
report goes.

## Credit

These skills take their ideas from [pstack](https://github.com/cursor/plugins/tree/main/pstack)
by Lauren Tan (MIT). The ideas are a router, principles read on demand, checks that must fail
first, and claims backed by evidence. The text here is our own.

The skills are MIT licensed, like the rest of [Tsune](https://github.com/LeonBerner/tsune).
