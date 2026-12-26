# Factory files

The factory is the set of plain files that say how Tsune does work: pipelines, agents,
prompts, scripts, skills and automations. The `tsune` program has a built-in set of these files.
The factory directory is normally `factory/` beside `config.yaml`, in the same git repository. It
needs only the files that you change or add. Tsune also works with no factory directory.

A file in the directory replaces the built-in file with the same path. To change what every job
does, change the files in the directory, then check them and reload the control plane.

```text
factory/
  pipelines/<name>.yaml     a list of steps
  agents/<name>.md          an agent: its harness, model, effort, advisor and prompt
  prompts/<name>.md         text every agent shares, such as rules.md
  scripts/<name>            shell scripts that steps run
  skills/<name>/SKILL.md    a skill: how an agent works, with the files it links to
  projects/<repo>/          a project overlay: prompts/ and skills/ for one project's jobs
  automations/<name>.md     YAML front matter and a prompt
  prices.yaml               what each model's tokens cost, for an agent that reports no cost
  manifest.yaml             hashes of the shipped files as last installed
```

Keep what an agent is told in `agents/`, and shell in `scripts/`. Keep a pipeline to a short list
of steps that call them.

## See what is in effect

1. In the configuration directory, run `tsune setup show`.
   It lists each file in effect, and where the file comes from.

   ```sh
   $ tsune setup show
   program           agents/implement.md
   folder (new)      pipelines/ours.yaml
   folder (changed)  prompts/merge-policy.md
   folder (equal)    prompts/rules.md
   ```

   This list is shortened. The [marks](#setup-commands) say how a file of your directory compares with
   the built-in one.
2. To read one file as it is in effect, run `tsune setup show <file>`, such as
   `tsune setup show prompts/merge-policy.md`.
3. To see how your files differ from the built-in ones, run `tsune setup diff`.
   Add a file to compare only that file.

One job can get something else than these files say, for two reasons:

- **The merge policy of a repository.** The merge gate uses `prompts/merge-policy.md` only for a
  repository that has no [`.tsune/merge-policy.md`](merging.md#choose-a-merge-policy) on its default
  branch.
- **A [project overlay](agents-and-skills.md#how-an-overlay-applies).** A file in `projects/<repo>/`
  changes the shared files for the jobs of one project. Tsune adds a prompt of the overlay after the
  shared prompt. A skill of the overlay replaces the whole shared skill.

## Change a built-in file

1. Run `tsune setup eject <file>`, such as `tsune setup eject prompts/merge-policy.md`.
   It copies the built-in file into the factory directory, and makes the directory if there is none.
2. Edit the copy.
3. [Check the factory](#check-the-factory), then run `tsune reload`.

The copy replaces the built-in file, so an update of Tsune does not change it. After an update, run
`tsune setup diff` to compare your files with the new built-in ones. To go back to the built-in file,
delete your file.

## Check the factory

Check the factory before each restart or reload, and in CI on each change to `factory/`.

1. In the configuration directory, run `tsune setup check`.

   ```sh
   $ tsune setup check
   factory loads: 2 pipelines, 6 agents, 0 automations
   2 files from /srv/tsune/factory: replaces prompts/rules.md; adds pipelines/ours.yaml
   ```

   The first line counts the built-in files too. The second line says what the factory directory
   replaces and adds. `tsune start` and `tsune reload` write the same line to the log of the control
   plane.
2. If the factory does not load, fix each problem, and run the command again.
   Each problem starts on a line of its own, with the path of the file inside the factory. The
   command exits 1.
3. To check another `config.yaml`, add `--config <file>`.
4. To check another factory directory against that `config.yaml`, add `--dir <directory>`. In CI,
   use it to check the `factory/` of a pull request.

The command also warns about each copy in the directory that is equal to the built-in file. The warning
does not change the exit code. Delete such a copy to get updates of the file again.

The command loads `config.yaml` and the factory in the same way as `tsune start`. It needs no server,
no database and no network. It uses the built-in files of the `tsune` program that you run, and
`tsune reload` uses those of the control plane that runs. If you update Tsune, restart the control
plane, or the two can differ. `tsune eval start` also uses the built-in files of the program that you
run.

The web app shows the problems of a change to the factory on Pipelines, Agents, Automations
and Evals, before you press **Reload**.

## Reload the factory

1. Run `tsune setup check`.
2. Run `tsune reload`.
   If the new factory is valid, the control plane uses it for each run queued after the reload.
   If it is not valid, the control plane keeps the factory that it has and reports the problem.
3. If `tsune reload` names a setting that
   [needs a restart](configuration.md#settings-that-need-a-restart), restart the control plane.

If the factory directory is in a git checkout, do not reload during a pull. Reload after it. A reload
during a pull can read some old files and some new ones.

A control plane that runs as separate processes, one for each role, cannot reload. Check its
factory, then restart it.

## Upgrade shipped factory files

`tsune init` copies the built-in files into the factory directory. Each copy replaces the built-in
file, so it gets no update when a newer Tsune program changes that file. The control plane lists the
copies that are out of date in a warning at startup and on the Settings page.

If you did not edit a copy, you can delete it. The built-in file is then in effect, and it changes
with each update of Tsune. To keep the copies and update them, do these steps:

1. In the configuration directory, run `tsune factory upgrade`.
   The command updates each file that nobody edited, and copies each built-in file that the
   directory does not have. For each edited file, it prints a diff against the shipped version and
   changes nothing.
2. If you want the shipped version of an edited file, run `tsune factory upgrade --force`.
   This overwrites every edited file with its shipped copy.
3. Commit the changed files and `factory/manifest.yaml`.
4. Run `tsune reload`. You do not need to restart the control plane.

## Setup commands

These commands read the factory directory on the machine where you run them. They need no server and
no database. They take the directory from `config.yaml`, or from `--dir <directory>`.

| Command | What it does | `--json` |
| --- | --- | --- |
| `tsune setup show [file]` | List the files in effect, or print one | Yes |
| `tsune setup diff [file]` | Show how your files differ from the built-in ones | Yes |
| `tsune setup check` | Load the factory, and print each problem | Yes |
| `tsune setup eject <file>` | Copy a built-in file into the directory | No |

`<file>` is the path in the factory directory, such as `agents/implement.md`.

| Mark | `origin` | `change` | Meaning |
| --- | --- | --- | --- |
| `program` | `program` | Not there | The built-in file |
| `folder (changed)` | `folder` | `changed` | Your file replaces a built-in file and differs from it |
| `folder (new)` | `folder` | `new` | Your file has no built-in file. A project overlay has this mark too |
| `folder (equal)` | `folder` | `equal` | Your file is a copy of the built-in file, and gets no updates |

| Exit code | Meaning |
| --- | --- |
| 0 | The command did its work. For `diff`, this is so also when files differ |
| 1 | The factory has a problem that `check` finds, such as a file that does not parse or a wrong `default_pipeline` in `config.yaml`. Or `eject` could not read or write the directory |
| 2 | The command could not start: the name of a file is wrong, a directory that you named does not exist, or `config.yaml` is missing or not valid. Or `eject` refused to copy |

With `--json`, each command prints `folder`, as an absolute path, and `problems`. Each problem is a text, and the list is empty
when the factory loads. `show` and `diff` add `files`. Each file has `path`, `origin` and `change`.
`show <file>` adds `content`, and `diff` adds `diff` for a changed file. `check` adds `warnings`, each
with a `path` and a `reason`.

JSON holds only UTF-8, so a byte that is not UTF-8 becomes the character U+FFFD. Without `--json`,
`show <file>` prints the exact bytes.

## Factory topics

| Topic | Page |
| --- | --- |
| Steps, inputs, retries and timeouts | [Pipelines](pipelines.md) |
| Gates | [Gates](gates.md) |
| Triggers and linked jobs | [Linked jobs](linked-jobs.md) |
| The commands, variables and files of a step | [Step reference](step-reference.md) |
| Pipelines to copy | [Pipeline recipes](recipes.md) |
| Agents, harnesses, skills and project overlays | [Agents](agents-and-skills.md) |
| Jobs that start on a schedule or by hand | [Automations](automations.md) |
| The merge gate, merge policies and the tripwire | [Merging](merging.md) |
| The changes that Tsune holds before a push | [Push guard](push-guard.md) |
| Repository checks and formal checks | [Checks](checks.md) |
| Failed checks and review comments on an open pull request | [PR Steward](pr-steward.md) |
| A pipeline that learns from review comments | [Lessons](lessons.md) |
| Prices and budgets | [Budgets](budgets.md) |
| Workspaces that stay ready between jobs | [Warm workspaces](warm-workspaces.md) |
| Work across the projects of a home repository | [Home repository](home-repository.md) |

## How it works

### The built-in files and the directory

Tsune reads the built-in files, then lays the files of the factory directory over them:

- **A file with the path of a built-in file** replaces the whole built-in file. This is so for each
  kind of file, also for the agent of the merge gate and for `prompts/merge-policy.md`. A repository
  that has a merge policy of its own does not use that file. Tsune never merges two files line by
  line. A skill is a folder of files, so each file of a skill is replaced alone.
- **Any other factory file** is a new file beside the built-in ones. A new pipeline can name a
  built-in pipeline in `extends`. A file that replaces a built-in pipeline cannot extend the pipeline
  that it replaces.
- **A built-in file with no file in the directory** comes from the program. An update of Tsune can
  change it. The directory cannot remove a built-in file.

A copy of a built-in file counts as your file, even when nobody edited it. Tsune does not use
`manifest.yaml` to choose a file.

If the factory directory does not exist, the built-in files are the whole factory. This is so only
when nothing names the directory. If `server.factory`, `--dir` or `--factory` names it, it must exist,
also when the name is `factory`.

### Copies and terminals

`tsune setup eject` never replaces a file. It also refuses a file or a folder in the directory that is a
link, because the copy could then land in another place. The factory directory itself can be a link.

The copy gets its name only when it is complete. If something stops the command before that, a file whose
name starts with `.tsune-eject-` can stay. Tsune does not read it, and the next `eject` into the same
folder removes it. On a disk with no hard links, the copy has its name from the start.

A file can hold control characters that move the cursor or hide text. So `show` and `diff` print them as
text on a terminal, such as `\x1b`. A file or a pipe gets the exact bytes. `check` always prints them as
text.

### A factory that does not load

If the factory does not load, none of its files is in effect. `tsune setup show` and `diff` then print
each problem that `tsune setup check` finds, before the files. They still print the files that they can
read, so that you can find the mistake, and they exit with 1.

With `--dir`, `show`, `diff` and `eject` also work in a directory with no `config.yaml`. `show` and
`diff` then cannot find a mistake that depends on it, such as a default pipeline that does not exist.

### Names that stop the load

A file with a wrong name would leave the built-in file in effect, such as the built-in merge policy.
So the factory does not load in these cases, and the error names each path:

- **A name that nothing reads**, such as `pipelines/default.yml`, `prompt/rules.md` or a `docs/`
  folder. This is so for each file and folder in the factory directory.
- **Two paths that differ only in case**, such as `prompts/Rules.md` beside the built-in
  `prompts/rules.md`. On some disks, they are one file.
- **A file or a folder that Tsune cannot read.** Tsune never uses a built-in file in its place. The
  `skills/` and `projects/` directories cannot be links or hold links.

Tsune leaves out these names, so you can keep them in the directory:

- a name with a dot at the start, such as `.git` or `.DS_Store`
- a `README.md` directly in the folder of a kind such as `agents/`, or in a project
  overlay. A `README.md` in a skill is a file of the skill
- at the top: `README` and `LICENSE` with any extension, `CODEOWNERS`, `AGENTS.md` and `CLAUDE.md`, in any
  case, and `manifest.yaml`

### Files from a repository

Only the factory directory can replace a built-in file or add a factory file. Tsune never reads a
pipeline, an agent, a prompt or a script from the repository that a job works on, because an agent
writes there. There is one exception, and only a person can make it. The factory directory can be in
a checkout of a repository. It can also be a link into one, and so can a folder in it, such as
`prompts/`. Whoever can change that checkout can then change the factory.

These are the only files for Tsune that a repository can give:

| File | Where Tsune reads it | Why a change cannot use its own version |
| --- | --- | --- |
| [`.tsune/checks.yaml`](checks.md#repository-checks) | The base branch of the job | `tsune check` never reads it from the change |
| [`.tsune/verify/`](checks.md#formal-checks) | The base branch of the job | `tsune verify` never reads it from the change |
| [`.tsune/setup.yaml`](warm-workspaces.md) | The default branch | The control plane reads it from the forge, never from the change |
| [`.tsune/merge-policy.md`](merging.md#choose-a-merge-policy) | The default branch | The prompt of the `merge-gate` agent tells it to read the policy only there. No code enforces this for the agent |

The [tripwire](merging.md#tripwire-paths) sends each pull request that changes one of these files to a
person.

A [home repository](home-repository.md) can also give skills, from its default branch. A skill
of the factory wins over a skill of the home with the same name. The tripwire does not cover the
skills of a home.

### Loads and reloads

The control plane reads the factory when it starts. If the factory does not load, the start
stops: the process prints every problem and exits, and nothing else runs.

`tsune reload` reads the factory and `config.yaml` again, so a change to pipelines, agents,
prompts, scripts, skills, automations or a reloadable setting needs no restart. If the new
factory is not valid, the running control plane stays as it was.

Each run keeps the factory that it was queued with. A run that is queued or running when you
reload does not change.

### The manifest

`tsune init` records the SHA-256 hash of each file that it installs in `factory/manifest.yaml`.
`tsune factory upgrade` compares each file with this hash. A file that matches an older shipped
hash is unedited, so the command can replace it.
