# Gates

A **gate** is a step that pauses a job until a person answers it. The person approves the gate, sends
the job back or denies the gate. Use one so that a person can read a spec or a smoke test before the
job goes on. The job holds no runner slot while it waits.

## Pause a job for approval

1. Add a step with `gate:` and the question for the person.

   ```yaml
   - name: approve-production
     gate: Promote to production?
   ```

2. If the gate needs a timeout or details, use the full form.
   `details` names a file in `$TSUNE_DIR` that an earlier step writes, such as a test report.

   ```yaml
   - name: approve-production
     gate:
       message: Promote to production?
       timeout: 24h
       details: smoke-test.md
   ```

3. If an automation starts jobs of this pipeline, set a `timeout`.
   An automated job that reaches a gate with no `timeout` fails at once. Then a scheduled job
   cannot block its schedule.

[Gate fields](#gate-fields) has the rules.

## Answer a gate

A waiting job shows under **Needs a person** on Jobs, as **Needs approval**.

1. Open the job page, and read the **Gate** panel.
   It shows the `message`, the `details` file, the change so far, and when the gate times out.
   [What a gate shows](#what-a-gate-shows) says how to read the change.
2. If the change needs more work, pick a line number and write a comment on that line.
   You can comment on as many lines as you want.
3. Press **Approve**, **Send back** or **Deny**, and add a reason if you want.

| Answer | What the job does |
| --- | --- |
| **Approve** | Queues a run that starts at the step after the gate |
| **Send back** | Queues a run that starts at an earlier step, on the change that you read. The agent gets your reason and your comments, and the job then reaches the gate again |
| **Deny** | Ends as cancelled |

An approval or a denial in the web app counts only for the gate that the page shows. If the job ran again
and waits at another gate, Tsune refuses the answer and says so. The page then shows the new gate, and
your reason stays in its field. Read the new gate, change the reason if you want, then answer it.

When a gate takes the place of another one on the page, the buttons are off for about a second. On Home
this is also true when the row of another job moves into the place of a row.

On the job page, **Approve** is off until the change is on the page. If the change does not load, press
**Retry**. You can deny the gate at any time. Home does not show the change, so open the job before you
approve there.

To answer, you need the `run` scope: an `admin` or `member` user, or a `full` or `run` token. The
[Run API](run-api.md#decide-a-gate) gives the same answers.
[Gate fields](#gate-fields) says which step a job goes back to.

## What a gate shows

**After an approval, the step after the gate starts from exactly the commits and the files that the gate
shows, or it does not start.** [The exceptions](#what-a-gate-does-not-show) are below.

The gate and the next run read the same saved change. The next run does its own `checkout` step, and
applies only what the gate shows. Then it compares the Git IDs of each commit and of all files with the
IDs that the runner saved. If one ID differs, the run fails.

The rule is about the next step only. Tsune does not compare the change with the branch on the forge, and
each later step can change the files again. So put the gate before the step that pushes, and put only
steps that you trust between them.

### Read the change

- **Where the work starts.** The runner notes the tip of the base branch right after the `checkout`
  step, and no later step can change that. The gate shows each commit that this tip does not have, also
  one that the job already pushed. In two cases a line above the files says more:
  - “This work starts from `5e3b9f0`, which is 12 commits behind `main`.” The work does not have
    these commits. An approval is for the work without them. After a shallow clone, the line can have no
    number.
  - “This work has no history in common with `main`. Its files replace all files of it.”
- **A merge.** The gate shows the files of a merge against each parent, because a merge can also undo the
  work of one side. The shortest list comes first. A comment on a line names the parent of its list.
  - “Against `main` (`6a9f8c5`)” is the list against a commit of the base branch, as the `checkout` step
    found it. It shows what the merge changes in `main`. Read this list also when it is long and closed.
  - A list against a commit with no name of a branch is against another commit of the change. A commit
    of `main` that came after the `checkout` step is also one of these.
  - “This merge has the same files as `7c1e0b2`. It keeps nothing of the other side.” The merge threw
    away the work of the other parent. If that parent is on `main`, an approval undoes this work.
- **A commit with no file.** The gate shows the commit, and says that it changes no file.

### What a gate does not show

| The gate does not show | What to do |
| --- | --- |
| The author of a commit, its message after the first paragraph, and the mode of a file | Read these in the pull request before you merge |
| The content of a binary file | Open the file in the pull request before you merge |
| The line endings and the encoding of a file on disk. The next run writes each file again from what git stores, with the `.gitattributes` of the change and the git settings of the `checkout` step | Read each change of a `.gitattributes`. Set the line endings there |
| The content of a file that a git filter fills, such as a Git LFS file, and that the job did not change. The next run has it as its own `checkout` step filled it. If the change gives the file other attributes, the next run gets only the pointer | Run `git lfs pull` in the step after the gate |
| A quick change of a file that a git filter fills, such as a Git LFS file. If the new content has the same size and comes in the same second as the checkout, git sees no change. The next run keeps it if the `checkout` step made it, and loses it if another step did | Commit the file in the step that changes it |
| A commit that an earlier step pushed to the forge and that the workspace does not have | Put the gate before the step that pushes |
| A file that the `checkout` step changes after git filled it, if git sees no change. The next run can keep it | In the `checkout` step, do not copy a file of the repository over another one, switch the branch a second time or write `.git/info/attributes` |
| Files that git ignores, and a repository that a step cloned into the workspace. The next run has only those that its own `checkout` step makes | Make them in the `checkout` step |
| A change in a submodule that the job did not commit. The next run does not have it | Commit it in the submodule, push it, and commit the submodule in the repository |
| The files of a submodule that the job adds, removes or moves to another commit. The next run has an empty folder | Run `git submodule update --init` in the step after the gate |
| The files of a submodule that the `checkout` step takes from another commit than the repository names, as `git submodule update --remote` does. The next run has an empty folder | Run `git submodule update --remote` again in the step after the gate |
| The content of a file that the job committed with Git LFS. The next run gets only the pointer | Push the file, and run `git lfs pull` in the step after the gate |
| The files of a workspace that has no Git repository. The page then says “This workspace has no Git repository, so the gate shows no files.” The next run has only the files that its own `checkout` step makes | Clone into the workspace itself in the `checkout` step, as in `git clone <address> .` |
| What code of the repository does in the `checkout` step, because the runner notes the base after that step | Fetch the base branch in `checkout`, and run no code of the repository there |

If the checkout has no branch of `origin` that Tsune knows as the base, the base is the commit that the
checkout left. The gate then shows only the commits after it. To see all of them, fetch the base branch
in `checkout`.

## When a job fails at a gate

The run fails at the gate, before a person sees it, when Tsune cannot save a change that a later run can
restore. The error names the cause:

| Cause | What to do |
| --- | --- |
| The checkpoint is over `4 MiB`. A merge or rebase onto a newer `main` also counts, because the gate then shows the new commits of `main` | Merge or rebase in the `checkout` step. Do not commit large files |
| A commit or a change not committed adds what looks like a secret. This includes a commit that the job already pushed, if no person allowed that push. It also includes a commit of a newer `main` that the job merged | Remove the secret from the commit. For a commit of `main`, merge `main` in the `checkout` step |
| A repository is in the workspace, and no step has the name `checkout` | Name the step that makes the repository `checkout` |
| The `checkout` step made the repository in a folder of the workspace, and a gate shows only the repository of the workspace itself | Clone into the workspace itself, as in `git clone <address> .` |
| The workspace is no Git repository any more, because a step removed or broke its `.git` | Keep the `.git` folder in each step before the gate |
| The runner cannot make the same commits and files again from the saved change, or the gate cannot show one of its files | Read the error, which names the commit or the file. Change it, and run the job again |
| The runner needs older commits after a shallow clone, and cannot get them from `origin` | Clone with more history in `checkout` |
| Git needs more than 2 minutes to save the change | Make fewer commits, or squash them before the gate. If the job merges a newer `main`, merge it in the `checkout` step |

With a repository in a folder, a failed step also saves no checkpoint. A person can then run the job again
only from its start.

When a person [allowed a held push](push-guard.md), a later gate does not stop again at a secret that the
findings of that push named. A secret that no finding named, or a change of the lines beside a secret,
stops the job.

- A rebase that keeps the lines beside an allowed secret in a file does not stop the job.
- A rebase or an amend makes a new commit. An allowed secret in the message of that commit then stops the
  job again.
- The push guard names no secret in a path, so such a secret always stops the job at a gate.

## Gate fields

| Field | Value |
| --- | --- |
| `message` | Required. A string that is not empty, valid UTF-8, with no NUL bytes and at most `1024` bytes. Tsune trims it |
| `timeout` | Optional. A Go duration of `1s` or more, such as `24h` or `72h`. Without it, a job from the web app, the Run API, GitHub Issues or Linear waits until a person approves, denies or cancels it |
| `details` | Optional. One file name in `$TSUNE_DIR` that matches `^[A-Za-z0-9][A-Za-z0-9_.-]*$`, with no `/`, no `..` and no symlink |
| `send_back_to` | Optional. The step that a job goes back to when a person sends it back. Without it, that is the last `agent:` step before the gate |

- The step in `send_back_to` must be a `run` or `agent` step after `checkout` and before the gate. It
  cannot be the first step of the pipeline.
- No trigger can come between that step and the gate, because the trigger would start its jobs
  again. The factory refuses a `send_back_to` that breaks one of these rules.
- If a gate has no `send_back_to` and no such `agent:` step before it, it takes only an approval or
  a denial.
- `gate` cannot go with `run`, `agent` or `trigger` in one step.
- Tsune reads the `details` file as a regular file of up to `64 KiB`. If no step wrote it,
  `details` is empty. If it is not a regular file, or it is over `64 KiB`, the run fails.
- A gate cannot be the first or the last step of a pipeline.
- If the pipeline has a `checkout` step, every gate must come after it.
- The factory checks where the gates are after it applies `extends`.

## How it works

- **Pause.** When a runner reaches a `gate` step, it saves a checkpoint of the workspace. The
  checkpoint holds the commits of the job, the changes not committed and the
  [control files](step-reference.md#control-files). The runner frees its slot, and the job is
  `waiting`.
- **Fail before the approval.** The runner restores the change once for itself before it pauses. So a
  change that cannot be restored fails at the gate, and not after a person approved it.
- **Show the details.** The job page shows the `details` file as plain text, never as HTML.
- **Tell people.** The waiting count on the Dashboard goes up. If `notify.webhook` is set, Tsune
  posts an alert with the fixed `gate.message` and the URL of the job, never `details`. A job from
  [GitHub Issues](github-issues.md) or [Linear](linear.md) also comments on its issue.
- **Approve.** The job is `working` again, and a run resumes at the step after the gate. Any online
  runner that matches the `runs_on` and the harnesses of the pipeline can take it. The runner runs
  `checkout`, then restores the exact commits of the checkpoint. A push to `main` after the
  pause therefore never swaps the code that a person approved. The runner also removes each file that
  the gate did not save, except a file that git ignores.
- **Send back.** A run resumes at the step in `send_back_to`, from the same checkpoint. The agent
  therefore works on the change that the person read. Its prompt ends with the person's message and
  comments. Each comment has its path, its line and the code of that line.
- **Deny, time out or cancel.** The job goes from `waiting` to `cancelled`, and starts no other run.

The time that a job waits at a gate does not count toward the `timeout` of its run. A job can go back
any number of times. Each time starts its [budget](budgets.md) from zero, as a reply does.

## Limits

- Tsune does not pause a job that it cannot resume. A run also fails when its runner reports a pause
  with no checkpoint, or at a step that is not a gate. Tsune does not retry such a run.
- If the saved change of a waiting job is gone, cancel the job and run it again.
- Tsune uses the pipeline as it is when you answer. If the gate is no longer in it, you can only
  deny the gate or cancel the job.
- Tsune does not look for secrets inside binary files. In the control files, it replaces each secret with
  `***`.
- Of the files in `$TSUNE_DIR`, a checkpoint keeps only the
  [control files](step-reference.md#control-files), the `details` file and the files that triggers
  read. If the step in `send_back_to` reads another file, name that file in `details`.
