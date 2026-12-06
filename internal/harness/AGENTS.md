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
  both (`TestRunAddsUpEveryAgentInAStep`). `internal/runner` reads and removes it after the step.
- Switching harness without naming a model clears the model and custom command
  (`TestAgentOverrideAndMergeOverride`).

## Tests

- `go test ./internal/harness` (unit)
