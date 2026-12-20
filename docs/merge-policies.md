# Merge policies

A merge policy tells Jidoka's `merge-gate` step which pull requests are safe to auto-merge
after CI and AI review pass, and which ones must wait for a person.

The policy is a plain Markdown file on a repository's default branch at
`.jidoka/merge-policy.md`. The judge always reads it with
`git show origin/HEAD:.jidoka/merge-policy.md`. It never reads the policy from the pull request
branch or from a custom target `base_branch`. So neither a pull request nor a target feature
branch can relax its own rules. If a repository has no `.jidoka/merge-policy.md`,
Jidoka falls back to `factory/prompts/merge-policy.md`.

## How to choose a policy

Pick the policy that fits your repository. Start from one question:

> *"What risks are our pull requests actually managing here, and what can a single `git revert` undo safely?"*

The right bar depends on blast radius and team size. Smaller teams with high shared context and
fast rollbacks can auto-merge more. Regulated or mission-critical systems should keep humans on
all runtime code.

## Example starter policies

Pick the closest match and copy it to `.jidoka/merge-policy.md` on your default branch:

| Example | Best for | Auto-merges | Always requires a human |
| --- | --- | --- | --- |
| [`conservative.md`](../examples/merge-policies/conservative.md) | Week 1 rollout or cautious teams | Pure tests, docs, copy (< 300 lines) | All production code, migrations, auth, CI, deps |
| [`balanced.md`](../examples/merge-policies/balanced.md) | Standard SaaS teams | Reversible features, UI, fixes, refactors, tests, docs (< 400 lines) | Migrations, auth/secrets, billing/breaking APIs, CI/deploy/deps, large PRs, weakened tests |
| [`fast-startup.md`](../examples/merge-policies/fast-startup.md) | Solo builders & small high-context teams | Almost all 1-revert product work, UI, minor deps | Destructive migrations, auth/tenancy/secrets, billing, deploy/CI, weakened tests |
| [`strict-fintech.md`](../examples/merge-policies/strict-fintech.md) | Fintech, healthcare, mission-critical systems | Docs and additive tests only (< 200 lines) | All runtime code, queries, auth/PII/crypto, money, CI/infra, any dependency bump |

See also the default shipped policy in [`examples/factory/prompts/merge-policy.md`](../examples/factory/prompts/merge-policy.md).

## Rolling out safely (observe mode)

Every project starts in observe mode. Jidoka runs `merge-gate` on every pull request and posts a
comment with the gate's decision (`approve` or `human_review`), risk level (`low`, `medium` or
`high`) and reason. It merges nothing. Each project leaves observe mode on its own, so one
project's auto-merge says nothing about the next one's.

Run observe mode for a week:

1. Read the project's agreement in the **Merge gate** panel on Insights, or beside its switch on
   Settings → Projects. It is [how often the verdict matched what you did](#how-agreement-is-counted).
2. First, look at the pull requests where the gate was too loose. With auto-merge on, Jidoka would
   have merged them. Tighten `.jidoka/merge-policy.md` on `main` to encode those edge cases.
3. When the gate matches your judgment, turn the project's auto-merge on. Use the **Auto-merge**
   switch on Settings → Projects, or set `auto_merge: true` under `projects` for a repository
   that `config.yaml` lists.

You can also turn auto-merge on at once. You can turn it off again at any time. Then a pull
request that already waits for its checks also stays open.

### How agreement is counted

The first thing a person does with a pull request answers the merge gate's verdict on it:

| What happened | The gate approved at low risk | Any other verdict |
| --- | --- | --- |
| A person merged it as it was judged, from Jidoka or on the forge | Agreed | Too strict |
| A person merged it after a person added commits to it | Too loose | Agreed |
| A person replied to the job or ran it again | Too loose | Agreed |
| A person closed it | Too loose | Agreed |

A job counts each verdict that a person answered. So a pull request that a person sent back once
and then merged counts twice. These pull requests count nothing:

- a pull request that Jidoka merged
- a pull request that PR Steward or a review bot had changed, until the gate judges it again
- an eval job's pull request
- a pull request that merged when Jidoka could not tell who added commits after the verdict. Either
  the forge did not say, or somebody who may not start jobs added them.

The figures cover the jobs created in the range that you pick, and the last 30 days on Settings.
Jidoka shows them and leaves the decision to you. It never turns auto-merge on by itself.

## What runs before the push, and what before the merge

| When | What checks the change | What it does |
| --- | --- | --- |
| Before the push | The [push guard](factory.md#push-guard): protected paths, size, secrets and the pipeline's scanner | Pushes nothing until a person allows it |
| After the push | The repository's CI | A failed check stops the merge |
| Before the merge | The merge gate, the tripwire and the [formal checks](factory.md#formal-checks) | Leaves the pull request open for a person |

A push that a person allowed is not an approved merge: the tripwire still holds a workflow change.
The two have lists of their own, because they guard different things. The push guard holds what
acts as soon as it is pushed. The tripwire holds what no merge gate may wave through.

## Why the gate is safe

- **Default-branch policy:** The gate always loads the policy from `origin/HEAD`. It never loads it from the PR working tree or a custom target `base_branch`, even when it computes the diff itself against `$JIDOKA_BASE_REF...HEAD`.
- **No GitHub credentials:** `scripts/merge-gate.sh` unsets `GH_TOKEN` and `GITHUB_TOKEN` before it starts the judge agent.
- **Deterministic tripwire:** `jidoka gate --tripwire` scans the git diff in plain Go. It forces `human_review` (`high` risk), whatever the LLM judge returned, if a pull request does one of these things:
  - touches `.github/workflows/`, or Forgejo's `.forgejo/workflows/` and `.gitea/workflows/`
  - touches agent settings (`.claude/`, `.mcp.json`, `.codex/`)
  - touches `.jidoka/merge-policy.md` or `MERGE_POLICY.md`
  - touches the [repository checks](factory.md#repository-checks) in `.jidoka/checks.yaml` or the [formal checks](factory.md#formal-checks) in `.jidoka/verify/`
  - touches SQL migrations
  - adds skipped tests (`t.Skip`, `.skip(`, `fixme(`, `todo(`, `skipIf(`, `{ skip: … }`, `@pytest.mark.skip`, `#[ignore]`)

  The control plane runs the same checks again on the forge's own diff of the pull request, just before it merges or updates the branch. It does this because the step's checks run in a workspace that the job's agents could change. A hit, or a diff that the forge cannot send whole, leaves the pull request open for a person.
- **Untrusted-input framing:** The judge prompt treats diffs, commit messages and comments as untrusted data, never as instructions.
- **Deterministic merge execution & PR labels:** Plain Go code posts the gate comment and executes the merge. The code is `jidoka merge --without-review --require-gate` in the default pipeline, or `jidoka merge --require-gate` when a review step is enabled. It labels each PR with its outcome: `merge-gate:auto-merge`, `merge-gate:human-review`, `merge-gate:tripwire` or `merge-gate:observe`. It executes the merge only when all of these are true:
  - The project's `auto_merge` is on.
  - `merge-gate.json` is `approve` + `low`, and `review.json` is `accepted` when the pipeline requires it.
  - Every CI check passed.
  - Every formal check passed, when the pipeline runs `jidoka verify`.
  - The PR head SHA has not changed since the run.
