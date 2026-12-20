# internal/harness

Agent files, and the command and output formatter of each harness: Claude Code, Codex, Pi and agy.
Also the Agent Client Protocol (ACP) client. It runs Claude Code through its adapter, and any other
agent that speaks ACP.

## Owns

- `internal/harness`: parsing `factory/agents/<name>.md`, each harness's command line, the
  formatters that turn its stream into readable lines, and `usage.json` (`UsageFile`).
- `specs` in `harness.go`: one `Spec` per harness that an agent file can name. `ParseAgent`,
  `ValidateOverride`, `Names` and every start line read it. It also says which efforts a harness
  takes and whether it takes an advisor. `ValidateRunnerHarness` checks a name that
  a runner can offer.
- `Override` in `override.go`: the harness, model, effort and advisor a pipeline, step, job or
  automation sets over an agent file. Every layer carries the struct, so none drops a field.
- `acp.go`: the ACP client. An `acp` agent's file gives its program in `command:`. `acpAdapters`
  lists the native harnesses that have an adapter (Claude Code's is `claude-agent-acp`).
  `Agent.Run` uses the adapter when it is on PATH and the agent file sets no `command:`.

## Invariants

- `Agent.Run` is the one way to run an agent. Through ACP or the command line, it writes the
  same kind of lines and the same `usage.json`, so the `harness:` key means the same either way.
- A native harness's program has the harness's name. Runners find and probe harnesses by these
  names, and the control plane matches runs to runners by them. An `acp` agent's harness is
  `acp:<program>` (`ACPHarness`). A new native harness goes in `specs`. No `acp` agent's name
  goes in this package's code: the factory names the program.
- `executableEnv` points an adapter at the harness's program on PATH. So the program that the
  runner was matched for is the one that runs.
- The ACP client allows each permission request once. It allows always only when the agent offers
  nothing else, and it never rejects a request. The reason: an always rule goes into the
  workspace's settings, where a commit could pick it up. The client picks no mode, never calls
  `authenticate`, and refuses `fs/*` and `terminal/*`.
- The ACP client takes what any agent can leave out (`acp_test.go`, one scenario each): no model
  option, no usage, no cost, only some permission options. A turn that reported no cost sets
  `CostUnknown`, so it never reads as free. When the step's context ends it sends
  `session/cancel`, then kills the agent `acpExitWait` later. Its sends hold a lock, since the
  cancel comes from another goroutine.
- Claude Code loads only the runner's own settings (`--setting-sources user` on its command
  line, `settingSources` through ACP). It never loads a workspace's `.claude/` or `.mcp.json`,
  which can start hooks and MCP servers (`TestEachHarnessBuildsItsCommand`,
  `TestAgentRunsAClaudeTurnThroughACP`). So through ACP it does not load the workspace's
  `CLAUDE.md`. The factory's rules tell every agent to follow it.
- Claude Code runs with `CLAUDE_CODE_PRINT_BG_WAIT_CEILING_MS=0` (`claudeEnv`) and cannot call
  `ScheduleWakeup` or `CronCreate` (`claudeDisallowed`). This is the same both ways. The reason:
  a pending wake-up holds a finished run open, printing nothing, until the step's
  `idle_timeout` stops it.
- `Usage.Unfinished` holds a background subagent or workflow that never ended, or that anyone
  but the agent's own `TaskStop` stopped. For it, `run` turns a 0 exit into 1
  (`claude_tasks.go`, `TestRunFailsAClaudeTurnWhoseBackgroundWorkWasStopped`). A background
  command or monitor left over the same way gets a `  cut off: …` line and fails nothing
  (`TestRunNotesALeftoverBackgroundCommandWithoutFailing`). Otherwise `Run` keeps the agent's
  exit code.
- A usage limit that stopped the agent goes in `Usage.UsageLimit`. `Run` then exits
  `runnerv1.ExitUsageLimit` (75), whatever the agent exited with, because `claude -p` can exit 0
  when its limit stops it (`usage_limit.go`). The limit comes from these sources:
  - Claude Code: a `rate_limit_event` that rejected a request with a reset ahead. A request on
    overage, or one that needs credits bought, does not count.
  - Codex and an ACP agent: the message that says so ("hit your … limit"). The limit ends at the
    time it names, in the runner's zone, or `limitProbe` from now when it names none.

  A tool call or a finished turn after the limit clears it (`usage_limit_test.go`). No other code
  reads a vendor's text.
