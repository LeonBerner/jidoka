# Linked jobs

A **linked job** is a job that another job started through a trigger. It runs on its own: it has its
own pipeline, runner, timeouts and pull request. Use one to deploy after a merge, or to change several
repositories for one request.

## Start another pipeline

A trigger starts a linked job, a job of another pipeline that runs on its own. Use a `trigger:`
step to start it in the middle of a pipeline. Use `on_merge:` to start it when the pull request
of the job merges.

1. To start a linked job from a step, add a step with `trigger:`.
   The short form names only the pipeline. The full form also gives values for the inputs of the
   linked job, under `vars`.

   ```yaml
   - name: start-tests
     trigger: gpu-tests

   - name: start-deploy
     trigger:
       pipeline: deploy
       vars:
         environment: staging
   ```

2. To start a linked job when the pull request merges, add `on_merge:` at the top of the
   pipeline.

   ```yaml
   on_merge:
     pipeline: deploy
     vars:
       environment: staging
   ```

3. To start more than one pipeline on a merge, give `on_merge:` a list.

   ```yaml
   on_merge:
     - pipeline: deploy
       vars:
         environment: staging
     - pipeline: notify-release
   ```

4. To start a pipeline on only a share of merges, give its entry a `sample`.
   The value is a number from 0 to 1. This entry starts on about one merge in five.

   ```yaml
   on_merge:
     pipeline: audit
     sample: 0.2
   ```

