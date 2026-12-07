# internal/harness

Agent files, and the command and output formatter of each harness: Claude Code, Codex, Pi and agy.

## Owns

- `internal/harness`: parsing `factory/agents/<name>.md`, each harness's command line, the
  formatters that turn its stream into readable lines, and `usage.json` (`UsageFile`).

## Invariants

- It is in the shared kernel, used by the control plane and runners alike, and imports only the
  shared kernel (`TestImportsFollowTheDependencyRule`).
- A harness's program has the harness's name. Local runners find harnesses with `Installed`,
  Docker runners probe their image with `Names()`, and the control plane matches runs to runners
  by these names. A new harness goes in the `harnesses` map.
- A formatter passes any line it does not know through unchanged
  (`TestFormatPassesOtherOutputThrough`), and `Run` keeps the agent's exit code.
- Action lines start with `ActionPrefix`. The web app has the same constant in
  `internal/controlplane/web/src/step-log.ts`; change both together.
- `Run` adds to `usage.json` rather than replacing it, so a step that runs two agents reports
  both (`TestRunAddsUpEveryAgentInAStep`). `internal/runner` reads and removes it after the step, within its own 1 MiB bound, not the
  64 KiB of a control file.
- `usage.json` holds one `runnerv1.Agent` per agent in `Usage.Agents`. `RecordAgent` stamps its
  start and `Run` stamps its end, and the formatter reports its input tokens (cache tokens
  included), output tokens and tool calls, which `addUsage` puts on the step's last agent
  (`TestUsageFileHoldsEachAgentOfAStep`). A harness with no split leaves the tokens nil. Tool
  calls hold names, times and a failed flag, never a tool's input, output or error text, and stop
  at `runnerv1.MaxToolCalls` with the rest counted in `ToolsDropped`.
- Switching harness without naming a model clears the model and custom command
  (`TestAgentOverrideAndMergeOverride`).

## Tests

- `go test ./internal/harness` (unit)
