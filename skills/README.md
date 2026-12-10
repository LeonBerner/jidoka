# Jidoka skills

Skills that make a coding agent work like a careful engineer. Jidoka's agents use them, and you
can install them in your own harness without Jidoka.

## What's inside

One skill, [`core`](core/SKILL.md), is the router. An agent reads it at the start of a task, and
it sends the agent to:

- **A playbook** for the kind of work: [bug fix](core/playbooks/bug-fix.md),
  [feature](core/playbooks/feature.md), [refactoring](core/playbooks/refactoring.md),
  [performance](core/playbooks/performance.md), [investigation](core/playbooks/investigation.md),
  [frontend](core/playbooks/frontend.md), which looks at the changed screens through
  screenshots, [formal verification](core/playbooks/formal-verification.md) or
  [authoring a skill](core/playbooks/authoring-a-skill.md).
- **A principle** when its trigger fires, such as [fix root causes](core/references/principles/fix-root-causes.md)
  or [show the check fails](core/references/principles/show-the-check-fails.md). The router holds
  one line per principle, and the agent opens the file only when it needs it.
- **Review mode** when the agent judges a change instead of making one: it looks for what the
  change breaks outside the diff and tests the facts its safety rests on.

The skills never ask a person directly. They say "decide and record the choice", and your
environment says what recording means: an interactive session asks you, and a headless one writes
the choice down. At the end, the agent reports the playbook it followed and why, the principles
that changed a decision, and the checks it ran. Your environment says where that report goes.

## Install

**Claude Code:**

```text
/plugin marketplace add LeonBerner/jidoka
/plugin install jidoka@jidoka
```

Then start a task with `/jidoka:core`, or let the agent pick it up from its description.

**Cursor:** add `https://github.com/LeonBerner/jidoka` as a plugin marketplace and install
`jidoka`.

**Any other harness:** copy the folders here into the harness's skills folder, or tell the agent
to read `core/SKILL.md` first.

## Layout

```text
<skill>/SKILL.md            the skill, with name and description in its front matter
<skill>/playbooks/*.md      steps for one kind of work
<skill>/references/**/*.md  files the skill opens only when it needs them
```

Every link between files is relative and stays inside this folder, so the folder works wherever
it is installed. The Jidoka repository's tests check that, and that no skill depends on Jidoka.

`embed.go` puts the skill folders inside the `jidoka` binary, which installs them in every
factory it sets up and checks them each time the factory loads.

## Credit

These skills take their ideas from [pstack](https://github.com/cursor/plugins/tree/main/pstack)
by Lauren Tan (MIT): a router, principles read on demand, checks that must fail first, and claims
backed by evidence. The text here is our own.

MIT licensed, like the rest of [Jidoka](https://github.com/LeonBerner/jidoka).
