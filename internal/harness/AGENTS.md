# internal/harness

This module reads agent files and holds the command and the output formatter of each harness:
Claude Code, Codex, Pi and agy. It also holds the Agent Client Protocol (ACP) client. The client
runs Claude Code through its adapter, and any other agent that speaks ACP.

## Owns

- **Agent files and commands.** `internal/harness` parses `factory/agents/<name>.md` and builds
  the command line of each harness. It owns the formatters that turn the stream of a harness into
  readable lines, and `usage.json` (`UsageFile`).
- **Harness specs.** `specs` in `harness.go` has one `Spec` for each harness that an agent file
  can name. `ParseAgent`, `ValidateOverride`, `Names` and every start line read it. A spec also
  says which efforts a harness takes and whether it takes an advisor. `ValidateRunnerHarness`
  checks a name that a runner can offer.
- **Overrides.** `Override` in `override.go` is the harness, model, effort and advisor that a
  pipeline, step, job or automation sets over an agent file. Every layer carries the struct, so
  no layer drops a field.
- **The ACP client.** `acp.go` is the client. The file of an `acp` agent gives its program in
  `command:`. `acpAdapters` lists the native harnesses that have an adapter (the adapter of Claude
  Code is `claude-agent-acp`). `Agent.Run` uses the adapter when it is on PATH and the agent file
  sets no `command:`.

## Invariants

### One way to run an agent

- `Agent.Run` is the one way to run an agent. Through ACP or the command line, it writes the same
  kind of lines and the same `usage.json`. The `harness:` key therefore means the same thing
  either way.
- The program of a native harness has the name of the harness. Runners find and probe harnesses
  by these names, and the control plane matches runs to runners by them.
- The harness of an `acp` agent is `acp:<program>` (`ACPHarness`). A new native harness goes in
  `specs`. No name of an `acp` agent goes in the code of this package, because the factory names
  the program.
- `executableEnv` points an adapter at the program of the harness on PATH. The program that the
  runner was matched for is therefore the one that runs.

### The ACP client

- The ACP client allows each permission request once. It allows always only when the agent
  offers nothing else, and it never rejects a request. The reason is that an always rule goes
  into the settings of the workspace, where a commit could pick it up.
- The client picks no mode, never calls `authenticate`, and refuses `fs/*` and `terminal/*`.
- The client accepts what any agent can leave out: no model option, no usage, no cost, and only
  some permission options (`acp_test.go`, one scenario each).
- A turn that reported no cost sets `CostUnknown`, so the turn never reads as free.
- When the context of the step ends, the client sends `session/cancel`. It kills the agent
  `acpExitWait` later. Its sends hold a lock, because the cancel comes from another goroutine.

### Claude Code

- Claude Code loads only the runner's own settings: `--setting-sources user` on its command
  line, and `settingSources` through ACP. It never loads the `.claude/` or `.mcp.json` of a
  workspace, because they can start hooks and MCP servers (`TestEachHarnessBuildsItsCommand`,
  `TestAgentRunsAClaudeTurnThroughACP`).
- Through ACP, Claude Code therefore does not load the `CLAUDE.md` of the workspace. The rules of
  the factory tell every agent to follow it.
- Claude Code runs with `CLAUDE_CODE_PRINT_BG_WAIT_CEILING_MS=0` (`claudeEnv`), and it cannot call
  `ScheduleWakeup` or `CronCreate` (`claudeDisallowed`). This is the same both ways. The reason
  is that a pending wake-up holds a finished run open, with no output, until the `idle_timeout`
  of the step stops it.

### Exit codes and usage limits

- `Usage.Unfinished` holds a background subagent or workflow that never ended. It also holds one
  that something other than the agent's own `TaskStop` stopped. For such work, `run` turns an
  exit of 0 into 1 (`claude_tasks.go`, `TestRunFailsAClaudeTurnWhoseBackgroundWorkWasStopped`).
- A background command or monitor that is left over in the same way gets a `  cut off: …` line
  and fails nothing (`TestRunNotesALeftoverBackgroundCommandWithoutFailing`). Otherwise `Run`
  keeps the exit code of the agent.
- A usage limit that stopped the agent goes in `Usage.UsageLimit`. `Run` then exits
  `runnerv1.ExitUsageLimit` (75), whatever the agent exited with. The reason is that `claude -p`
  can exit 0 when its limit stops it (`usage_limit.go`).
- A tool call or a finished turn after the limit clears it (`usage_limit_test.go`). No other code
  reads the text of a vendor.

The usage limit comes from these sources:

