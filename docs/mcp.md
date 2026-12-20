# MCP

A bot or assistant can connect to Jidoka over [Model Context Protocol](https://modelcontextprotocol.io) (Streamable HTTP, JSON-RPC 2.0) at `POST /mcp` on the control plane. It uses the same bearer tokens as the run API.

## Create a scoped token

Give each bot its own token, so that you can revoke it on its own. Create one in **Settings → Tokens** in the web app (`Bot — run & inspect (MCP / API)` or `Bot — read-only (MCP / API)`), or via the CLI:

```sh
# Can read everything the read tools do, and create, cancel, rerun, reply to and decide jobs.
jidoka token create grokbot --scope run

# Read-only access: list and inspect jobs, read output, automations and stats.
jidoka token create watcher --scope read
```

Existing unscoped operator tokens keep full access, including MCP. Runner tokens cannot use MCP. Scoped tokens cannot sign in to the web app or manage tokens and projects.

Revoke one token without affecting any other:

```sh
jidoka token revoke grokbot
```

## Connect

Send JSON-RPC 2.0 requests to `POST $JIDOKA_URL/mcp` with `Authorization: Bearer $TOKEN`:

```sh
curl -sS -X POST "$JIDOKA_URL/mcp" \
  -H "Authorization: Bearer $TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"jsonrpc":"2.0","id":1,"method":"tools/list"}'
```

## Tools

Each tool is a procedure of the [run API](run-api.md). Its name is the method's name in snake case. Its arguments are
the method's request, and its result is the method's response, with the field names as the `.proto` files spell them. A
tool runs the same code as a call to `/api`, so it needs the same access and returns the same errors. A failed call is a
tool error that starts with the Connect code, such as `not_found: job "j_x" not found` or `permission_denied: ...`. Jobs
that MCP starts have the source `mcp`. A token that a team member made reads only the repositories that their own forge
account can read. `tools/list` has the argument schema and description of each tool.

| Tool | Access | Purpose |
| --- | --- | --- |
| `list_jobs` | `read` | List jobs, newest first, filtered by `repository`, `source` and `states` |
| `get_job` | `read` | Get a job with its history, its runs and their steps, and the jobs it started. Take run IDs from `runs` |
| `get_run_output` | `read` | Read a run's output as text, one page at a time. Pass `next_cursor` back as `after_cursor` to follow a run |
| `get_stats` | `read` | Get throughput, pull request merge rate, cycle time and spend for the last `days` |
| `list_automations` | `read` | List automations with their schedule, next due time and latest job |
| `create_job` | `run` | Start a job on a `repository` with a `prompt` or an `issue_number`. A repeated `key` returns the same job |
| `run_automation` | `run` | Start a job from an automation by `name`, changing any of its fields for this job |
| `cancel_job` | `run` | Cancel a job that has not ended. Its pull request stays open |
| `rerun_job` | `run` | Run a job that ended again, from its first step or from `from_step`. `allow_held_push` lets the push through that the [push guard](factory.md#push-guard) held at that step |
| `reply_job` | `run` | Add a note for a job's next run. A job with no run going runs again at once. A run that is going goes on, and the job runs again when it ends |
| `approve_gate` | `run` | Approve a job waiting at an approval gate, so it resumes from the next step |
| `deny_gate` | `run` | Deny a job waiting at an approval gate, which cancels it |
| `merge_pull_request` | `run` | Merge a job's pull request that the merge gate held for a person, at the head it judged, with Jidoka's token. `get_job`'s `hold` says why it waits. The forge's rules still apply |
