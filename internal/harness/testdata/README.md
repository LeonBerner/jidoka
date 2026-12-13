# testdata

`claude-background-stopped.jsonl` is Claude Code's `--output-format stream-json --verbose` stream
for a turn that starts a background subagent and ends before the subagent does. Claude Code then
stops the subagent at its background-wait ceiling and exits 0.

It is not a recording. The job that wrote it had no Claude Code credentials, so `claude -p` could
not run a turn. It follows the shapes in Claude Code 2.1.339 (the runner's binary at the time) and
`@agentclientprotocol/claude-agent-acp` 0.94.0, which reads that stream:

- `task_started` names the task, its `tool_use_id`, `task_type` and `is_backgrounded`.
- A task ends with a `task_updated` whose `patch.status` is `completed`, `failed` or `killed`,
  and usually a `task_notification` with `status` `completed`, `failed` or `stopped`. The adapter
  notes that only the patch is sent for every end, so the formatter reads both.
- A subagent's own messages carry its `Agent` call's id in `parent_tool_use_id`.

Ids, paths and text are made up. Replace it with a real recording when a runner with credentials
can make one: `CLAUDE_CODE_PRINT_BG_WAIT_CEILING_MS=5000 claude -p --verbose --output-format
stream-json` with a prompt that starts a background subagent that sleeps, then ends its turn.