| Harness | What sets the limit | When the limit ends |
| --- | --- | --- |
| Claude Code | A `rate_limit_event` that rejected a request with a reset ahead. A request on overage, or one that needs credits bought, does not count. | At the reset |
| Codex, and an ACP agent | The message that says so ("hit your … limit") | At the time that the message names, in the zone of the runner, or `limitProbe` from now when it names none |

### Budgets and cost

- Each formatter calls its `Meter` with the running usage of the agent, as the stream reports it.
  The formatter of Claude Code counts each message ID once.
- Under `JIDOKA_BUDGET`, `Run` cancels the agent once the spend of the step passes the budget. It
  then prints `Stopped: over budget (…)` and exits nonzero.
- `Run` refuses to start an agent under a budget that has only a dollar cap, when it cannot
  know the cost of the agent (`budget_test.go`).
- A cost that the harness reported always stands. `recordEnd` prices only an agent that reported
  no cost and reported a split of its input and output tokens (`prices_test.go`).
- `recordEnd` takes the price from `Agent.Prices`, first by the model that the harness reported
  and then by the model that the agent asked for. It prices the cached input at its own rate.
  With no price, the cost stays unknown.
- `Run` adds to `usage.json` and does not replace it, so a step that runs two agents reports both
  (`TestRunAddsUpEveryAgentInAStep`, `TestUsageFileHoldsEachAgentOfAStep`).
- Tool calls in `usage.json` hold names, times and a failed flag. They never hold the input,
  output or error text of a tool, and they stop at `runnerv1.MaxToolCalls`.
- Nothing that the agent reports changes the estimate of its context tokens that the caller
  makes.

### The step log

- The step log is the transcript of the agent, and no raw stream of a harness leaves the runner.
  The reason is that a stream holds tool input and output, which can hold secrets.
- A formatter passes any line that it does not know through unchanged
  (`TestFormatPassesOtherOutputThrough`).
- The Transcript tab of the job page parses the lines of the formatter
  (`internal/controlplane/web/src/transcript.ts`, `step-log.ts`, and `harnessLabel` in
  `agents.ts`). If you change the shape of a line, change it in all of these places together.

The Transcript tab parses these lines:

- the start line (`startLine`)
- an action line for each call (`ActionPrefix`)
- `  failed…` under a call that failed
- `  same failure|result N times: <tool>` under a call that made or grew a repeat (`RepeatLine`,
  `repeatLine` in `step-log.ts`)
- the summary (`Finished …` or `Stopped …`)

### Repeats

- Every formatter and the ACP client feed `toolLog` the input and the result of each call.
- `repeats.go` finds a call that was made many times with the same input and got the same
  result. That is 3 times when it failed, or 10 times when it did not, with other calls in
  between left aside.
- `repeats.go` keeps SHA-256 hashes only. It reports the name of the tool, the count and whether
  it failed. It reports them in the step log and in `runnerv1.Agent.Repeats`
  (`TestRepeatsHoldNoInputOrResult`).
- A call whose result the stream lacks counts towards nothing. Such a harness therefore reports
  no repeat, which is not the same as none found (`TestEveryHarnessFindsRepeats`).
- Nothing stops a step for a repeat.

### Efforts, advisors and overrides

- An effort or an advisor that the harness of the agent does not take is an error. It is never
  dropped. `ParseAgent` checks it, and so does `Agent.Override` once an override meets its agent.
- An `acp` agent names its efforts only once its session starts. The turn therefore checks them,
  after it sets the model, because the levels depend on the model
  (`TestAgentSetsItsEffortAndAdvisorThroughACP`).
- A switch of harness clears the model, effort and advisor that the override does not name. It
  also clears the custom command, with the arguments of an `acp` agent. No override switches an
  agent to `acp` (`TestAgentOverrideAndMergeOverride`).

## Tests

- `go test ./internal/harness` (unit). The ACP tests run the test binary itself as a fake adapter
  (`TestMain`, `playACPAgent`), so they go through the real process and pipes.
- `JIDOKA_ACP_AGENTS='opencode acp,gemini --experimental-acp' go test -run '^TestACPAgents$' -v ./internal/e2e`
  (e2e, opt-in) runs each real agent on a small task. It prints what holds and what the agent
  leaves out. Run it before a factory trusts a new agent.
- A test in another module that puts a fake `claude` on PATH also takes `claude-agent-acp` off it
  (`pathWithoutACP` in `internal/cli` and `internal/e2e`). Otherwise, on a machine with the
  adapter, the step runs the real Claude Code.
