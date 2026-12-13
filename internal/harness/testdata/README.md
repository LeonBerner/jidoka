# Test streams

`claude-background-*.jsonl` are Claude Code `--output-format stream-json --verbose` streams of a
turn that starts a background subagent and ends: in `stopped`, Claude Code stops the subagent
after the last `result`, as it does at `CLAUDE_CODE_PRINT_BG_WAIT_CEILING_MS`; in `completed`, the
subagent finishes and Claude Code takes one more turn.

They are not recordings. The session that wrote them could not sign Claude Code in, so they are
built from the shapes that Claude Code 2.1.341 and claude-agent-acp 0.94.0 describe:
`task_started` (`task_id`, `tool_use_id`, `description`, `task_type`, `is_backgrounded`),
`task_updated` (`patch.status` of `completed`, `failed` or `killed`; `patch.is_backgrounded`) and
`task_notification` (`status` of `completed`, `failed` or `stopped`). Paths, ids and prompts are
made up. Replace them with a redacted recording when one can be made:

```sh
CLAUDE_CODE_PRINT_BG_WAIT_CEILING_MS=5000 claude --print --verbose --output-format stream-json \
  --dangerously-skip-permissions --setting-sources user <<'PROMPT'
Use the Agent tool once with run_in_background true and the prompt "Run sleep 120, then reply
done." Then end your turn at once. Do not wait for the subagent.
PROMPT
```
