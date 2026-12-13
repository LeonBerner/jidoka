# Claude Code streams

`claude-background-*.jsonl` are `claude --print --verbose --output-format stream-json` streams of a
turn that starts a background subagent and ends before the subagent does. In
`claude-background-stopped.jsonl` Claude Code stops the subagent once it has waited the longest
`CLAUDE_CODE_PRINT_BG_WAIT_CEILING_MS` allows, and exits 0. In `claude-background-completed.jsonl`
the subagent finishes, and the agent takes one more turn with its report, so the stream has two
`result` events.

They are written by hand, not recorded: the Claude Code on the machine that wrote them, 2.1.341,
was not signed in. Their events follow `SDKTaskStartedMessage`, `SDKTaskUpdatedMessage` and
`SDKTaskNotificationMessage` in `@anthropic-ai/claude-agent-sdk` 0.3.346's `sdk.d.ts`, and the
order the [headless docs](https://code.claude.com/docs/en/headless#background-tasks-at-exit)
describe. Replace them with a recorded stream when one is at hand: run `claude -p` as above with
`CLAUDE_CODE_PRINT_BG_WAIT_CEILING_MS=5000` and a prompt that starts a background subagent that
sleeps, then ends its turn, and redact the session's ids and paths.
