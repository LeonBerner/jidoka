# Test streams

- `claude-background-*.jsonl` are Claude Code `--print --verbose --output-format stream-json`
  streams in which the agent starts a background subagent and ends its turn. In
  `claude-background-stopped.jsonl`, Claude Code stops the subagent after the last `result`, as it
  does at `CLAUDE_CODE_PRINT_BG_WAIT_CEILING_MS`. In `claude-background-completed.jsonl`, the
  subagent ends `completed` and Claude takes one more turn, so the stream has two `result`s.

  They are not recordings. Claude Code 2.1.341 was installed where they were written, but it was
  not signed in, so it could not run a turn. Each event follows its type in
  `@anthropic-ai/claude-agent-sdk` 0.3.346's `sdk.d.ts` (`SDKTaskStartedMessage`,
  `SDKTaskNotificationMessage`), with ids and paths made up. Replace them with a recorded stream
  when one can be made: run `claude -p` with `CLAUDE_CODE_PRINT_BG_WAIT_CEILING_MS=5000` and a
  prompt that starts a background subagent that sleeps, then ends its turn.
