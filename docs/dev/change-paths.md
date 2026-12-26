# Change paths

Six changes touch many files: a job field, an option of an agent, a setting, a harness, a merge rule
and the API. This page lists the files of each, in the order that works best. Skip a line that your change
does not need. After each path, run `just check` and [the formal checks](setup.md#formal-checks) that
cover the files.

## Add a job field

First decide how the field changes. A field that is **set at creation**, such as `fork_of`, never
changes. A **lifecycle** field, such as `awaits_merge`, changes when `jobs.Decide` takes an event.

### Store it

1. Add a migration with the same name to `internal/database/migrations/sqlite` and
   `internal/database/migrations/postgres`.
2. Change `internal/jobs/store/queries/shared.sql`. A field that is set at creation goes in `InsertJob`,
   and a lifecycle field goes in `SaveJob`.
3. Run `just generate`.
4. Add a field that is set at creation to `Job` in `internal/jobs/record/job.go`. Change
   `internal/jobs/store/job.go`: `toJob`, which reads the row, and for a lifecycle field also the
   function that fills `SaveJobParams`.

### Set it at creation

1. Add the field to `NewJob` in `internal/jobs/record/job.go`. Put it in the insert and in the
   `Created` event in `internal/jobs/store/intake.go`.
2. Set it at each place in `internal/sources` that makes a `NewJob`. These are `Run` in `run.go`,
   `eval.go`, `schedule.go`, and `Assign` in `intake.go` for a job from an issue. No test fails for a
   place that you miss.
3. Check a value from a caller in `Run` and `Assign`, and return `invalid(...)`. A plain error from the
   store reaches the caller as `internal`.
4. Decide if a fork and an eval job copy the field. Set it in `fork.go` and `eval.go`, and add it to the
   lists in [the run API](../run-api.md) and [Evals](../evals.md).
5. Run the check `outbox-delivery`, because it covers `CreateJob` and `shared.sql`.

### Change it in the lifecycle

1. Add the field to `Job` in `internal/jobs/job.go`.
2. Change `decide.go`. If an event brings the value, add it to `events.go`. Then fill it where the event
   starts, such as in `internal/engine`.
3. Clear the field in each state where it has no meaning. A field that stays set is the usual fault.
4. Change `log.go`, so that the event log records what the column overwrites.
5. Add a state to `decide_test.go`. Rewrite `testdata/decide.golden` with
   `go test ./internal/jobs -update`, and read the diff.
6. Say in `wellFormed` in `search_test.go` which jobs can have the field.
7. Update `.tsune/verify/jobs-decide`: the property in `SKILL.md`, `sync_commit`, and a mutant that
   breaks the property.

### Record it

1. Add the field to its event in `api/events/v1/events.go`. An optional field keeps the version of the
   event.
2. Set it in `internal/jobs/store/every_event_test.go`, which writes and reads every event.

### Show it

Do this only if a caller must see the field:

1. Add it to `api/tsune/v1/jobs.proto`, and run `just generate`.
2. Fill it in `jobMessage` in `internal/controlplane/jobs_api.go`. If a caller can set it, also read it
   from the request there.
3. Show it in `web/src/features/job/`, such as in `facts.tsx`. Add it to a fixture in
   `web/e2e/fixtures/`.
4. If a person can set it, add it to the New job form in `web/src`: `shared/new-job.ts`,
   `components/new-job/` and `features/new-job/`. `draftFrom` in `features/new-job/draft.ts` copies the
   fields for **Start one like this**, and drops a field that it does not name.
5. If a change of the field makes another read stale, add that read to `web/src/api/live.ts`.
6. If `tsune blame` shows it, change `internal/cli/blame.go`.
7. Document it in `docs/run-api.md`.

### Give it to a step

Do this only if a step must read the field:

1. Add it to `RunRequest` in `api/runner/v1/request.go`. Set it in `wire_test.go`, and rewrite the golden
   files with `go test ./api/runner/v1 -update`.
2. Fill it in `internal/engine/assign.go`.
3. Name its environment variable in `internal/step/contract/environment.go`, and set it in
   `internal/runner/workspace.go`.
4. Use it in the command in `internal/cli`, or the script in `examples/factory/scripts/`, that needs it.
5. Document it in `docs/runner-protocol.md` and `docs/step-reference.md`.

If the field brings a new word, add the word to `GLOSSARY.md`.

## Add an option of an agent

A person can set an [option of an agent](../../GLOSSARY.md), such as the effort, on an
agent, a pipeline, a step, an automation and a job. One type holds the options, so these places need no
change of their own.

1. Add the field to `AgentOptions`, `ReportedOptions` and `EachOption` in `api/runner/v1/agent_options.go`.
2. In `internal/step/contract/agent_options.go`, add it to `AgentOptionChanges` with its two functions and
   to `agentFile`, and check its value. `TestEachOptionIsInEachList` finds a list that you miss.
3. If only some harnesses take it, say so in `internal/step/contract/harness.go`, and in `Harness` in
   `api/tsune/v1/runners.proto` and `internal/controlplane/runners_api.go`.
4. Give it to each harness program in `internal/harness`.
5. Add it to `api/tsune/v1/agent_options.proto`, run `just generate`, and change
   `internal/controlplane/agent_options.go`.
6. In `web/src`, add it to `shared/agent-options.ts` and `components/agent-option-fields.tsx`. If only
   some harnesses take it, add that rule to `shared/harnesses.ts`.
7. Document it in `docs/agents-and-skills.md`, `docs/pipelines.md`, `docs/automations.md`,
   `docs/run-api.md` and `docs/step-reference.md`.

Three places show only some of the options. Decide if the new one belongs there:

- the composer of Home, in `web/src/features/home/composer.tsx`
- the comparison of jobs, in `web/src/features/job/compared.tsx`
- `tsune blame`, in `internal/cli/blame.go`

## Add a setting

1. Add the type, the default and the check to `internal/config/config.go`. For a runner, add them to the
   `settings.go` of `internal/agentrunner`, `dockerrunner` or `kuberunner`. A secret comes from the
   environment or a file, so its field is `yaml:"-"`.
2. Add it to `examples/config.yaml` or `examples/runner.yaml`, and to `docs/configuration.md`.
3. Decide if `tsune reload` can apply it. `internal/controlplane/reload.go` lists each live setting in
   `diffReload` and each other one in `restartSettingsDiff`. If it needs a restart, add it to
   [the one list](../configuration.md#settings-that-need-a-restart).
4. Use it. `internal/controlplane` builds the modules and gives them their settings.

For a runner, a rule for what a step may hold goes in `completeSteps` of `internal/agentrunner/settings.go`. If
the rule changes a field in place, clone that field in `copied`, in the same file.

If a new setting can name a file with a secret, add it to `protectedPaths` in `internal/agentrunner/protected.go`.
A test fails until you decide this for each new setting.

A setting of a project also needs these files, because an admin can change it in the web app:

- `internal/factory/projects.go`, which has the type and the check, with its queries and a migration
- `api/tsune/v1/setup.proto`, and `setup_api.go` and `project_*.go` in `internal/controlplane`
- `web/src/features/settings/projects.tsx`

## Add a harness

An agent that speaks the Agent Client Protocol needs no code. A factory names it with `harness: acp` and
`command:` ([Agents and skills](../agents-and-skills.md)). For a harness that Tsune knows by name:

1. Add `internal/harness/<name>.go`. `Command` makes the arguments, and `Format` reads the output and
   reports the use of tokens.
2. Add it to `harnesses` in `internal/step/contract/harness.go`, in the order of the names, and to `specs`
   in `internal/harness/harness.go`. Its name is also the name of its program. The forms of the web app
   read the first list from `ListRunners`.
3. Load only the runner's own settings of the harness
   ([What the runner does not trust](security.md#what-the-runner-does-not-trust)).
4. If its login is a plain file, add the file to `loginFiles` in `internal/runner/seed.go`. If it reads
   no key from the environment, see how `codexlogin.go` writes a login.
5. Add its provider to `providers` in `internal/traces/build.go`.
6. In `web/src`, add its logo to `components/harness-mark.tsx` and show it in
   `features/gallery/gallery.tsx`. Without a logo, the web app shows a generic icon.
7. Install it in `deploy/docker/Dockerfile`, `deploy/kubernetes/agent-clis/package.json` with its lock,
   and `scripts/setup-vm.sh`.
8. Document it in `agents-and-skills.md`, `runners.md`, `credentials.md`, `budgets.md` and
   `configuration.md` in `docs/`.

Take the test data for `Format` from a real run of the harness, a failed one included.

## Change a merge rule

`ship.Blocker` is the one rule for a merge that Tsune does by itself. Several callers ask it, so a
rule that you add to one caller only leaves a way around it. The code that reads the files of the merge
gate and the review is in `internal/step/contract`.

1. Change the rule in `internal/ship`. `Blocker` is in `merge.go`, and it judges what `gate.go`,
   `review.go` and `watch.go` say. `tripwire.go` has the paths that always need a person.
2. If the rule changes which decision and risk allow a merge, change `MergeGateAllows` in
   `api/runner/v1/merge.go`. The step, the control plane and Insights share it.
3. Look at each caller in `internal/engine`: `pulls.go`, `merge_gate.go`, `merge_order.go`, and
   `Complete` in `engine.go`.
4. Look at a person's merge in `internal/engine/person_merge.go`. A person can overrule Tsune's
   judgment, but never the rules of the forge.
5. If a factory can set the rule, change `MergePolicy` in `internal/factory/merge.go`.
6. Add the case to `merge_rule_test.go` in `internal/ship` and in `internal/engine`. These tests search
   histories of a pull request against the real code.
7. Update `.tsune/verify/merge-rule`: `SKILL.md`, `sync_commit` and a mutant. Then run
   `just verify-mutants merge-rule`.
8. Document the rule in `docs/merging.md`.

Judge a pull request at one head, and merge that head only. An answer about an older head merges nothing.

## Add a command

1. Add the command in `internal/cli`. For a group of commands, use `newGroup`, which refuses a wrong name.
2. If it calls the control plane, take its flags from `serverFlags`, connect with `dialControlPlane`, and
   make each client with `newClient`. The client sends the token and gives each error its exit code.
3. If it has an answer, add `--json` with `addJSONFlag` and print with `printAnswer`. Put each text from the
   control plane through `termtext.OneLine`. The words for a job are in `internal/jobwords`, which
   knows no terminal, so that the terminal interface says the same.
4. Give each error its kind from `internal/cli/failure.go`. For wrong use that the command finds after it
   starts, such as a bad value, return `wrongUse`. With `--json`, any other error with no kind exits with 1.
5. Read a long text, such as a prompt, with `textSource` in `command_text.go`. If the command deletes something,
   ask with `confirmation` in `confirm.go`, which adds `--yes`.
6. Add the command to `commandCases` in `internal/cli/command_cases_test.go`. If it has no `--json`, give the
   reason in `withoutJSON` in `command_rules_test.go`.
7. Add its row to [Commands](../commands.md).

Do not give a command a `PersistentPreRun`. It replaces the one in `root.go`, which checks `--config` and
marks the start of the command. If a hint names a command, add `configFlag`, so that the command works on the
same configuration.

The kinds in `failure.go` and the table of [exit codes](../commands.md#exit-codes) must say the same. Only
`kindOfAnswer` gives a code of the API its meaning. The rest of Tsune knows no exit code of a command.

## Change the API

A server and its clients can come from different versions of Tsune. `tsune project`, `tsune job`,
`tsune reload`, `tsune blame` and `tsune eval` ask the server for its [API revision](../../GLOSSARY.md) before they do their
work. If one side is too old, the command stops and names the side to update.

1. Change the `.proto` file and generate the code, as [Set up and contribute](setup.md#change-the-api) says.
   Then change the code that answers, in `internal/controlplane`.
2. Add one entry to `changes` in `api/tsune/revision/revision.go`, with the next number as its key.
3. If the change breaks one side, raise a number as the table says. Use each row that fits.
4. Change the clients in `internal/cli` and `web/src`.
5. Document it in `docs/run-api.md`.

The last key of `changes` is the API revision. A pull request that only adds to the API adds an entry
too. A command can then name the revision that it needs. A pull request that does not change the API adds
no entry.

In the table, a command is one that asks for the revision. An older command is one from a version of Tsune
before the change. Nobody else has a promise from these numbers.

| The change | What to raise |
| --- | --- |
| Adds a method, a field or a value | Nothing |
| Breaks no older command, such as another name for a method that only the web app calls | Nothing |
| Breaks an older command, such as a field that is now required, or another name for a method that the command calls | `oldestClient`, to the new revision |
| Makes one command need something newer, such as a new method or a new name | Nothing in `revision.go`. The command gives `Check` its own `OldestAccepted`: the revision that added what it needs |
| Makes each command need something newer | `oldestServer`, to the revision that added it |

So a command that needs a newer server refuses an older one, and the other commands still work with it.
The command gives its number to `dialControlPlane` in `internal/cli/controlplane_client.go`, as `tsune job`
does. A command that needs nothing newer gives `anyRevision`.

These rules keep the numbers true:

- **Never lower a number or remove an entry.** A revert of a change is a change too. Keep the old entry,
  and add a new one.
- **One number has one change.** If another pull request took your number, take the next one. Then
  correct each oldest revision that you raised.
- **The answer of `GetServer` stays readable.** Never change its package, its service, its name or its
  access. Never change the name, the number, the type or the meaning of a field in the answer. You can
  add a field.

The check does not cover these:

- **`tsune forge token` and `tsune forge credential`.** Git runs them often, so they do not ask. After a
  change that breaks `CreateReadToken`, an older command fails and does not say which side to update.
  Name this in the pull request, because a person must update both sides together.
- **The web app.** It comes with its server.
- **The runner protocol.** [The control plane, its runners and the runner images ship
  together](../runner-protocol.md). A mix of an old and a new one can be unsafe or lose work. For such a
  change, raise the number in `ServicePath`, and put the old path in `ReplacedServicePath`. A runner
  image uses no such path. So also rename the key of `RunRequest.Steps`, and then an older image runs no
  step.
