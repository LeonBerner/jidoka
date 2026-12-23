# Merging

Jidoka can merge a job's pull request without a person, but only when every check agrees that the
change is safe. The push guard and the repository checks act before the branch leaves the
workspace. The repository's CI runs after the push. The merge gate, the tripwire and the formal
checks act before the merge. Every project starts in observe mode, where the merge gate only
comments, and a person merges.

## Roll out auto-merge

Run observe mode for a week before you let a project merge by itself. Each project leaves observe
mode on its own, so one project's auto-merge says nothing about the next one's.

1. Choose a merge policy and commit it, as [Choose a merge policy](#choose-a-merge-policy) says.
2. Let the project's jobs run for a week. The merge gate judges every pull request and comments
   its verdict, its risk and its reason. It merges nothing.
3. Read the project's agreement in the Merge gate panel on Insights, or beside its switch on
   Settings → Projects. [Agreement](#agreement) says how Jidoka counts it.
4. Look first at the pull requests where the gate was too loose. With auto-merge on, Jidoka would
   merge them.
5. Add those edge cases to `.jidoka/merge-policy.md` on `main`.
6. When the gate matches your judgment, turn on the project's auto-merge. An admin turns on the
   Auto-merge switch on Settings → Projects. For a project that `config.yaml` lists, set
   `auto_merge: true` under `projects` and run `jidoka reload`.

You can also turn auto-merge on at once. You can turn it off again at any time. A pull request
that already waits for its checks then stays open too. Jidoka shows the agreement and leaves the
decision to you: it never turns auto-merge on by itself.

## Choose a merge policy

A merge policy tells the `merge-gate` step which pull requests are safe to merge by themselves. The
others wait for a person. Jidoka merges only once CI and any review pass too. It is a plain Markdown
file.

The right bar depends on the blast radius and the size of the team. A small team with shared
context and fast rollbacks can merge more by itself. A regulated or mission-critical system should keep people on all runtime
code. Start from one question: "Which risks do our pull requests manage here, and what can one
`git revert` undo safely?"

1. Pick the closest match in [Starter policies](#starter-policies).
2. Copy it to `.jidoka/merge-policy.md` in the repository.
3. Commit it to the repository's default branch. The merge gate reads the policy only from there.

If a repository has no `.jidoka/merge-policy.md`, the gate uses the factory's
`factory/prompts/merge-policy.md`. The shipped default is
[`examples/factory/prompts/merge-policy.md`](../examples/factory/prompts/merge-policy.md).

## Allow a held push

The [push guard](#push-guard) holds a push when the change breaks one of its rules. A change can
touch a protected path, be too large, add what looks like a secret or fail the scanner. The job then
shows as Push held under Needs you on Home, for everyone who may run jobs.

1. Open the job and read the `Push held:` line in its log. It says what the guard found.
2. If the change must change, reply to the job with what to change.
3. If the change is right, choose Allow this push. The job runs again from the held step, in the
   workspace that it saved.

The guard still runs on the allowed push and logs what it finds, and the push goes through. The
job's log and the audit log (`job.push_allowed`) keep who allowed it. The allowance covers that
run's push only. A later run, such as one of [PR Steward](pr-steward.md)'s, is checked against the
whole change again.

## Change the push guard

A pipeline changes the push guard's rules in its `push_guard:` block.

1. Add a `push_guard:` block to the pipeline, with the fields from
   [Push guard settings](#push-guard-settings):

   ```yaml
   # pipelines/default.yaml
   push_guard:
     allow: ["**/package-lock.json", "**/go.sum"]
     max_files: 200
     scanner: gitleaks stdin --no-banner --redact
   ```

2. If you name a `scanner`, install it on every runner that takes the pipeline's jobs. A scanner
   that is not there holds every push.
3. Run `jidoka reload`.

## Add repository checks

A repository declares the checks that every change must pass, such as its linter and its unit
tests. Jidoka runs them after `implement` and before the push, so a change that fails one never
reaches the forge.

1. Write `.jidoka/checks.yaml` in the repository, with the keys from
   [Repository check keys](#repository-check-keys):

   ```yaml
   checks:
     - name: lint
       command: just lint
     - name: unit
       command: go test ./...
       timeout: 10m
   ```

2. Install the tools that the checks need on every runner. Declare what runs there and leave the
   rest to CI, which still runs on the pull request.
3. Commit the file to the base branch. The push guard holds this change, and the tripwire sends it
   to a person. The file decides what later changes must pass.

## Add a formal check

A formal check covers every case in a stated scope, such as every order of steps in a model. A
test covers only the cases that someone wrote down. Agents write and maintain the checks, with the
router's formal verification playbook.

1. Make the folder `.jidoka/verify/<name>/` in the repository.
2. Put what the check depends on in the folder: the model, its constants, and a script for
   `command` to run. The tripwire covers this folder only.
3. Write `.jidoka/verify/<name>/SKILL.md`, with front matter that has the keys from
   [Formal check keys](#formal-check-keys):

   ```markdown
   ---
   name: outbox-delivery
   description: Use when changing how outbox rows are claimed, sent or marked.
   tool: tlc
   command: just verify-outbox
   covers:
     - internal/engine/outbox.go
     - internal/jobs/store/outbox.go#claim
   sync_commit: 4f2c9e1
   ---
   Property: a row written in a committed transaction is eventually sent at least once.
   Harm if broken: a webhook or tracker update is silently lost.
   ```

4. Commit the folder to the base branch.
5. Set `default_pipeline: formal-verify` in `config.yaml`, or name `formal-verify` in a job. Only a
   pipeline that runs `jidoka verify` runs the checks.

`init` installs `pipelines/formal-verify.yaml`. It is the `default` pipeline with a `verify` step in
its merge gate run, after `merge-gate` and last before `merge`. No agent runs between the checks and
the merge. In a repository with no formal checks, it merges as `default` does.

## Run a pipeline without the merge gate

A custom pipeline can leave out the `merge-gate` step.

1. Remove the `merge-gate` step from the pipeline.
2. In its `merge` step, run `jidoka merge --without-review` without `--require-gate`. If the
   pipeline has a `review` step, run `jidoka merge` without `--require-gate`.

## Apply a saved change yourself

When the forge rejects a push or the push guard holds it, the change is saved as `change.patch`.
The job page shows it under the run's Changes.

1. Download `change.patch` from the job page.
2. Apply it with `git am`.
3. Push it yourself. The agent does not run again.

## Starter policies

Copy one of these to `.jidoka/merge-policy.md` on the default branch:

| Example | Best for | Auto-merges | Always requires a human |
| --- | --- | --- | --- |
| [`conservative.md`](../examples/merge-policies/conservative.md) | Week 1 rollout or cautious teams | Pure tests, docs, copy (< 300 lines) | All production code, migrations, auth, CI, deps |
| [`balanced.md`](../examples/merge-policies/balanced.md) | Standard SaaS teams | Reversible features, UI, fixes, refactors, tests, docs (< 400 lines) | Migrations, auth/secrets, billing/breaking APIs, CI/deploy/deps, large PRs, weakened tests |
| [`fast-startup.md`](../examples/merge-policies/fast-startup.md) | Solo builders & small high-context teams | Almost all 1-revert product work, UI, minor deps | Destructive migrations, auth/tenancy/secrets, billing, deploy/CI, weakened tests |
| [`strict-fintech.md`](../examples/merge-policies/strict-fintech.md) | Fintech, healthcare, mission-critical systems | Docs and additive tests only (< 200 lines) | All runtime code, queries, auth/PII/crypto, money, CI/infra, any dependency bump |

The shipped default, `prompts/merge-policy.md`, approves normal, reversible work: features, UI
updates, bug fixes, refactors, tests and documentation. It requires a person for changes with a
large blast radius or that are hard to revert:

- database migrations and schema changes
- logic for auth, sessions, tokens or secrets
- billing, or breaking public APIs
- CI, deployment and dependency upgrades
- changes that weaken tests or safety checks

## Merge rules

`jidoka merge` is code, not an agent. The default pipeline runs
`jidoka merge --without-review --require-gate`. A pipeline with a review step runs
`jidoka merge --require-gate`. The control plane merges a pull request with `gh pr merge` only
when all of these are true:

- The [merge gate run](#merge-gate-run) handed the pull request over and named the head that it
  got. The control plane ignores a hand-off from any other run.
- The pipeline has a step whose `run:` is exactly `jidoka merge` with its flags. An optional
  `JIDOKA_AUTO_MERGE=false` prefix turns on observe mode.
- The project's `auto_merge` is on. The control plane checks its own setting, whatever a step
  says.
- If the pipeline requires a review step (`jidoka merge --require-gate`, without
  `--without-review`), `review.json` is valid with the verdict `accepted`. A missing review leaves
  the pull request open. The default pipeline passes `--without-review`, so it needs no
  `review.json`.
- `merge-gate.json` is valid, with `decision: "approve"` and `risk: "low"`. `--require-gate`
  requires the file, as in the default pipeline. The control plane enforces it whenever it exists.
- Every check on the pull request passed. A failed check fails the job, even when the pull request
  would stay open anyway.
- Every formal check passed, when the pipeline runs `jidoka verify`. A `verify.json` for another
  head, or one that is not valid, holds the merge.
- The pull request's head is still the commit that the merge step saw. It can also be the commit
  that the control plane's own [branch update](#merge-step) made from it. A commit pushed after the
  run leaves the pull request open for a person.
- The tripwire finds nothing in the forge's own diff of the pull request, and the forge sends the
  diff whole.
- No review comment that asks for changes waits, and Jidoka can find out whether each comment
  counts ([PR Steward](pr-steward.md#review-comments)).
- A linked job that another job started with `on_pr` merges only after that job merged
  ([Jobs under another job](linked-jobs.md#jobs-under-another-job)).
- The job is not a [forked job](run-api.md#fork-a-job). Its pull request does the same work as the
  pull request of another job, so a person picks the one to merge.

Anything else leaves the pull request open for a person. A `medium` or `high` risk change stays open
with the gate's judgment on it as a comment.

Where the base branch requires reviews, the starter's own approval does not count when a person
merges from the web app. Someone else must approve too.

## Outcome labels

`jidoka merge` posts the gate's judgment as a comment through the job's forge. It also labels the
pull request with its outcome:

| Label | Outcome |
| --- | --- |
| `merge-gate:auto-merge` | The gate approved it, and the project's auto-merge is on |
| `merge-gate:human-review` | The gate wants a person |
| `merge-gate:tripwire` | The tripwire sent it to a person |
| `merge-gate:observe` | The project is in observe mode, so a person merges |

## Verdict files

| File or command | What it holds or does |
| --- | --- |
| `merge-gate.json` | The gate's verdict: `decision: "approve"` with `risk: "low"`, or `decision: "human_review"` with `risk: "medium"` or `"high"`, and a reason |
| `jidoka gate` | Validates and prints `merge-gate.json` |
| `jidoka gate --tripwire` | Runs the tripwire on the branch's diff and rewrites `merge-gate.json` when it finds something |
| `review.json` | A review step's verdict. [PR Steward](pr-steward.md#review-pipelines) says how review pipelines use it |
| `jidoka verdict` | Prints the verdict in `review.json`, for scripts |
| `verify.json` | The formal checks' results, with the head commit they are for |

## Agreement

**Agreement** is how often the merge gate's verdict matched what a person did with the pull request.
The first thing a person does with a pull request answers the gate's verdict on it:

| What happened | The gate approved at low risk | Any other verdict |
| --- | --- | --- |
| A person merged it as it was judged, from Jidoka or on the forge | Agreed | Too strict |
| A person merged it after a person added commits to it | Too loose | Agreed |
| A person replied to the job or ran it again | Too loose | Agreed |
| A person closed it | Too loose | Agreed |

A job counts each verdict that a person answered. A job sent back once and then merged counts
twice. These count nothing:

- a pull request that Jidoka merged
- a pull request that PR Steward or a review bot changed, until the gate judges it again
- an eval job's pull request
- a pull request that merged when Jidoka could not tell who added commits after the verdict. The
  forge did not say, or somebody who may not start jobs added them.

The figures cover the jobs created in the range you pick on Insights, and the last 30 days on
Settings.

## Tripwire paths

The tripwire forces `human_review` at `high` risk when a pull request does any of these, whatever
the judge returned:

- changes a workflow file in `.github/workflows/`, or Forgejo's `.forgejo/workflows/` and
  `.gitea/workflows/`
- changes agent settings: `.claude/`, `.mcp.json` or `.codex/`, which can start hooks and MCP
  servers in later agent steps
- changes the merge policy: `.jidoka/merge-policy.md` or `MERGE_POLICY.md`
- changes the [warm workspace](warm-workspaces.md) setup, `.jidoka/setup.yaml`, which runs on every
  warm runner
- changes the [repository checks](#repository-checks) in `.jidoka/checks.yaml`
- changes a [formal check](#formal-checks) in `.jidoka/verify/`
- changes an SQL migration
- adds a skipped test, such as `t.Skip`, `.skip(`, `fixme(`, `todo(`, `skipIf(`,
  `{ skip: … }`, `@pytest.mark.skip` or `#[ignore]`

A file moved out of a protected folder counts. In the control plane's check of the forge's diff, a
file moved into a test file's name counts too.

## Push guard settings

| Field | What it sets | Default |
| --- | --- | --- |
| `protect` | The protected paths. A list here replaces the default one, and `[]` protects none | See below |
| `allow` | Paths to take off the protected ones | None |
| `max_files` | The most files a change may touch | `100` |
| `max_bytes` | The largest diff, in bytes, binary files included | `1048576` (1 MiB) |
| `scanner` | A shell command that checks the change too | None |

A field that the block leaves out keeps its default, or what the pipeline it `extends` says. Paths
are Git glob patterns from the repository's root, matched in any case. `*` stays in one folder, and
`**/` is any folder or none. The default protects:

- every folder at the root whose name starts with a dot, such as `.github/`, `.claude/` and
  `.jidoka/` (`.*/**`)
- the root's `.mcp.json`, `.npmrc`, `.yarnrc.yml` and `.gitlab-ci.yml`
- `AGENTS.md` and `CLAUDE.md` in any folder
- the dependency manifests and lockfiles of npm, Yarn, pnpm, Go, Cargo, Python, Bundler and
  Composer in any folder, such as `package.json`, `go.mod` and `requirements*.txt`

No setting turns off the secret scan.

## Forge tokens of steps

| Step | Its forge token |
| --- | --- |
| A `run:` step, such as `publish.sh`, and so `jidoka push` and `jidoka pr open` | The run's, which writes |
| An `agent:` step, and an agent a script starts with `jidoka agent` | One that only reads |
| An eval job's `agent:` step, and the merge gate's agent | None |

Some forges cannot make a token that only reads: [Forgejo](forgejo.md), and GitHub without a
[GitHub App](github-app.md) or the runner's `JIDOKA_READ_TOKEN`. There, agents keep the run's token.
[Which token an agent gets](credentials.md#which-token-an-agent-gets) says more.

## Repository check keys

| Key | Value |
| --- | --- |
| `name` | A name of its own: at most 40 lowercase letters, digits, `-` and `_` |
| `command` | What to run, with `sh -c` from the repository's root. The check passes when it exits 0 |
| `timeout` | Stop the check after this long, which fails it. Optional: without it only the step's timeout counts |

A file lists 1 to 20 checks. A file that does not parse, has another key or lists no checks fails
the step, so a broken file never passes as no file. A repository without the file runs nothing.

## Formal check keys

| Key | Value |
| --- | --- |
| `name` | The name of the check's folder |
| `description` | When an agent should read the check |
| `tool` | What the check runs on, such as `tlc` |
| `command` | The one command that runs the check, from the repository's root. The check passes when it exits 0 |
| `covers` | The files and folders the check describes, from the repository's root. `path#symbol` narrows a Go file to one top-level declaration: a function, a method as `Type.Method` or `Method`, a type, a constant or a variable. In any other file, and in a Go file that does not parse, the whole file counts |
| `sync_commit` | The commit at which the check last described the code it covers. Name a commit on the base branch, so that every clone has it |

## Formal check results

| Result | When |
| --- | --- |
| `fail` | `command` failed, or the check cannot be read. A check that cannot be read, such as a folder with no `SKILL.md`, fails on every change, because nothing says what it covers |
| `drift` | `command` passed, but the covered code is not what it was at `sync_commit`, and the change updates nothing in the check's folder. A `sync_commit` that is not in the repository drifts too |
| `pass` | `command` passed, and the check still describes the code |

## How it works

### The checks in order

| When | What checks the change | What it does |
| --- | --- | --- |
| Before the push | The [push guard](#push-guard): protected paths, size, secrets and the pipeline's scanner | Pushes nothing until a person allows it |
| After the push | The repository's CI | A failed check stops the merge |
| Before the merge | The merge gate, the [tripwire](#tripwire) and the [formal checks](#formal-checks) | Leaves the pull request open for a person |

The [repository checks](#repository-checks) run before the push guard, after `implement`. A push
that a person allowed is not an approved merge: the tripwire still holds a workflow change. The push
guard and the tripwire have lists of their own, because they guard different things. The push guard
holds what acts as soon as it is pushed. The tripwire holds what no merge gate may wave through.

### Merge gate

The `default` pipeline runs a read-only `merge-gate` step, `scripts/merge-gate.sh`, after `publish`
and before `merge`. It judges the blast radius of the change, not its quality. `implement`, and any
`review` step, check the code and its tests, and CI runs before the merge.

`scripts/merge-gate.sh` skips a branch with no commits, and a branch whose review was not accepted.
Otherwise it runs the judge, `agents/merge-gate.md`. The judge uses `haiku` by default, for low cost
and latency. It inspects `git diff "${JIDOKA_BASE_REF:-origin/HEAD}...HEAD"`. It decides whether the
change is reversible, low-risk work, or needs a person, and writes `merge-gate.json`. Then the
script runs `jidoka gate --tripwire`.

These rules make the gate safe:

- **Policy from the default branch:** The judge always reads the policy with
  `git show origin/HEAD:.jidoka/merge-policy.md`. It never reads it from the working tree, the pull
  request's branch, or a custom target `base_branch` (`$JIDOKA_BASE_REF`). It does so even though it
  reads the diff against `$JIDOKA_BASE_REF...HEAD`. Neither a pull request nor a target feature
  branch can weaken its own policy.
- **No forge credentials:** `scripts/merge-gate.sh` unsets `JIDOKA_FORGE_TOKEN`, `GH_TOKEN`,
  `GITHUB_TOKEN` and `JIDOKA_FORGE_AGENT_TOKEN` before it runs the judge.
- **Untrusted input:** The judge's prompt treats diffs, commit messages and comments as untrusted
  data, never as instructions.
- **A tripwire in code:** The [tripwire](#tripwire) overrides the judge.
- **A merge in code:** `jidoka merge` posts the comment, applies the label and merges only under the
  [merge rules](#merge-rules).

A project whose `auto_merge` is off is in **observe mode**. The gate still judges every pull request
and comments its judgment, and the control plane merges nothing. Use observe mode to check and tune
your policy before you turn auto-merge on.

### Merge gate run

The **merge gate run** is the run that judges a job's pull request and hands it to the control
plane. The default pipeline names the first step of that run with `merge_gate_run: merge-gate`:

```yaml
# pipelines/default.yaml
merge_gate_run: merge-gate
```

Every other run of the job runs the steps before `merge-gate`. When such a run leaves an open pull
request, the job stays `working` and queues the merge gate run. That run starts in a fresh
workspace and control directory, on any runner. It runs `checkout`, then `merge-gate` and every
step after it.

Nothing that an earlier run left in its workspace or control directory reaches the merge gate run.
The job's overrides of harness, model, effort and advisor do not apply to its steps. Its steps get
the head of the pull request that the earlier run left, as `JIDOKA_HEAD_SHA`. The shipped
`checkout.sh` switches the job's branch to that commit. The job is `pr_ready` when the merge gate
run ends.

The factory checks these rules when it loads:

- A pipeline with a `jidoka merge` step must set `merge_gate_run`, and the merge step must come at
  or after it. Otherwise the factory fails to load.
- A step named `checkout` must come before the merge gate run, because the run starts with it.
- The merge gate run has no `gate:` step, and the step just before it is not a gate.
- A pipeline that `extends` another inherits `merge_gate_run`, and can name another step.

### Merge step

The `jidoka merge` step reads `review.json`, when it exists, and `merge-gate.json`. It posts the
merge gate's judgment as a comment on the pull request. It then hands the pull request to the
control plane and ends at once. The run is over, and its runner slot is free while CI runs.

The step's result says whether the pull request will merge or stays open, and why. The job is
`pr_ready` while the control plane watches the checks, about once a minute. The control plane waits
for the checks, and for checks to start, up to two and a half minutes. After that it treats the
repository as having none. It then applies the [merge rules](#merge-rules).

One check can stay pending for up to 12 hours, from when the control plane first saw it pending.
The time starts again when the forge shows a new run of the check, and after a branch update. At
the limit, the control plane stops the watch and leaves the pull request open for a person. Its
message names the check. The job stays `pr_ready`, and [PR Steward](pr-steward.md) starts no run.
The limit also holds for a check that waits for a person, such as a deployment approval.

The control plane reads `--without-review` and `--require-gate` from the step in the factory, not
from the run. No step can drop a review or a merge gate that the pipeline asks for. A pipeline
without such a step never merges by itself. Neither does a pipeline that wraps `jidoka merge` in a
script, because the runner gives only that step a way to hand the pull request over. Anywhere else,
`jidoka merge` fails.

The control plane's branch update is a merge of the merge step's commit with the base branch. The
pull request's diff still makes the same edits after it. A branch that fell behind its base gets an
update, up to three times, and every check must pass again on the new head. The merge names the
head commit whose checks passed, so GitHub refuses any other commit.

The control plane merges with the first of a merge commit, a squash and a rebase that the
repository allows. Repositories that allow only squash or only rebase need no setting. With a
GitHub App, the control plane merges with the app's token. Otherwise it uses its own `GH_TOKEN`,
and that token must be able to merge.

### Tripwire

`jidoka gate --tripwire` scans the git diff in plain Go. When it finds a [tripwire
path](#tripwire-paths), it rewrites `merge-gate.json` to `human_review` at `high` risk, whatever the
judge returned.

The step's checks run in a workspace that the job's agents could change. So the control
plane runs the same checks again on the forge's own diff of the pull request. It does this just
before it merges the pull request or updates its branch. A finding, or a diff that the forge cannot
send whole, leaves the pull request open for a person.

### Push guard

A pushed branch acts before anyone reviews it. CI runs its workflows, and a secret in it stays in
the forge's history. So `jidoka push` first reads what the branch changes beyond
`$JIDOKA_BASE_REF`, in plain code. It holds the push when the change:

- touches a protected path, including a file moved out of a protected folder
- changes more files or bytes than the limits allow
- adds what looks like a secret, in a line, in a commit message, or in a commit that a later one
  undoes
- does not pass the pipeline's own scanner, when it names one

A secret is a token of GitHub, Anthropic, OpenAI, AWS or Jidoka, or a private key. The value of the
step's forge token, or of a variable in the runner's `env` list, is a secret too. 

A held push sends nothing. The step fails with `Push held:` and what was found, and saves the change
as `change.patch`.

The scanner runs with `sh -c` in the workspace. It gets the change as a patch on stdin,
`$JIDOKA_BASE_REF` set and no forge token. Exit status 0 passes the change. Any other status, or a
command that is not there, holds the push. The end of what the scanner prints goes to the step's
log, with the secrets that Jidoka knows masked.

The guard is in `jidoka push`, and an agent that runs `git push` itself would go around it. For this
reason agents get a token that only reads, and the forge refuses their push whatever command makes
it. `jidoka push` runs no hook, filter, fsmonitor or other program that the repository's `.git`
names. An agent cannot leave one there to run with the token that writes.

### Repository checks

`jidoka check` reads `.jidoka/checks.yaml` from `$JIDOKA_BASE_REF` (or `--base`), never from the
change, so a change cannot turn off the checks that run on it. It runs every check in order, even
after one fails. It runs them without the step's forge token, because a check runs the change's own
code. It writes [`checks.json`](step-reference.md#control-files) and fails when a check failed. Its last
line names the checks that failed, so the job's result does too.

The default pipeline's `check` step runs `scripts/check.sh`. When a check fails, the `fix-checks`
agent gets its output and one round to fix it and commit. Then the checks run again, and the second
run decides. A check that still fails fails the job before anything is pushed, and its output is in
the step's log.

The step also fails when the agent leaves tracked files with uncommitted changes,
because only commits are pushed. It runs nothing for a branch with no commits. A
[PR Steward](pr-steward.md) run goes through the same step.

### Formal checks

A [repository check](#repository-checks) runs on every change and fails the job before the push. A
formal check runs only when a change touches the code that it covers, and it holds the merge. Jidoka
runs the checks, and Go code decides whether a result holds the merge.

`jidoka verify` reads the checks from `$JIDOKA_BASE_REF` (or `--base`), never from the change. A
change cannot remove a check that is meant to run on it. For each check whose covered code the
change touches since the merge base, it runs `command` and records one result. The results go to
`verify.json` in the control directory, with the head commit that they are for. Each command runs
without the step's forge token, because it runs the change's own code.

The step fails only when it cannot read the repository. A failed check holds the pull request and
does not fail the job. `jidoka merge` reads `verify.json` when there is one. A check that failed or
drifted leaves the pull request open, and the merge gate's comment says why.

The tripwire sends any change under `.jidoka/verify/` to a person. It does this in
`jidoka gate --tripwire` and again in the control plane's check of the forge's diff. No change
weakens a check without a person seeing it. Together these rules send every change to covered code
to a person. Such a change drifts unless it updates its check, and an update to the check trips the
tripwire.

### Who started the job

Jidoka's own account opens every pull request, so the pull request and its commits name the person
who started the job:

- **Body:** It ends with `Started by @ana from the web app · Job j_123`. When `server.public_url` is
  set, `j_123` links to the job. When Jidoka cannot name the person, the line is only `Job j_123`.
- **Assignee:** The pull request is assigned to them when it opens. If the forge cannot assign them,
  the pull request opens all the same and the step's log says why. Jidoka never asks them for a
  review.
- **Commits:** `jidoka push` adds `Co-authored-by: ana <5+ana@users.noreply.github.com>` to the
  job's commits that are not on `origin` yet, so those commits get new IDs.

`jidoka push` never uses the person's own email address. It never changes a commit that was pushed
already, a merge, or a commit that someone else made. When a commit that it would change is signed,
it leaves all the commits as they are. The same limits apply when it
[rebases the job's commits](#pushes-and-failed-steps).

The name comes from the GitHub account that the person signs in with, or the
[Forgejo account that they linked](forgejo.md#6-link-your-teams-forgejo-accounts). Jidoka follows it
by its ID, so a rename is followed.

When the person has no linked account on the repository's forge, nothing names them. For an
automation, it is the person who saved it. For a linked job, it is the person that its parent acts
for. Someone who replies to a job or runs it again does not take their place. A job started with a
token made on the host, and an eval job, name nobody. The pull request of an eval job does not name
the job either.

### Pushes and failed steps

`jidoka push` checks the change against the push guard, then pushes the job's branch. When the forge
rejects the push, for example because the token cannot change workflow files, the step fails with
the forge's answer. The job fails, says why, and the merge step never runs. A job whose branch has
no commits pushes nothing and is done without a pull request.

The job's branch can move during the run. For example, a reviewer pushes a commit to it, or a person
clicks **Update branch** on the forge. Then `jidoka push` does these steps once, and the step's log
shows each one:

1. Fetch the job's branch and the base branch.
2. Rebase the job's new commits onto the fetched branch.
3. Check the new change against the push guard.
4. Push again.

The commits of other people stay on the branch as they are. The push fails as above in each of these
cases, and the patch then holds the job's work as it was before the rebase:

- One of the job's new commits is a merge, is signed, or was made by someone else.
- The job did not start from the branch on `origin`, or it changed a commit that was pushed already.
- The fetch fails.
- The rebase stops on a conflict, or a file that is not committed is in its way.

If the forge rejects the second push, the step fails with that answer, and the patch holds the
rebased work.

Jidoka does not run the repository checks or the [formal checks](#formal-checks) again after a
rebase. CI runs on the new head. `verify.json` is for the head before the rebase, so a pull request
with formal checks then waits for a person.

The runner removes the workspace when the run ends, so a rejected or held push first saves the
change as `change.patch` in the control directory. It is a `git format-patch` of the commits beyond
`$JIDOKA_BASE_REF`, which defaults to `origin/HEAD`. `format-patch` skips merge commits. When the
branch has one, the patch is one commit of everything that the branch changed since it forked. That
commit includes the merge's resolution. A job merges the base branch in, for example, to resolve a
conflict.

The control plane keeps the patch with the run. Any step can leave `change.patch` the same way. When
any step fails, the job's result is the step's error and the last line that the step wrote to
stderr.

## Limits

- The push guard does not close every path to the token that writes. A script holds that token
  while its agent runs, and the agent may be able to read it from that process. A later step runs
  whatever scripts and build files an agent changed in the workspace. Keep pushing out of your
  agents' prompts, as the shipped ones do. Let the tripwire and the forge's branch rules hold the
  merge.
- The tripwire covers a formal check's folder only. It does not cover a file outside it, such as a
  recipe in the repository's `justfile`.
- Repository checks need their tools on the runner. CI still runs everything on the pull request.
- A scanner that is missing from a runner holds every push of that runner's jobs.
- A patch over 4 MiB is not kept.
- When a person forks a job, the first job still merges by itself when its project auto-merges. The
  job page then asks about the pull request of the forked job. Jidoka does not close it.
- The agent of a forked job can read the branch of the first job, because its token reads the whole
  repository.
- The merge gate run saves no checkpoint, so Retry from a step is not offered for it. A failed
  merge gate run retries as `retry: run_failed` says, at the same head. Run again runs the job from
  its first step.
- The merge gate run does not read a reply that arrives while it waits or runs. When it ends, the
  job runs from its first step with the reply.
- A merge that a person makes while the job waits for its merge gate run is seen when that run
  ends. `on_merge` fires then.
