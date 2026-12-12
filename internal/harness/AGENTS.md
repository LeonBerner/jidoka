# internal/harness

Agent files, and the command and output formatter of each harness: Claude Code, Codex, Pi and agy,
and the Agent Client Protocol (ACP) client that runs a harness through its adapter instead.

## Owns

- `internal/harness`: parsing `factory/agents/<name>.md`, each harness's command line, the
  formatters that turn its stream into readable lines, and `usage.json` (`UsageFile`).
- `acp.go`: the ACP client. `acpAdapters` lists the harnesses that have an adapter (Claude
  Code's is `claude-agent-acp`); `Agent.Run` runs one through it when the adapter is on PATH and
  the agent file sets no `command:`, and through the harness's command line otherwise. The
  adapter is pointed at the harness's program on PATH (`executableEnv`), so the program the
  runner was matched for is the one that runs.

## Invariants

- It is in the shared kernel, used by the control plane and runners alike, and imports only the
  shared kernel (`TestImportsFollowTheDependencyRule`).
- `Agent.Run` is the one way to run an agent. Through ACP or the command line, it writes the
  same kind of lines and the same `usage.json`, so the `harness:` key means the same either way.
  The ACP client approves each permission request once and never always, since an always rule
  is saved to the workspace's settings, where a commit could pick it up.
- Claude Code loads only the runner's own settings (`--setting-sources user` on its command
  line, `settingSources` through ACP), never a workspace's `.claude/` or `.mcp.json`, which can
  start hooks and MCP servers (`TestEachHarnessBuildsItsCommand`,
  `TestAgentRunsAClaudeTurnThroughACP`). The command line still loads the workspace's
  `CLAUDE.md`, but through ACP the SDK loads it only with project settings, so it does not. The
  factory's rules tell every agent to follow the repository's `CLAUDE.md` and `AGENTS.md`.
- A harness's program has the harness's name. Local runners find harnesses with `Installed`,
  Docker runners probe their image with `Names()`, and the control plane matches runs to runners
  by these names. A new harness goes in the `harnesses` map.
- A formatter passes any line it does not know through unchanged
  (`TestFormatPassesOtherOutputThrough`), and `Run` keeps the agent's exit code.
- The step log is the agent's transcript, and no raw harness stream leaves the runner. A stream
  holds tool input and output (file contents, command output, perhaps secrets) and outgrows the
  64 KiB a step keeps, so the formatter's lines are all Jidoka keeps of it. The job page's
  Transcript tab reads those lines (`internal/controlplane/web/src/transcript.ts`): the start
  line (`<harness> started`, then ` with <model>` when known), the agent's text, an action line
  per call (`ActionPrefix`, a verb, then what it acted on), `  failed…` under a call that failed,
  and the summary (`Finished …` or `Stopped …`). `step-log.ts` has `ActionPrefix` too. Change a
  line's shape in both places together.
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
- Switching harness without naming a model clears the model and custom command
  (`TestAgentOverrideAndMergeOverride`).

## Tests

- `go test ./internal/harness` (unit). The ACP tests run the test binary itself as a fake adapter
  (`TestMain`, `playACPAgent`), so they go through the real process and pipes.
- A test elsewhere that puts a fake `claude` on PATH also takes `claude-agent-acp` off it
  (`pathWithoutACP` in `internal/cli` and `internal/e2e`). Otherwise, on a machine with the
  adapter, the step runs the real Claude Code.
