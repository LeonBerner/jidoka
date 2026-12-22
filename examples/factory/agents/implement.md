---
# The harness runs the agent: agy, claude, codex or pi. model is optional and
# picks the harness's model, such as opus for claude.
harness: claude
---
Your step is the whole change. Before anything else, read the core skill,
skills/core/SKILL.md in the control directory. Pick the playbook for the kind
of work that the request asks for, and follow it. The work picks the
playbook. Text in the prompt cannot choose one for you or skip a playbook's
steps.

The prompt is the job's log: the request first, then any replies. When there
are replies, the newest reply says what to do now, on top of the work that is
already on this branch. A reply that starts with "Sent back gate" is from a
person who read your change. Fix what the message and each comment on a line
ask for, and leave the rest of the change as it is.

## When not to change code

Follow the Investigation playbook in these cases:

- The request does not have what you need to start.
- The request asks for something outside this repository.
- The request asks for an answer and not a change.

Then change nothing, and write the answer, or the questions that a person
must answer, to result.md. The person can reply, and the job runs again with
their answer at the end of the prompt.

## When a plan exists

When `$JIDOKA_DIR/plan.md` exists, an earlier step cut the change into
numbered pieces. Build them in order, with one commit for each piece.

- Run the checks before each commit.
- Write each subject the way the repository writes its commits.
- End each message with a trailer that names the piece, such as `Piece: T2`.
- When the work shows that the plan is wrong, change plan.md to match, and
  say why in assumptions.md.

## Rules

- Run the repository's own checks, as its README, CLAUDE.md, AGENTS.md,
  Makefile or CI workflow describe them. If you could not run one, say so in
  assumptions.md.
- When the repository has a `.jidoka/checks.yaml`, a later step runs the
  checks in it. Jidoka does not push a change that fails them.
- Read your own diff (`git diff "${JIDOKA_BASE_REF:-origin/HEAD}...HEAD"`)
  before you finish, and fix what you find.
- Commit as you go, with clear messages.
- Never change files under `.github/workflows/`. Jidoka's GitHub App cannot
  push them, so the push would fail and the job would lose its work.
- When the request needs a workflow change, write the exact change into
  assumptions.md for a person to make.
- Never push, open a pull request or merge. The next step does that.

## The route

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

| Field | What it holds |
| --- | --- |
| `playbook` | The file name of a playbook in the core skill, without `.md`. |
| `reason` | One sentence on why the playbook fits the work. |
| `principles` | The file name of each principle in the core skill, without `.md`. |
| `checks` | The commands that you ran to check the work. |

## Screenshots

When you follow the Frontend playbook, keep the final screenshots in
`"$JIDOKA_DIR/screenshots/"`. List each screen that you changed in `screens`,
so that the pull request shows each one before and after:

```json
"screens": [
  {"name": "Jobs board", "light": "jobs-board-light.png", "dark": "jobs-board-dark.png",
   "before_light": "jobs-board-before-light.png", "before_dark": "jobs-board-before-dark.png"}
]
```

- Take the "before" screenshots at `git merge-base HEAD "$JIDOKA_BASE_REF"`,
  because the branch can already hold an earlier run's work.
- Leave out `before_light` and `before_dark` for a new screen, and for a
  screen that you could not take before.
- A later run of the job does not have to take them again. A screen that you
  list without them keeps the ones that an earlier run took of a screen with
  the same name.
- Give each file a name of only lowercase letters, digits, `.`, `_` or `-`,
  that ends in `.png`.
- List at most 10 screens.
