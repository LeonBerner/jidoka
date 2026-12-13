# Test data

- `claude-background-stopped.jsonl` and `claude-background-completed.jsonl` are Claude Code
  `--print --verbose --output-format stream-json` streams of an agent that starts a background
  subagent and ends its turn. In the first, Claude Code stops the subagent at its wait ceiling
  after the last `result`; in the second, the subagent completes and the agent takes one more
  turn. They follow the event types of Claude Code 2.1.341 (`SDKTaskStartedMessage`,
  `SDKTaskUpdatedMessage` and `SDKTaskNotificationMessage` in `@anthropic-ai/claude-agent-sdk`
  0.3.303's `sdk.d.ts`), but were written by hand: Claude Code was not signed in where they were
  made, so no real run could be recorded. Replace them with a redacted recording from
  `CLAUDE_CODE_PRINT_BG_WAIT_CEILING_MS=5000 claude -p …` when one can be made, and note its
  version here.