[Triggers and `on_merge`](#triggers-and-on_merge) says what the linked job gets and when
`on_merge` fires.

## Start linked jobs from a file

A `trigger:` step can start the linked jobs that an earlier step wrote in a file. Use it for a plan
of a change across the [projects of a home repository](home-repository.md): one job in each
repository that the change touches. Each job has its own branch, pull request, checks and merge
gate.

1. Add a step, such as a planning agent, that writes the jobs to a file in `$TSUNE_DIR`.
   The file is a JSON array with one entry for each job. See
   [Linked job entries](#linked-job-entries).

   ```json
   [
     {"repo": "acme/payments-api", "title": "Return the currency", "prompt": "Add `currency` to GET /prices..."},
     {"repo": "acme/storefront", "title": "Show the currency", "prompt": "...", "pipeline": "default"}
   ]
   ```

2. If a person must read the plan first, add a [gate](gates.md#pause-a-job-for-approval) after that step.
3. Add a `trigger:` step with `from` and the file name.

   ```yaml
   - name: start-work
     trigger:
       from: jobs.json        # a file in $TSUNE_DIR
       pipelines: [default]   # what an entry may ask for; the first is the default
       max: 10                # more entries than this fail the step; 10 when unset
   ```

4. If one job can start only after another, put its entry under the other entry's `on_merge` or
   `on_pr`.
   An entry under `on_merge` starts when the pull request of its parent merges. An entry under
   `on_pr` starts when that pull request opens.

   ```json
   [
     {
       "repo": "acme/payments-api",
       "prompt": "Add `currency` to GET /prices...",
       "on_merge": [
         {"repo": "acme/storefront", "prompt": "Show the currency the API now returns..."}
       ]
     }
   ]
   ```

For example, the storefront can use a field only after the payments API has it. A plan that finds
nothing to change writes `[]`. The trigger step then starts nothing and passes.

## Deploy the merged commit

Give the deploy a pipeline of its own, and start it with `on_merge:`. The deploy then runs only on the
runners that hold the deploy credentials.

**Warning:** Before you put deploy credentials on a runner,
[keep all other jobs off it](#keep-other-jobs-off-a-deploy-runner). A step of any job on that runner can
read them. The label of the runner is not enough, because a runner with a label also takes jobs that name
no label.

1. Write the deploy pipeline with a description, `runs_on: [deploy]` and a checkout of the commit that
   merged:

   ```yaml
   runs_on: [deploy]
   steps:
     - name: checkout
       run: |
         checkout.sh
         git checkout --detach "${TSUNE_MERGE_SHA:-origin/HEAD}"
   ```

   Without a merge, such as from **New job**, this checks out the default branch.
2. Add the steps that deploy, with your own scripts in `factory/scripts/`.
3. If a person must approve the step to production, add a [gate](gates.md#pause-a-job-for-approval)
   before it. The run after the gate deploys the same commit.
4. In the pipeline that opens the pull request, add `on_merge:` with the name of the deploy pipeline.
5. Keep the other jobs off the deploy runner with the steps below, and start that runner last.

### Keep other jobs off a deploy runner

Use a machine of its own for the deploy runner. On a shared machine, a step of another local runner can
read the deploy credentials. Only [the sandbox](sandbox.md) or another OS user for the steps of that runner
prevents this. With the sandbox, keep the credentials in your home directory, because
[a step can read some other paths](sandbox.md#what-a-sandboxed-step-can-read).

Then every pipeline except the deploy needs a label that the deploy runner does not have, such as `work`.
The built-in `default` pipeline names no label, so it needs one too.

1. If the deploy runner runs already, wait for the end of its runs, then stop it.
2. Give each of your other runners the label `work`. A runner that is registered already gets a new label
   only after [an admin removes it or regenerates its token](runners.md#labels-and-isolation).
   Without a runner that has the label, the jobs of the next steps wait in the queue.
3. Run `tsune setup eject pipelines/default.yaml`, and add `runs_on: [work]` to the copy.
   The copy gets no updates from Tsune. A `default.yaml` with `extends: default` does not load, because it
   extends itself.
4. Add `work` to the `runs_on` of each other pipeline that has no `extends`, or that sets its own `runs_on`.
   Keep the labels that are there. A pipeline that extends `default` inherits the label.
5. Run `tsune setup check`, then `tsune reload`.
6. Wait for the end of each eval, and of each run that was in the queue before the reload.
   Such a run has no label.
7. Write `labels: [deploy]` in the `runner.yaml` of the deploy runner, and start it.
   If it was registered without this label, an admin removes it or regenerates its token first.

Each pipeline that you add later needs the label too. A machine with no coding agent is a good place for the
deploy runner, but it does not replace the labels.

## Trigger fields

| Field | Value |
| --- | --- |
| `pipeline` | The pipeline of the linked job. The short form `trigger: <pipeline>` sets only this |
| `vars` | Values for the inputs of that pipeline. They cannot set `repo` or an input that the pipeline does not declare |
| `from` | A file name in `$TSUNE_DIR`, not a path. Each entry of the file starts one linked job |
| `pipelines` | With `from`: the pipelines that an entry can ask for. The first is the default |
| `max` | With `from`: the most entries the file can have. The default is 10 |

- `trigger` cannot go with `run`, `agent` or `gate` in one step.
- `from` cannot go with `pipeline` or `vars`, because each entry gives its own. `pipelines` and
  `max` need `from`.
- `on_merge:` takes the same `pipeline` and `vars`, as one mapping or as a list. Each entry can
  also have a `sample`, the share of merges that start the linked job, from 0 to 1. Without
  `sample`, every merge starts it.

## Linked job entries

The file that a `trigger:` step with `from` reads is a JSON array. Each entry has these fields:

| Field | Value |
| --- | --- |
| `repo` | Required. The repository of the job |
| `prompt` | Required. What the job must do |
| `title` | Optional. Without it, the title comes from the prompt |
| `pipeline` | Optional. One of the step's `pipelines`. The default is the first one |
| `vars` | Optional. Values for the inputs of that pipeline |
| `on_merge` | Optional. Entries that start when the pull request of this job merges |
| `on_pr` | Optional. Entries that start when the pull request of this job opens |

## How it works

### Triggers and `on_merge`

A linked job has its own `runs_on`, `timeout`, `harness`, `model`, `effort`, `advisor` and `steps`.
You can therefore keep deploy credentials on `runs_on: [deploy]` runners only. You can inspect, rerun
or cancel a linked job on its own. If you cancel a parent, the linked jobs that started already go on.

Each linked job gets:

- the `repo` and the first `prompt` of the parent
- `source: trigger` and `parent_job_id`, and a `source_url` to the parent job when
  `server.public_url` is set
- each `vars` value of the parent whose name the child pipeline declares in `inputs:`, with the
  `vars:` of the trigger over them
- `TSUNE_PARENT_JOB_ID` in each step, and `TSUNE_MERGE_SHA` for an `on_merge` trigger.
  `TSUNE_MERGE_SHA` is the merge commit on the base branch, after a merge commit, a squash merge
  or a rebase merge.

The jobs of a `trigger` step start when the run finishes or pauses at a gate, not in the middle of
the run. The step needs no network, so it works the same on local, Docker and Kubernetes runners.

`on_merge` fires once, when the pull request of the parent job becomes merged. It does not matter
whether Tsune or a person merges it. It does not fire in these cases:

- the pull request stays open
- the pull request closes without a merge
- the job never opened a pull request
- the parent job was `cancelled`
- the entry has a `sample`, and the sample leaves the parent job out

The same job always gets the same `sample` choice, also after a retry or a reload of the factory. Two
entries with the same pipeline and the same `sample` start for the same jobs.

The parent's job page lists its linked jobs and the jobs that they started. The page of a linked job
links back to its parent.

If you rerun a parent from the start, its `trigger` steps can fire again. A run that resumes after a
gate does not fire the triggers before the gate again.

The factory checks the triggers when it loads and reloads, after it applies `extends`:

- Every target pipeline must exist.
- `vars` cannot set the reserved `repo`, or an input that the child does not declare.
- Each required input of the child must come from `vars:`, or be declared on the parent pipeline.
- The graph of `trigger` steps and `on_merge` edges must have no cycle. A cycle such as
  `A -> B -> A` fails the load or reload.
- For a trigger with `from`, every name in `pipelines` must exist, and counts as an edge for the
  cycle check. The control plane checks required inputs when the step runs.

### Linked jobs from a file

A step wrote the file, so Tsune trusts nothing in it. It checks the file twice.

The runner checks the file first. The step fails if the file is missing, is not such an array, has
another field, or has more than `max` entries. The output of the step lists each job that it asks for.

The control plane then checks each entry:

- Each `repo` must be the repository of the job, or a project that names it as its
  [home](home-repository.md).
- Each `pipeline` must be one of `pipelines`. Its `vars` must be inputs of that pipeline, with each
  required input given.
- There are at most `max` entries, at every depth.

If any entry fails, none of the linked jobs of the run start. The job fails at the trigger step with
the reason and does not retry, because half a change across repositories is worse than none. As each
linked job starts, Tsune asks whether the person that the job acts for can write to its repository
([Access](access.md#who-has-tsune-write)).

Each linked job gets the repository, prompt, title and pipeline of its entry. It also gets the `vars`
of the parent that the pipeline declares, with the `vars` of the entry over them. Each job starts
once, also after a crash.

A gate can come between the step that writes the file and the trigger, because the checkpoint keeps
the file. The gate shows each job that the trigger steps after it, up to the next gate, would start.
For each job, it shows the repository, title, pipeline, inputs and whole prompt, and the jobs under
it. A person approves those jobs, not a summary that an agent wrote.

A step between the gate and the trigger can change the file. If the trigger step then reports other
jobs than the gate showed, none start, and the job fails at the trigger step. If no step wrote the
file yet, the gate says that it cannot show the jobs.

### Jobs under another job

An entry under `on_merge` or `on_pr` forms a tree. The job of each entry starts the entries under it
as its own linked jobs.

- An entry under `on_merge` works as the [`on_merge:`](#triggers-and-on_merge) of a pipeline does,
  on the same event and with the same `TSUNE_MERGE_SHA`. A job can have both.
- An entry under `on_pr` starts when a run of the job succeeds with its pull request open. The two
  pull requests then move forward side by side, and the one under `on_pr`
  [merges second](#the-merge-waits-for-the-job-above-it).
- The control plane checks every entry, at every depth, when the trigger step reports them. `max`
  counts them all.
- A job under another can start days later. When it starts, its repository must still be the
  repository of the plan or one of its projects, and its pipeline must still exist. If not, Tsune
  logs it and leaves it out, and the entries beside it start. Tsune also asks again whether the
  person the job acts for can write to its repository.

The entries under `on_merge` do not start if the job fails before its pull request opens. They also
do not start if the job is cancelled, or its pull request closes without a merge. The entries under
`on_pr` do not start if the pull request never opened. If a person merges the pull request of a
failed job, the entries under `on_merge` start.

### The merge waits for the job above it

A job under `on_pr` starts before the job above it merges, to save time. Its change can use what the
job above it adds, such as a new field of an API. So it must not reach its default branch first.

- **The merge waits.** When its checks pass and the job above it did not merge yet, the job stays
  `pr_ready` and posts that its merge waits. It holds no runner and no project place while it waits.
- **The merge goes on.** When the job above it merges, the waiting job looks at its pull request
  again, under the [merge rules](merging.md#merge-rules).
- **The job fails when the other cannot merge.** That is when the pull request of the other closes
  without a merge, or its job is cancelled, fails or ends with no merge. The waiting job says why, and
  its pull request stays open for a person to merge or close.
- **The order comes from the tree.** Nothing that a run reads can change the order.

Only the merge that the control plane makes waits. A person can still merge the pull request on the
forge or from the web app. A pull request left open for a person, such as one whose merge gate holds
it, does not wait either.

### Work across repositories as one piece of work

A change across four repositories is five jobs and four pull requests. Tsune shows them as one piece
of work.

- **The page of the plan** lists each linked job under the job that started it. It shows the
  repository, title, state, pull request and checks of each, with a count such as "2 of 4 merged". A
  job that waits for another pull request says what it waits for, or that it will not start and why.
- **The pull request of each linked job** ends with a line that links the job of the plan, when
  [`server.public_url`](configuration.md) is set.
- **The issue stays open until the work is done.** When the plan works on an issue, each pull request
  of the work says `Part of acme/home#12` in place of `Closes`.
- **Private issues stay private.** A pull request in a public project never names the issue of a
  home repository that is not public. It leaves the line out when Tsune cannot tell whether a
  repository is public.
- **The last merge** of the work posts one comment on the issue that lists every pull request of the
  work. A public issue counts the pull requests in repositories that are not public, and names none of
  them.

The work is done when no linked job is still to start. Every job of the work must end with its pull
request merged, or with nothing to change. Tsune leaves the issue for a person to close, because a
person knows whether something is missing. An issue on a tracker that is not a forge, such as Linear,
gets `Part of` lines but no comment.

## Limits

- A job cannot start after two other jobs have both merged.
- A merge is not a deploy. If the storefront needs the API to be live, its pipeline must check it.
