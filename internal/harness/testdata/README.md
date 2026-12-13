# testdata

`claude-background-*.jsonl` are Claude Code `stream-json` streams of a turn that starts a
background subagent and ends while it runs: in `-stopped` Claude Code stops the subagent after
the last `result` (as at `CLAUDE_CODE_PRINT_BG_WAIT_CEILING_MS`), and in `-completed` the
subagent ends and Claude Code takes one more turn before the last `result`.

They are written by hand, not recorded. Claude Code 2.1.341 was not signed in where they were
made, so `claude -p` could not run a turn. The event shapes follow `SDKTaskStartedMessage` and
`SDKTaskNotificationMessage` of `@anthropic-ai/claude-agent-sdk` and the
[headless docs](https://code.claude.com/docs/en/headless#background-tasks-at-exit); the order of
the `stopped` notification and the last `result` is the one those docs imply. Replace them with
a redacted recording, and note its Claude Code version here, when one can be made.
