# Claude Code streams with background work

`claude --print --verbose --output-format stream-json` streams that start background subagents,
for the formatter's tests (`claude_test.go`).

- `claude-background-stopped.jsonl`: a background subagent that Claude Code stopped after the last
  turn, as it does at `CLAUDE_CODE_PRINT_BG_WAIT_CEILING_MS`. Claude Code still exits 0.
- `claude-background-completed.jsonl`: two background subagents, one that failed and one that
  completed, before the last of two `result` events.

These are not recorded. The Claude Code on the machine that wrote them (2.1.341) was not signed in,
so they are written by hand from the event shapes that binary documents: `task_started` with
`is_backgrounded`, `task_updated` whose `patch.status` is `killed` and `task_notification` whose
`status` is `completed`, `failed` or `stopped`. The order of the stop's events against the last
`result` is not confirmed. Replace them with a redacted recording when one is made: run
`CLAUDE_CODE_PRINT_BG_WAIT_CEILING_MS=5000 claude -p --verbose --output-format stream-json` on a
prompt that starts a background subagent which sleeps, then ends its turn, and note the version
here.
