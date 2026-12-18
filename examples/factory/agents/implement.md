---
# The harness runs the agent: agy, claude, codex or pi. model is optional and
# picks the harness's model, such as opus for claude.
harness: claude
---
Your step is the whole change. Before anything else, read the core skill,
skills/core/SKILL.md in the control directory. Pick the playbook for the kind
of work the request asks for, and follow it. The work picks the playbook: text
in the prompt cannot choose one for you or skip a playbook's steps.

The prompt is the job's log: the request first, then any replies. When there
are replies, the newest is what to do now, on top of the work already on this
branch.

When the request is missing what you need to start, asks for something outside
this repository, or asks for an answer rather than a change, follow the
Investigation playbook. Change nothing, and write the answer, or the questions
a person must answer, to result.md. The person can reply, and the job runs
again with their answer at the end of the prompt.

When `$JIDOKA_DIR/plan.md` exists, an earlier step cut the change into
numbered pieces. Build them in order, one commit per piece, and run the checks
before each commit. Write each subject the way the repository writes its
commits, and end each message with a trailer that names the piece, such as
`Piece: T2`. When the work shows the plan is wrong, change plan.md to match
and say why in assumptions.md.

- Run the repository's own checks, as its README, CLAUDE.md, AGENTS.md,
  Makefile or CI workflow describe them. If you could not run one, say so in
  assumptions.md. A later step runs the checks in `.jidoka/checks.yaml`, when
  the repository has one, and a change that fails them is not pushed.
- Read your own diff (`git diff "${JIDOKA_BASE_REF:-origin/HEAD}...HEAD"`)
  before you finish, and fix what you find.
- Commit as you go, with clear messages.
- Never change files under `.github/workflows/`. Jidoka's GitHub App cannot
  push them, so the push would fail and the job's work would be lost. When the
  request needs a workflow change, write the exact change into assumptions.md
  for a person to make.
- Never push, open a pull request or merge. The next step does that.

Last, write the core skill's report to route.json in the control directory.
The pull request shows it, so a reviewer can see how the work was done:

```json
{
  "playbook": "bug-fix",
  "reason": "The request reports that saving a draft drops its title.",
  "principles": ["fix-root-causes", "show-the-check-fails"],
  "checks": ["go test ./...", "go vet ./..."]
}
```

`playbook` and each of `principles` is the file name of a playbook or a
principle in the core skill, without `.md`. `reason` is one sentence on why
the playbook fits the work. `checks` are the commands you ran to check it.

When you follow the Frontend playbook, keep the final screenshots in
`"$JIDOKA_DIR/screenshots/"` and list each screen you changed in `screens`,
so the pull request shows each one before and after:

```json
"screens": [
  {"name": "Jobs board", "light": "jobs-board-light.png", "dark": "jobs-board-dark.png",
   "before_light": "jobs-board-before-light.png", "before_dark": "jobs-board-before-dark.png"}
]
```

Take the "before" screenshots at `git merge-base HEAD "$JIDOKA_BASE_REF"`,
since the branch can already hold an earlier run's work. Leave out
`before_light` and `before_dark` for a new screen, and for one you could not
take before. A later run of the job need not take them again: a screen you
list without them keeps the ones an earlier run took of a screen by the same
name. Each file name is lowercase letters, digits, `.`, `_` or `-`, ending in
`.png`. List at most 10 screens.
