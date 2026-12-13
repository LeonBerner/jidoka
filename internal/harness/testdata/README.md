# Claude Code stream fixtures

`claude-background-*.jsonl` are `claude --print --verbose --output-format stream-json` streams of
a turn that starts a background subagent and ends.

They were not recorded. The run that would record one (`claude -p` with
`CLAUDE_CODE_PRINT_BG_WAIT_CEILING_MS=5000` and a subagent that sleeps) had no credentials on the
machine that wrote them. They are built, with paths, ids and text made up, from:

- the event descriptions in the Claude Code 2.1.341 binary: `task_started` with `is_backgrounded`,
  `task_updated` whose `patch` carries `is_backgrounded` for a move to the background and a
  terminal `status` (`completed`, `failed`, `killed`), which Claude Code always sends at an end,
  and `task_notification`, which it can leave out;
- `SDKTaskNotificationMessage` in `@anthropic-ai/claude-agent-sdk`'s `sdk.d.ts`, whose `status`
  is `completed`, `failed` or `stopped`;
- how `@agentclientprotocol/claude-agent-acp` 0.94.0 reads the same events
  (`dist/acp-agent.js`, `dist/async-tasks.js`).

`claude-background-stopped.jsonl` is the stop at the background-wait ceiling: the last `result`,
then the subagent's `killed` patch and its `stopped` notification. Replace it with a recorded
stream when one can be made.
