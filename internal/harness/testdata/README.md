# Claude Code streams

Claude Code's `--print --verbose --output-format stream-json` output, for the formatter's tests.
Each file's `init` event names the Claude Code version, in `claude_code_version`.

- `claude-background-stopped.jsonl`: the agent starts a background subagent that sleeps, then
  ends its turn. Claude Code stops the subagent once its wait after the last turn reaches
  `CLAUDE_CODE_PRINT_BG_WAIT_CEILING_MS`, and exits 0.
- `claude-background-completed.jsonl`: the background subagent ends after the agent's turn, and
  Claude Code takes one more turn with its result, so the stream holds two `result` events.

These were written by hand, not recorded: the machine they were written on had Claude Code
2.1.341 but no account signed in. Their events follow the shapes that version documents in its
binary (`task_started` with `is_backgrounded`, `task_updated` with a `patch`, and
`task_notification` with its `status`) and that `claude-agent-acp` 0.94.0 reads. The order of the
stop is an assumption: the last `result`, then the stop of the task. Replace a file with a
redacted recording when one can be made.
