# Agents and skills

An agent is a file in `factory/agents/` that tells a harness how to run a model. It names the
harness, the model, how hard the model thinks and what to tell it. A step runs an agent with
`agent:` or with `tsune agent <name>`. Skills in `factory/skills/` tell every agent how to work,
in any harness. A project overlay in `factory/projects/` changes the prompts and skills for the
jobs of one project.

## Write an agent

1. Make sure that the harness is installed and signed in on each runner.
2. Write the agent file, `factory/agents/<name>.md`, with front matter and a prompt:

   ```markdown
   ---
   harness: codex        # agy, claude, codex, pi or acp
   model: gpt-5-codex    # optional; the harness's default otherwise
   effort: high          # optional; how hard the model thinks
   command: /opt/codex   # optional; the program to run, if it is not on PATH. acp needs one
   ---
   Review the change on this branch...
   ```

3. Name the agent in a step of a pipeline, with `agent: <name>`.
4. Run `tsune reload`.

To use a different agent for a step, change `harness` in its file. To change what a step asks
for, edit its prompt.

A separate review step finds the most when a different model family reviews the change than
the one that wrote it. [`cross-model-review.yaml`](../examples/pipelines/cross-model-review.yaml)
adds such a step. If Codex or agy is on your runners, set `harness: codex` or `harness: agy` on
the `review` step or in `agents/review.md`.

## Set the effort and an advisor

`effort:` says how hard the model thinks. `advisor:` names a second model, usually a stronger
one, that the agent can ask while it works. A mechanical step can run at `low`. A step that
decides something can run at `high` with an advisor.

1. Set `effort:` and, for `claude`, `advisor:` in the agent file:

   ```markdown
   ---
   harness: claude
   model: sonnet
   effort: high
   advisor: opus
   ---
   ```

2. Run `tsune reload`.

