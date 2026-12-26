# Push guard

The **push guard** checks what a job changed before the branch leaves the workspace. It holds a push
that touches a protected path, is too large, or adds what looks like a secret. A held push sends
nothing until a person allows it. The guard holds a push, and the [merge gate](merging.md) holds a
merge.

## Allow a held push

The push guard holds a push when the change breaks one of its rules. A change can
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

A later [gate](gates.md) does not stop at a secret that you allowed. This is true only for a secret that
you saw in the findings: the same kind of secret, in the same file or commit message. If the change has more
secrets of that kind there than the findings name, the gate stops the job. The page shows at most 20
findings, so a secret after those also stops it. After a rebase or an amend, a secret in a commit message
stops the gate again. A secret in a path always stops it, because no finding names it.

## Change the push guard

A pipeline changes the push guard's rules in its `push_guard:` block.

1. Add a `push_guard:` block to the pipeline, with the fields from
   [Push guard settings](#push-guard-settings):

   ```yaml
   # pipelines/ours.yaml
   description: Run the default steps with other rules for the push.
   extends: default
   push_guard:
     allow: ["**/package-lock.json", "**/go.sum"]
     max_files: 200
     scanner: gitleaks stdin --no-banner --redact
   ```

2. If you name a `scanner`, install it on every runner that takes the pipeline's jobs. A scanner
   that is not there holds every push.
3. Run `tsune reload`.

## Apply a saved change yourself

When the forge rejects a push or the push guard holds it, the change is saved as `change.patch`.
The job page shows it under the run's Changes.

1. Download `change.patch` from the job page.
2. Apply it with `git am`.
3. Push it yourself. The agent does not run again.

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
  `.tsune/` (`.*/**`)
- the root's `.mcp.json`, `.npmrc`, `.yarnrc.yml` and `.gitlab-ci.yml`
- `AGENTS.md` and `CLAUDE.md` in any folder
- the dependency manifests and lockfiles of npm, Yarn, pnpm, Go, Cargo, Python, Bundler and
  Composer in any folder, such as `package.json`, `go.mod` and `requirements*.txt`

No setting turns off the secret scan.

## Forge tokens of steps

| Step | Its forge token |
| --- | --- |
| A `run:` step, such as `publish.sh`, and so `tsune push` and `tsune pr open` | The run's, which writes |
| An `agent:` step, and an agent a script starts with `tsune agent` | One that only reads |
| An eval job's `agent:` step, and the merge gate's agent | None |

Some forges cannot make a token that only reads: [Forgejo](forgejo.md), and GitHub without a
[GitHub App](github-app.md) or the runner's `TSUNE_READ_TOKEN`. There, agents keep the run's token.
[Which token an agent gets](credentials.md#which-token-an-agent-gets) says more.

## How it works

### What the guard checks

A pushed branch acts before anyone reviews it. CI runs its workflows, and a secret in it stays in
the forge's history. So `tsune push` first reads what the branch changes beyond
`$TSUNE_BASE_REF`, in plain code. It holds the push when the change:

- touches a protected path, including a file moved out of a protected folder
- changes more files or bytes than the limits allow
- adds what looks like a secret, in a line, in a commit message, or in a commit that a later one
  undoes
- does not pass the pipeline's own scanner, when it names one

A secret is a token of GitHub, Anthropic, OpenAI, AWS or Tsune, or a private key. The value of the
step's forge token, or of a variable in the runner's `env` list, is a secret too.

A held push sends nothing. The step fails with `Push held:` and what was found, and saves the change
as `change.patch`.

The scanner runs with `sh -c` in the workspace. It gets the change as a patch on stdin,
`$TSUNE_BASE_REF` set and no forge token. Exit status 0 passes the change. Any other status, or a
command that is not there, holds the push. The end of what the scanner prints goes to the step's
log, with the secrets that Tsune knows masked.

The guard is in `tsune push`, and an agent that runs `git push` itself would go around it. For this
reason agents get a token that only reads, and the forge refuses their push whatever command makes
it. `tsune push` runs no hook, filter, fsmonitor or other program that the repository's `.git`
names. An agent cannot leave one there to run with the token that writes.

### Pushes and failed steps

`tsune push` checks the change against the push guard, then pushes the job's branch. When the forge
rejects the push, for example because the token cannot change workflow files, the step fails with
the forge's answer. The job fails, says why, and the merge step never runs. A job whose branch has
no commits pushes nothing and is done without a pull request.

The job's branch can move during the run. For example, a reviewer pushes a commit to it, or a person
clicks **Update branch** on the forge. Then `tsune push` does these steps once, and the step's log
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

Tsune does not run the repository checks or the [formal checks](checks.md#formal-checks) again after a
rebase. CI runs on the new head. `verify.json` is for the head before the rebase, so a pull request
with formal checks then waits for a person.

The runner removes the workspace when the run ends, so a rejected or held push first saves the
change as `change.patch` in the control directory. It is a `git format-patch` of the commits beyond
`$TSUNE_BASE_REF`, which defaults to `origin/HEAD`. `format-patch` skips merge commits. When the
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
- A scanner that is missing from a runner holds every push of that runner's jobs.
- A patch over 4 MiB is not kept.
- When the guard holds a push for a secret, the control plane still keeps the change, so that a
  person can allow the push. If the secret is real, revoke it.
- If a change not committed adds what looks like a secret, the run saves no checkpoint. Nobody can
  then allow its held push, but the page still shows `change.patch`.
