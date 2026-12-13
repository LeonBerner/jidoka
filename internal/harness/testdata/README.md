# Claude Code streams

Real `claude --print --verbose --output-format stream-json` output, recorded with Claude Code
2.1.341 (the `claude_code_version` of each file's `init` line) against a local stand-in for the
Anthropic API that scripted the model's replies. Paths are redacted to `/work`, `/home/runner`
and `/tmp/claude-1000`.

- `claude-background-stopped.jsonl`: the agent starts a background subagent whose command sleeps
  for 60 seconds, then ends its turn. With `CLAUDE_CODE_PRINT_BG_WAIT_CEILING_MS=5000`, Claude Code
  stops the subagent 5 seconds later (`task_notification` with `status: "stopped"`, before the
  `result`), stops the subagent's command after the `result`, writes `Background tasks still
  running 5s after the last turn (subagent "Sleep a while"); stopping them.` to stderr, and exits 0.
- `claude-background-completed.jsonl`: the same, with a command that sleeps for 3 seconds and a
  ceiling of 30 seconds. The subagent ends `completed`, Claude Code takes one more turn with its
  result, and the stream holds two `result` events.
- `claude-task-stop.jsonl`: the agent starts a background command, then stops it itself with
  `TaskStop`, which ends the task `stopped` too.
