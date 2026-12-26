# Commands

`tsune` has one set of commands for a person, a script and an agent. A command that gives an answer can
print it as JSON, and its exit code says what to do next.

## Use a command in a script

1. Set `TSUNE_URL` and `TSUNE_TOKEN`, if the command calls a control plane on another machine.
   On the same machine, a command
   [finds the control plane itself](configuration.md#how-a-command-finds-the-control-plane) when that one
   runs from `~/.tsune`. For a control plane that runs from another directory, add
   `--config <directory>/config.yaml`.
2. Add `--json`, and read stdout.
3. Read the exit code. If it is not 0, read the last line of stderr.

   ```console
   $ tsune eval report --json 9c1e
   {"error":{"code":"not_found","message":"there is no eval \"9c1e\"","exitCode":3}}
   $ echo $?
   3
   ```

## Commands of a person

| Command | What it does | `--json` |
| --- | --- | --- |
| `tsune init [directory]` | Create the default configuration in `~/.tsune`, or in the directory that you name | No |
| `tsune start` | Start the control plane | No |
| `tsune reload` | [Apply a change](configuration.md#apply-a-change-without-a-restart) to `config.yaml` or the factory without a restart | Yes |
| `tsune setup show [file]` | List the [factory files in effect](factory.md#setup-commands), or print one | Yes |
| `tsune setup diff [file]` | Show how your factory files differ from the built-in ones | Yes |
| `tsune setup check` | Load the factory, and print each problem | Yes |
| `tsune setup eject <file>` | Copy a built-in factory file into your directory | No |
| `tsune eval start [JOB_ID...]` | Start an [eval](evals.md) of the factory on disk | Yes |
| `tsune eval report <eval>` | Compare each job of an eval with its replay | Yes |
| `tsune eval compare <eval> <eval>...` | Compare two or more evals | Yes |
| `tsune blame <file>` | Find [the job behind each line](blame.md) of a file | Yes |
| `tsune runner start` | Start a [runner](runners.md) | No |
| `tsune runner check` | Run one step, to prove that the runner works | No |
| `tsune token create <name>` | Create a [token](people.md), and print it once | No |
| `tsune token list` | List the tokens | No |
| `tsune token revoke <name>` | Revoke a token | No |
| `tsune user list` | List the [people](people.md) | No |
| `tsune user set-role <person> <role>` | Change the role of a person | No |
| `tsune user disable <person>` | Disable a person, and end their sessions | No |
| `tsune user enable <person>` | Enable a disabled person | No |
| `tsune invite create` | Create an invite, and print its URL once | No |
| `tsune invite list` | List the open invites | No |
| `tsune invite revoke <id>` | Revoke an open invite | No |
| `tsune forge token` | Print a token that reads one repository, for [another agent](other-agents.md) | No |
| `tsune forge credential` | Answer git as a credential helper | No |
| `tsune admin export-events <job-id>...` | Write the [events of jobs](monitoring.md) as JSON lines | No |
| `tsune kubernetes install` | Install the namespace of the [Kubernetes runner](runners.md) | No |
| `tsune update` | Install the latest release, or the one that you name | No |
| `tsune version` | Print the version | No |

The [step reference](step-reference.md) has the commands that run inside a step.

## Exit codes

A command with `--json` in the table above uses these exit codes, also when you do not give the flag:

| Exit code | JSON code | Meaning |
| --- | --- | --- |
| 0 | | The command did its work |
| 1 | `failed` | The command failed for another reason, such as a fault in the control plane, an answer that it could not write or a program that is not installed. For `tsune setup`, the factory does not load |
| 2 | `usage` | The use is wrong: an unknown command or flag, a bad value, a `--config` that is empty or names a directory, or one that the command needs and that names no file. For `tsune setup`, `tsune reload` and `tsune eval start`, also a `config.yaml` that is not valid. For `tsune reload` and `tsune eval start`, also a factory that does not load. Correct it before you try again |
| 3 | `not_found` | The thing that you named does not exist, or you cannot read it |
| 4 | `refused` | The state does not allow it now. Look at the state again before you decide |
| 5 | `unreachable`, `unavailable` | There is no answer now. A later try can work |
| 6 | `not_allowed` | There is no token, the control plane refuses the token, or its owner does not have the right. Or a proxy in front of the control plane needs a sign-in |
| 7 | `revision` | The program or the control plane is too old. The message says which one to update. A URL that is not that of a control plane can give this code too |
| 130 | `interrupted` | Ctrl+C or a SIGTERM signal ended the command |

Exit code 5 has two JSON codes. With `unreachable`, no control plane answered at the address. With
`unavailable`, the control plane answered, but it cannot do the work now. For example, the forge does not
answer it.

**Caution:** After exit code 1, 5 or 130, check the state before you repeat a command that changes
something. The control plane can finish the work, and then the answer gets lost. For example, a second
`tsune eval start` with no job named can pick newer jobs and start more eval jobs.

`tsune reload` exits with 0 also when a change needs a restart. A script must read `restartNeeded` in the
JSON.

The other commands of a person exit with 0, 1 or 2. The commands of a step have their own codes, because a
pipeline depends on them.

## Output

- stdout has the answer. stderr has the errors, the warnings and the progress.
- A command that makes a new database says so on stderr. This is a note and not an error, so the exit code
  does not change. No command with `--json` makes a database.
- Without `--json`, an error is `tsune: ` and the message. If a message of the control plane has more
  lines, each later line starts with two spaces.
- A terminal and a pipe get the same text. `tsune setup show` and `tsune setup diff` are different: a
  pipe gets the exact bytes of a file, and a terminal gets control characters as text.
- Text from a job, an agent or the control plane cannot control your terminal. In an answer, a control
  character becomes a space. In an error, it becomes text, such as `\x1b`.

## JSON

- An answer is one JSON object, with an indent of 2 spaces.
- The answer of the control plane has the fields of the [run API](run-api.md). So `tsune reload --json`
  prints a `ReloadResponse`. A 64-bit number is a string, and a time is in RFC 3339.
- An empty list is `[]`, and a value that is zero or false is there too. A field with no value is not
  there.
- A control character is an escape, such as `\u001b`, so a program reads the exact text.
- An error is one object on the last line of stderr, with `code`, `message` and `exitCode`. Warnings and
  progress can come before it, as text.
- After an error, stdout is empty. `tsune setup` is different: when the factory does not load, it prints
  the answer with its `problems` and also the error.

A new version of Tsune can add a field or a value. Ignore a field that you do not know. Without `--json`, a
state that the program does not know is `unknown` with its number.

These commands have an answer of their own:

| Command | Fields |
| --- | --- |
| `eval start --dry-run` | `folder`, and the numbers `pipelines`, `agents` and `skillFiles` |
| `blame` | [The fields of `blame`](blame.md#flags) |
| `setup` | [The fields of `setup`](factory.md#setup-commands) |

## Flags

| Flag | Commands | Meaning |
| --- | --- | --- |
| `--json` | Each one with Yes in the table | Print the answer and an error as JSON |
| `--url` | `reload`, `eval`, `blame` | The URL of the control plane |
| `--token` | `reload`, `eval`, `blame` | The token for the control plane |
| `--config` | Each one that reads `config.yaml` or `runner.yaml`, or that finds the control plane itself | The settings file. Its directory takes the place of [`~/.tsune`](configuration.md#set-up-the-configuration-directory) |

**Caution:** Set `TSUNE_TOKEN` in place of `--token`. The list of processes shows a token on the command
line to other users of the machine.

## Limits

- `tsune start`, `tsune runner` and `tsune eval start` hide their environment from other processes. They
  refuse an environment of more than 64 KiB. Start them with fewer variables.
- `tsune eval report --wait` and `tsune eval compare --wait` ask again after each error with exit code 5,
  when they got a report before. After 10 minutes with no report, they exit with 5. Each report starts the
  10 minutes again, so a wait on an eval that runs has no time limit.
