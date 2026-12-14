# internal/harness

Agent files, and the command and output formatter of each harness: Claude Code, Codex, Pi and agy,
and the Agent Client Protocol (ACP) client that runs Claude Code through its adapter and any other
agent that speaks ACP.

## Owns

- `internal/harness`: parsing `factory/agents/<name>.md`, each harness's command line, the
  formatters that turn its stream into readable lines, and `usage.json` (`UsageFile`).
- `specs` in `harness.go`: one `Spec` per harness an agent file may name, with its title and its
  command line, or `CommandRequired` for `acp`. `ParseAgent`, `ValidateOverride` (which
  `Agent.Override`, the factory and job and automation requests call), `Names` and every start
  line read it. `ValidateRunnerHarness` checks a name a runner may offer, for `runner.yaml`'s
  `acp:` and `docker.harnesses` and the Docker probe.
- `acp.go`: the ACP client. An `acp` agent's file gives its program and arguments in `command:`,
  and `Agent.Run` always runs it through the client. `acpAdapters` lists the native harnesses
  that have an adapter (Claude Code's is `claude-agent-acp`); `Agent.Run` runs one through it when
  the adapter is on PATH and the agent file sets no `command:`, and through the harness's command
  line otherwise. That adapter is pointed at the harness's program on PATH (`executableEnv`), so
  the program the runner was matched for is the one that runs.

## Invariants

- It is in the shared kernel, used by the control plane and runners alike, and imports only the
  shared kernel (`TestImportsFollowTheDependencyRule`).
- `Agent.Run` is the one way to run an agent. Through ACP or the command line, it writes the
  same kind of lines and the same `usage.json`, so the `harness:` key means the same either way.
  The ACP client allows each permission request once, always only when the agent offers nothing
  else, and never rejects one, since an always rule is saved to the workspace's settings, where a
  commit could pick it up. It picks no mode and never calls `authenticate`.
- The ACP client takes what any agent may leave out (`acp_test.go`, one scenario each): no model
  option, no usage, no cost, only some permission options, a need for the client's files, a
  sign-in. Tokens come only from the prompt's answer and the cost only from `usage_update`, and a
  turn whose task was sent and that reported no cost sets `CostUnknown`, so it never reads as free.
  It refuses `fs/*` and `terminal/*` and names them in a failed turn's error. When the step's
  context ends it sends `session/cancel`, and kills the agent `acpExitWait` later. Its sends hold
  a lock, since the cancel comes from another goroutine.
- Claude Code loads only the runner's own settings (`--setting-sources user` on its command
  line, `settingSources` through ACP), never a workspace's `.claude/` or `.mcp.json`, which can
  start hooks and MCP servers (`TestEachHarnessBuildsItsCommand`,
  `TestAgentRunsAClaudeTurnThroughACP`). The command line still loads the workspace's
  `CLAUDE.md`, but through ACP the SDK loads it only with project settings, so it does not. The
  factory's rules tell every agent to follow the repository's `CLAUDE.md` and `AGENTS.md`.
- A native harness's program has the harness's name. Local runners find harnesses with
  `Installed`, Docker runners probe their image with `Names()`, and the control plane matches runs
  to runners by these names. An `acp` agent's harness is `acp:<program>`, the base name of its
  program (`ACPHarness`), which a runner offers only for the programs `runner.yaml`'s `acp:` lists.
  A new native harness goes in `specs`. No `acp` agent's name goes in this package's code: the
  factory names the program.
- Claude Code runs with `CLAUDE_CODE_PRINT_BG_WAIT_CEILING_MS=0` (`claudeEnv`), on its command
  line and through its adapter, so the step's timeouts bound its background work
  (`TestEachHarnessBuildsItsCommand`). Its agent cannot call `ScheduleWakeup` or `CronCreate`
  (`claudeDisallowed`, the same both ways): a pending wake-up holds a finished run open, printing
  nothing, until the step's `idle_timeout` stops it. The formatter follows its tasks (`claude_tasks.go`): a
  background subagent or workflow that was stopped, by anyone but the agent's own `TaskStop`,
  or never ended is in `Usage.Unfinished`, and `run` turns a 0 exit into 1 for it, with a
  `Stopped: …` line (`TestRunFailsAClaudeTurnWhoseBackgroundWorkWasStopped`, on `testdata/`).
  A background command or monitor left over the same way gets a `  cut off: …` line and fails
  nothing (`TestRunNotesALeftoverBackgroundCommandWithoutFailing`): Claude Code hands its end
  to the agent in another turn, and it only checks or watches. Through ACP the
  client asks for the adapter's `async_task_*` updates, and names a background command still
  running at `end_turn` without failing the step.
- A formatter passes any line it does not know through unchanged
  (`TestFormatPassesOtherOutputThrough`), and `Run` keeps the agent's exit code, but for a 0
  with background work unfinished.
- The step log is the agent's transcript, and no raw harness stream leaves the runner. A stream
  holds tool input and output (file contents, command output, perhaps secrets) and outgrows the
  64 KiB a step keeps, so the formatter's lines are all Jidoka keeps of it. The job page's
  Transcript tab reads those lines (`internal/controlplane/web/src/transcript.ts`): the start
  line (`startLine`: the spec's title, or `<program> (ACP)`, then ` started`, then ` with <model>`
  when known), the agent's text, an action line per call (`ActionPrefix`, a verb, then what it
  acted on), `  failed…` under a call that failed, and the summary (`Finished …` or `Stopped …`,
  ending `, cost unknown` through ACP when the agent reported no cost). `step-log.ts` has
  `ActionPrefix` too, and `agents.ts`'s `harnessLabel` names each harness as its start line does.
  Change a line's shape in all of them together.
- `Run` adds to `usage.json` rather than replacing it, so a step that runs two agents reports
  both (`TestRunAddsUpEveryAgentInAStep`). `internal/runner` reads and removes it after the step, within its own 1 MiB bound, not the
  64 KiB of a control file.
- `usage.json` holds one `runnerv1.Agent` per agent in `Usage.Agents`. `Agent.Run` stamps its
  start and `recordEnd` its end, and the formatter reports its input tokens (cache tokens
  included), output tokens and tool calls, which `addUsage` puts on the step's last agent
  (`TestUsageFileHoldsEachAgentOfAStep`). A harness with no split leaves the tokens nil. Tool
  calls hold names, times and a failed flag, never a tool's input, output or error text, and stop
  at `runnerv1.MaxToolCalls` with the rest counted in `ToolsDropped`. `Agent.Run` records the
  caller's estimate of the agent's context tokens with its start, and nothing the agent reports
  changes it (`TestAgentRunsAClaudeTurnThroughACP`); `jidoka agent` measures it.
- Switching harness without naming a model clears the model and custom command, an `acp` agent's
  arguments included, and no override switches an agent to `acp`
  (`TestAgentOverrideAndMergeOverride`).

## Tests

- `go test ./internal/harness` (unit). The ACP tests run the test binary itself as a fake adapter
  (`TestMain`, `playACPAgent`), so they go through the real process and pipes.
- `JIDOKA_ACP_AGENTS='opencode acp,gemini --experimental-acp' go test -run '^TestACPAgents$' -v ./internal/e2e`
  (e2e, opt-in) runs each real agent on a small task and prints what holds and what it leaves
  out. Run it before a factory trusts a new agent.
- A test elsewhere that puts a fake `claude` on PATH also takes `claude-agent-acp` off it
  (`pathWithoutACP` in `internal/cli` and `internal/e2e`). Otherwise, on a machine with the
  adapter, the step runs the real Claude Code.
