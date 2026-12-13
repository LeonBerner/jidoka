# Claude Code streams

`claude-background-*.jsonl` are Claude Code `--output-format stream-json --verbose` streams of a
turn that starts a background subagent and ends while it runs, for the formatter's tests.

- `claude-background-stopped.jsonl`: the subagent is still running after the last turn, and Claude
  Code stops it at its background-wait ceiling (`CLAUDE_CODE_PRINT_BG_WAIT_CEILING_MS`) and exits 0.
- `claude-background-completed.jsonl`: the subagent completes after the first result, and Claude
  Code takes one more turn with its outcome, so the stream holds two results.

They were written by hand, for Claude Code 2.1.341, not recorded: the machine that wrote them had
no signed-in Claude Code. The event shapes follow `SDKTaskStartedMessage`,
`SDKTaskUpdatedMessage` and `SDKTaskNotificationMessage` of `@anthropic-ai/claude-agent-sdk`, the
field notes in the 2.1.341 binary, and how `claude-agent-acp` 0.94.0 reads them. The order of the
stop's `task_notification` and the last `result` is a guess. Replace them with a recorded stream,
redacted, when one is at hand:

```sh
echo 'Start a background subagent that runs sleep 60, then end your turn.' |
  CLAUDE_CODE_PRINT_BG_WAIT_CEILING_MS=5000 claude --print --verbose --output-format stream-json
```
