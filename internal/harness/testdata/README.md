# testdata

- `claude-background-stopped.jsonl` is Claude Code's `stream-json` for a run whose agent starts a
  background subagent that sleeps and ends its turn, so that `claude --print` stops the subagent
  at its wait ceiling (`CLAUDE_CODE_PRINT_BG_WAIT_CEILING_MS`) and exits 0. It follows the
  events of Claude Code 2.1.341: `task_started`, then, after the last `result`, a `task_updated`
  patch with status `killed` and a `task_notification` with status `stopped`. It is written by
  hand from that version's message schema, not recorded: the runner that wrote it had no Claude
  Code sign-in. Replace it with a recorded, redacted stream when one is at hand.