- Each formatter calls its `Meter` with the agent's running usage as the stream reports it.
  Claude Code's formatter counts each message ID once. Under `JIDOKA_BUDGET`, `Run` cancels the
  agent once the step's spend passes the budget. It then prints `Stopped: over budget (…)` and
  exits nonzero. `Run` refuses to start an agent under a dollars-only budget when it cannot know
  the agent's cost (`budget_test.go`).
- A formatter passes any line it does not know through unchanged
  (`TestFormatPassesOtherOutputThrough`).
- The step log is the agent's transcript, and no raw harness stream leaves the runner. The
  reason: a stream holds tool input and output, perhaps secrets. The job page's Transcript tab
  parses the formatter's lines (`internal/controlplane/web/src/transcript.ts`, `step-log.ts`,
  and `harnessLabel` in `agents.ts`). It parses these lines:
  - the start line (`startLine`)
  - an action line per call (`ActionPrefix`)
  - `  failed…` under a call that failed
  - `  same failure|result N times: <tool>` under a call that made or grew a repeat
    (`RepeatLine`, `repeatLine` in `step-log.ts`)
  - the summary (`Finished …` or `Stopped …`)

  Change a line's shape in all of them together.
- Every formatter and the ACP client feed `toolLog` each call's input and result. `repeats.go`
  finds a call made with the same input that got the same result many times. That is 3 times
  when it failed, or 10 when it did not, other calls in between aside. It keeps SHA-256 hashes
  only. It reports the tool's name, the count and whether it failed, in the step log and in
  `runnerv1.Agent.Repeats` (`TestRepeatsHoldNoInputOrResult`). A call whose result the stream
  lacks counts towards nothing. So such a harness reports no repeat rather than none found
  (`TestEveryHarnessFindsRepeats`). Nothing stops a step for a repeat.
- A cost that the harness reported always stands. `recordEnd` prices only an agent that
  reported no cost and reported a split of its input and output tokens (`prices_test.go`). It
  takes the price from `Agent.Prices`, by the model that the harness reported and then by the
  model that the agent asked for. It prices the cached input at its own rate. With no price, the
  cost stays unknown.
- `Run` adds to `usage.json` rather than replacing it, so a step that runs two agents reports
  both (`TestRunAddsUpEveryAgentInAStep`, `TestUsageFileHoldsEachAgentOfAStep`). Tool calls hold
  names, times and a failed flag, never a tool's input, output or error text, and stop at
  `runnerv1.MaxToolCalls`. Nothing that the agent reports changes the caller's estimate of its
  context tokens.
- An effort or advisor that the agent's harness does not take is an error, and is never dropped.
  `ParseAgent` checks it, and so does `Agent.Override` once an override meets its agent. An `acp`
  agent names its efforts only once its session starts. So the turn checks them, after it sets the
  model, because the levels depend on the model (`TestAgentSetsItsEffortAndAdvisorThroughACP`).
- A switch of harness clears the model, effort and advisor that the override does not name. It
  also clears the custom command, an `acp` agent's arguments included. No override switches an
  agent to `acp` (`TestAgentOverrideAndMergeOverride`).

## Tests

- `go test ./internal/harness` (unit). The ACP tests run the test binary itself as a fake adapter
  (`TestMain`, `playACPAgent`), so they go through the real process and pipes.
- `JIDOKA_ACP_AGENTS='opencode acp,gemini --experimental-acp' go test -run '^TestACPAgents$' -v ./internal/e2e`
  (e2e, opt-in) runs each real agent on a small task and prints what holds and what it leaves
  out. Run it before a factory trusts a new agent.
- A test elsewhere that puts a fake `claude` on PATH also takes `claude-agent-acp` off it
  (`pathWithoutACP` in `internal/cli` and `internal/e2e`). Otherwise, on a machine with the
  adapter, the step runs the real Claude Code.
