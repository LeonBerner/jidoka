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

To answer, you need the `run` scope: an `admin` or `member` user, or a `full` or `run` token. The
[Run API](run-api.md#decide-a-gate) gives the same answers.
[Gate fields](#gate-fields) says which step a job goes back to.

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
  checkpoint holds the pinned base commit, the commits after it, the changes not committed and the
  [control files](step-reference.md#control-files). The runner frees its slot, and the job is
  `waiting`.
- **Show the details.** The job page shows the `details` file as plain text, never as HTML.
- **Tell people.** The waiting count on the Dashboard goes up. If `notify.webhook` is set, Tsune
  posts an alert with the fixed `gate.message` and the URL of the job, never `details`. A job from
  [GitHub Issues](github-issues.md) or [Linear](linear.md) also comments on its issue.
- **Approve.** The job is `working` again, and a run resumes at the step after the gate. Any online
  runner that matches the `runs_on` and the harnesses of the pipeline can take it. The runner runs
  `checkout`, then restores the checkpoint at the exact pinned commit. A push to `main` after the
  pause therefore never swaps the code that a person approved.
- **Send back.** A run resumes at the step in `send_back_to`, from the same checkpoint. The agent
  therefore works on the change that the person read. Its prompt ends with the person's message and
  comments. Each comment has its path, its line and the code of that line.
- **Deny, time out or cancel.** The job goes from `waiting` to `cancelled`, and starts no other run.

The time that a job waits at a gate does not count toward the `timeout` of its run. A job can go back
any number of times. Each time starts its [budget](budgets.md) from zero, as a reply does.

## Limits

- If the checkpoint is over `4 MiB`, or its git snapshot fails, the run fails at once. Tsune does
  not pause a job that it cannot resume. A run also fails when its runner reports a pause with
  no checkpoint, or at a step that is not a gate. Tsune does not retry such a run.
- Tsune uses the pipeline as it is when you answer. If the gate is no longer in it, you can only
  deny the gate or cancel the job.
- If a commit or a change not committed adds what looks like a secret, the run fails at the gate.
  Its error says where the secret is. Tsune does not look inside binary files. In the control
  files, it replaces each secret with `***`.
- Of the files in `$TSUNE_DIR`, a checkpoint keeps only the
  [control files](step-reference.md#control-files), the `details` file and the files that triggers
  read. If the step in `send_back_to` reads another file, name that file in `details`.