A pipeline, a step or a job can
[override](pipelines.md#extends) both
settings, as it can the model. [Effort levels](#effort-levels) lists the levels for each harness.

## Run any agent that speaks ACP

`harness: acp` runs a coding agent that Tsune has no code for, if it speaks the
[Agent Client Protocol](https://agentclientprotocol.com) (ACP). The example uses OpenCode.

1. Install the program on the runner, and list it under
   [`acp:`](runners.md#which-jobs-a-runner-takes) in `runner.yaml`.
2. Give the program a key or a login on the runner, as
   [Sign-in for an ACP agent](#sign-in-for-an-acp-agent) says.
3. Write the agent file. Set `command:` to the program, then the arguments that make it speak
   ACP:

   ```markdown
   ---
   harness: acp
   command: opencode acp
   model: anthropic/claude-sonnet-4-5
   ---
   Review the change on this branch...
   ```

4. Run `tsune reload`.

### Sign-in for an ACP agent

Tsune never signs an agent in. An agent that needs a sign-in fails the step with `sign in to
<program> on the runner, or set its key in the runner's env`. Give it one of these:

- **A key.** Set the API key of the agent in the environment of the runner. Name the key in
  `env:` in `runner.yaml`, or in `docker.env` for a Docker runner.
- **The login of the runner.** Sign the program in on the runner, as the user of the runner, and
  set `login: true`. A sandboxed run gets a private home with only the login files of Codex and
  Pi. Add the folder below your home where the program keeps its login to `login.copy`.
  [Login mode](credentials.md#login-mode) says more.

## Add a skill

1. Make a folder in `factory/skills/` with a `SKILL.md`, and any files that it links to, at any
   depth:

   ```markdown
   ---
   name: core            # the folder's name
   description: Use at the start of any task that changes, reviews or explains code...
   ---
   Read this file first...
   ```

2. Run `tsune reload`. If a skill is broken, the factory does not load, and the error names the
   skill:

   ```text
   skill core: playbooks/bug-fix.md:12 links to ../nope.md, which is not in skills/: fix the link or add the file
   ```

[Broken skills](#broken-skills) lists what breaks a skill.

## Add a project overlay

A project overlay holds the prompts and skills for the jobs of one project, in
`factory/projects/<repo>/`. `<repo>` is the repository as Tsune stores it: `owner/name` on
GitHub, and `host/owner/name` on any other forge.

1. Make the folder of the project, with `prompts/<name>.md` files, `skills/<skill>/` folders or
   both:

   ```text
   factory/projects/
     acme/web/prompts/rules.md                   added to prompts/rules.md for acme/web
     acme/web/skills/core/SKILL.md               replaces skills/core for acme/web
     codeberg.org/acme/api/prompts/release.md    a prompt only acme/api has
   ```

2. Run `tsune reload`. A run keeps the overlay that it had when it joined the queue. So the
   change applies to the runs that join the queue after the reload.

[How an overlay applies](#how-an-overlay-applies) says what each file does.

## Agent file fields

| Field | Required | What it sets |
| --- | --- | --- |
| `harness` | Yes | The harness that runs the agent: `agy`, `claude`, `codex`, `pi` or `acp` |
| `model` | No | The model to ask for. Without it, the harness uses its default |
| `effort` | No | How hard the model thinks. [Effort levels](#effort-levels) lists the levels |
| `advisor` | No | A second model that the agent can ask while it works. Only `claude` has one |
| `command` | For `acp` | The program to run, if it is not on `PATH`. For `acp`, the program and its arguments, split on spaces with no shell |

## Harnesses

Each harness must be installed and signed in on the runner.

| Harness | Runs |
| --- | --- |
| `claude` | `claude --print --output-format stream-json`, with the system prompt added to the one of Claude Code. [Claude Code through ACP](#claude-code-through-acp) says when the adapter runs it instead |
| `codex` | `codex exec --json`, with the system prompt first in the message, because Codex takes no separate one. Codex reports tokens but no cost |
| `pi` | `pi --print --mode json --no-session`, with the system prompt added to the one of Pi |
| `agy` | The Antigravity CLI of Google: `agy --print <prompt> --output-format stream-json --dangerously-skip-permissions`. The system prompt comes first in the prompt, because agy takes no separate one. It runs Gemini models such as `gemini-4-neon-high`. agy reports tokens but no cost |
| `acp` | Any agent that speaks the Agent Client Protocol, through the same client as the adapter of Claude Code. It runs the program and arguments that `command:` names, with the system prompt first in the prompt. [An agent through ACP](#an-agent-through-acp) says how Tsune runs it |

## Effort levels

| Harness | `effort` | Passed as | `advisor` |
| --- | --- | --- | --- |
| `claude` | `low`, `medium`, `high`, `xhigh`, `max` | `--effort` | yes, as `--advisor` |
| `codex` | `low`, `medium`, `high`, `xhigh`, `max`, `ultra` | `-c model_reasoning_effort=` | no |
| `pi` | `off`, `minimal`, `low`, `medium`, `high`, `xhigh`, `max` | `--thinking` | no |
| `agy` | none | | no |
| `acp` | what the agent offers | the session's `thought_level` option | no |

## Shipped agents

These agents are built into the `tsune` program. To change one, copy it into the factory with
[`tsune setup eject`](factory.md#change-a-built-in-file), such as `tsune setup eject agents/review.md`.

| Agent | What it does |
| --- | --- |
| `implement` | Reads the [router](#how-agents-use-skills), follows the playbook for the kind of work, runs the checks of the repository, reads its own diff and commits. It writes `route.json`: the playbook, why it fit, the principles that changed a decision and the checks it ran. It never pushes, opens a pull request or merges |
| `fix-checks` | Fixes the [repository checks](checks.md#repository-checks) that failed, from their output in `checks.json`, and commits. `scripts/check.sh` runs it at most once, and only when a check failed. The script then runs the checks again |
| `review` | For review pipelines that you add, such as `cross-model-review.yaml`. It reviews the branch in the review mode of the router, without changes, and runs the checks. It writes `review.json`: a verdict of `accepted`, `revision_needed` or `human_decision_needed`, and findings marked unambiguous or not. A repeat review checks what [earlier reviews](pr-steward.md#repeat-reviews) found |
| `revise` | For review pipelines that you add. It fixes the unambiguous findings and marks them addressed, or gives a reason for each one it leaves. `scripts/revise.sh` runs it only when the verdict is `revision_needed`, and then runs `review` again |
| `publish` | Writes the title of the pull request to `pr-title.txt`, in the form the repository asks for. It writes the body to `pr-body.md`: a summary, testing, assumptions and, only when `review.json` exists, the review. Its token only reads. [The publish step](#the-publish-step) says what the script around it does |
| `merge-gate` | Judges the final diff against `.tsune/merge-policy.md` from `origin/HEAD`, or `prompts/merge-policy.md`. It changes no file and has no forge credentials. It writes `merge-gate.json`: `approve` with `low` risk, or `human_review`. `scripts/merge-gate.sh` skips branches with no commits or with reviews that are not accepted |

## How it works

### The system prompt

`tsune agent <name>` gives the agent a system prompt in four parts, in this order:

- Where the agent works: the repository, the branch, the control directory and, when it has one,
  its [home repository](home-repository.md#what-an-agent-is-told-of-the-home).
- `prompts/rules.md`, if there is one.
- The [skills](#how-agents-use-skills) that the agent can read.
- The prompt of the agent file.

The prompt of the job is the work. `tsune agent` runs the harness headless with every
permission, and prints the progress of the agent as it goes. It records the tokens and the cost
that the harness reports. The step fails when the agent exits with a status other than zero.

### Context tokens

`tsune agent` also records the context tokens of the agent. That is an estimate, at four bytes
a token, of what Tsune gives the agent before its task:

- the system prompt
- `skills/core/SKILL.md`
- the `CLAUDE.md` and `AGENTS.md` at the root of the repository, which the rules tell the agent
  to follow, and those of the home repository

A `CLAUDE.md` that links to `AGENTS.md` counts once. Docs that an agent opens by itself do not
count. The job page shows the context tokens of each run. The Spending view of the Dashboard
shows the context that a run starts with beside what runs cost. A factory whose rules and skills
grow shows it there. The number is an estimate, because a harness counts tokens its own way and
adds its own instructions.

### What the web app shows

The web app shows which agent runs each step, with its harness, model, effort and advisor. It
shows them on the New job form, on the job page and on Home for the jobs on the line. Tsune
reads them from the `agent:` of the step, or from `tsune agent <name>` in its command or in a
script from `scripts/` that it runs. After a step runs, the web app shows what actually ran,
which `tsune agent` records.

### Claude Code through ACP

Claude Code can run through the adapter `claude-agent-acp`, over the Agent Client Protocol (ACP).
It does so when the adapter is on the `PATH` of the runner and the agent file sets no
`command:`. Tsune then sets the model, the effort and the advisor. It approves each permission
request once, and reads messages, tool calls, tokens and cost as typed updates. The log and the
recorded usage look the same either way.

### Effort and advisor

- **The model has the last word.** The levels that work depend on the model. Through ACP,
  including the adapter of Claude Code, the step fails when the agent offers no effort for its
  model, or not that level.
- **The environment of a runner can win.** Claude Code ignores the effort that Tsune asks for
  when `CLAUDE_CODE_EFFORT_LEVEL` is set. The log of the step then starts
  `effort high is overridden by CLAUDE_CODE_EFFORT_LEVEL=low in the runner's environment`.
- **Claude Code checks the advisor.** It exits with an error when the model cannot have an
  advisor, or the named model cannot be one. It does not use an advisor that is weaker than the
  model. The [advisor docs](https://code.claude.com/docs/en/advisor) list the pairs.
- **An advisor needs the right provider.** It needs the Anthropic API, Claude Platform on AWS or
  Claude Models on Google Cloud. It does not work on Bedrock, the Agent Platform of Google Cloud
  or Foundry. `DISABLE_TELEMETRY` and `CLAUDE_CODE_DISABLE_ADVISOR_TOOL=1` turn it off. Its
  tokens cost what its own model costs.
- **The adapter must be new enough.** `claude-agent-acp` before 0.97.0 fails a turn that asks its
  advisor. A step whose agent has an advisor fails at once on an older adapter.

### An agent through ACP

- **Its harness is its program.** After Tsune reads the file, the harness of the agent is
  `acp:` and the name of the program, here `acp:opencode`. The job page, `usage.json` and
  Insights show it as `opencode (ACP)`. Its log starts `opencode (ACP) started with <model>`.
- **Runner.** A run goes only to a runner that lists `opencode` under `acp:` and finds the
  program.
- **Model.** `model:` sets the model option of the agent. If the agent offers no choice of model,
  the step fails when the file names one. With no model in the file, the agent runs its own
  default. The step records the model that the agent says it runs.
- **Effort.** `effort:` sets the option of the agent for how hard the model thinks, its
  `thought_level`. It can be any level that the agent offers. If the agent offers none, the step
  fails when the file names one.
- **Permissions.** The agent runs headless. Tsune allows each call that it asks about once, and
  allows it always only when the agent offers nothing else. Tsune never rejects a call. It picks
  no mode, because each agent names its own. An agent that needs a flag to skip its prompts takes
  it in `command:`.
- **Tools.** The agent uses its own tools. Tsune offers it no files and no terminal of its own.
  When a turn fails after the agent asked for them, the error of the step names what it asked
  for.
- **Cost.** The step records the tokens that the agent reports, and the cost when it reports
  one. When it reports no cost, the last line of the log ends `cost unknown`. The step then gets
  a price from [`prices.yaml`](budgets.md#prices) when the file has the model. With no price, the
  job page and Insights show the cost as not reported, never as $0.
- **Stopping.** A step that is cancelled or times out asks the agent to cancel its turn. Tsune
  stops the process five seconds later if it still runs.
- **Overrides.** A pipeline, a step or a job can switch an `acp` agent to another harness, which
  drops its command.

### How agents use skills

Tsune has built-in skills, such as `core`. They are in effect in every factory that does not replace
them. `core` is the router: it sends the agent to a playbook for the kind of work, and to the
principles that apply. A file in `factory/skills/core/` replaces the built-in file with the same path,
and the other files of the skill stay the [built-in ones](factory.md#the-built-in-files-and-the-directory).

The playbooks of the router cover work inside a step: bug fix, feature, refactoring,
performance, investigation, frontend, formal verification and writing a skill. Work that
pipeline steps do, such as a push or a merge, has no playbook. The shipped `implement` agent
reads the router first, follows a playbook and writes `route.json`. `tsune pr open` shows
`route.json` in the pull request. The `review` agent reads the router in review mode.

The `merge-gate` and `publish` agents never read the router. The merge gate reads untrusted
input, and its narrow prompt is part of its safety.

`tsune agent` lists every skill in the system prompt of the agent, after `prompts/rules.md`.
Each entry has the name of the skill, its description and the full path of its `SKILL.md`. The
agent opens a `SKILL.md` when its description fits the task. The list is the same in every
harness, because Codex, Pi and agy load no skills of their own.

The skills come from two places:

- **The factory.** The built-in skills and those in `factory/skills/`, with any [project overlay](#how-an-overlay-applies)
  applied, in the control directory.
- **The home repository.** When the project has a
  [home repository](home-repository.md), the skills in its `skills/`, `.agents/skills/` and
  `.claude/skills/`. A folder that two of them link to is listed once.

A skill of the factory wins over a skill of the home with the same name. The shipped agents
depend on `core` and on the form of its `route.json`. If two skills in the home have one
name, the first one in the order above wins.

A skill holds no rule of Tsune's own. Those rules go in `prompts/rules.md` and in the agent
files. For example, where a skill says to record a choice, the rules say that this means
`assumptions.md`. Where a skill says to report, `implement.md` says that this means
`route.json`.

### How an overlay applies

A run of a job on the project carries the shared files with the overlay applied:

| File in the overlay | What it does |
| --- | --- |
| A prompt with the name of a shared prompt | Tsune adds it after the shared prompt, after a blank line. The overlay holds only the lines of the project, never a copy of `rules.md` |
| A skill folder with the name of a shared skill | It replaces the whole shared folder. Its skill must work on its own. A shared skill that links into the folder it replaces must still find the file |
| Any other prompt or skill | Tsune adds it |

Jobs on any other project carry the shared files alone. A run keeps the overlay it was queued
with, as it keeps the rest of its factory. `tsune reload` therefore changes only the runs that
are queued after it. An [eval](evals.md) runs the overlays of its candidate factory. The case of
a project does not matter, as on a forge.

### The publish step

`scripts/publish.sh` first pushes the branch with `tsune push`. It runs the `publish` agent only
when the branch has commits. It then opens the pull request as ready with `tsune pr open`,
which adds the screenshots and the route from `route.json`.

The `publish` agent reads the form of the title from the contributing guides of the repository,
its title checks and its recent commit subjects. A Conventional Commit is one such form. Its
token only reads, so it never pushes, opens or merges.

### The merge gate run and the merge step

The `merge-gate` agent and the `tsune merge` step run in the merge gate run of the job.
[Merging](merging.md#merge-gate-run) says how that run works and when the step merges.

## Limits

### Broken skills

The factory does not load when a skill is broken:

- a folder without a `SKILL.md`
- front matter without a `description`, or with a `name` that is not the name of the folder
- a relative link to a file that is not in `skills/`

A `README.md` beside the skill folders is not part of the factory. Any other file there stops the
load.

A broken skill in the home repository does not stop the factory. A skill is broken there when
its `SKILL.md` does not read, or names another folder. The step leaves the skill out, names it
with a warning in its output, and goes on. A mistake in one repository then does not stop the
jobs of every project.

### Overlays

- An overlay holds only `prompts/<name>.md` and `skills/<skill>/` files. The factory does not
  load when any other file is in the folder of a project.
- The factory does not load when the folder does not name a repository the way Tsune stores it.
  `projects/github.com/acme/web/` must be `projects/acme/web/`.
- An overlay for a project that Tsune does not work on yet loads. A project that you add in the
  web app later picks it up.

### ACP agents

- Nothing can switch an agent to `acp`, because an override has no command to give.
- An agent that needs a sign-in fails the step until it has a key or a login. See
  [Sign-in for an ACP agent](#sign-in-for-an-acp-agent).
