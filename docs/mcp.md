# MCP

A bot or an assistant can start, follow and decide jobs over the
[Model Context Protocol](https://modelcontextprotocol.io). The control plane serves MCP at
`POST /mcp`, over Streamable HTTP with JSON-RPC 2.0. A bot signs in with the same bearer tokens
as the [run API](run-api.md), and each tool is one of its procedures.

## Give a bot a token

Give each bot its own token, so that you can revoke one bot and keep the others.

1. Choose the scope that the bot needs, `run` or `read`, from [Token access](#token-access).
2. Create the token in **Settings → Tokens** in the web app, or with the CLI. In the web app, pick
   **Bot that runs jobs (MCP and API)** or **Bot that reads (MCP and API)**.

   ```sh
   # Can read everything the read tools do, and create, cancel, rerun, fork, reply to and decide jobs.
   jidoka token create grokbot --scope run

   # Read-only access: list and inspect jobs, read output, automations and stats.
   jidoka token create watcher --scope read
   ```

3. Give the token to the bot.

## Connect a bot

1. Have the bot send JSON-RPC 2.0 requests to `POST $JIDOKA_URL/mcp`, with
   `Authorization: Bearer $TOKEN`.
2. List the tools to check the connection:

   ```sh
   curl -sS -X POST "$JIDOKA_URL/mcp" \
     -H "Authorization: Bearer $TOKEN" \
     -H "Content-Type: application/json" \
     -d '{"jsonrpc":"2.0","id":1,"method":"tools/list"}'
   ```

   The answer to `tools/list` gives the argument schema and the description of each tool.

## Revoke a bot's token

Revoke the token by its name. Every other token keeps working.

```sh
jidoka token revoke grokbot
```

## Token access

| Token | What it can do over MCP |
| --- | --- |
| `read` scope | Call every tool marked `read` in [Tools](#tools) |
| `run` scope | Call every tool |
| Operator token with no scope | Call every tool. It has full access |
| Runner token | Nothing. A runner token cannot use MCP |
| Forge access token | Nothing. A forge access token cannot use MCP |

A token with a `read` or `run` scope cannot sign in to the web app, and it cannot manage tokens or
projects.

## Tools

| Tool | Access | Purpose |
| --- | --- | --- |
| `list_jobs` | `read` | List jobs, newest first, filtered by `repository`, `source` and `states` |
| `get_job` | `read` | Get a job with its history, its runs and their steps, and the jobs it started. Take run IDs from `runs` |
| `get_gate_change` | `read` | Get the change of a job that waits at a gate: the files of each commit, then the files not committed |
| `find_jobs_by_commit` | `read` | Find the jobs whose merged pull requests brought `commits` into a `repository`, with the request, the agents, the route and the cost of each. Take the commits from `git blame`. See [Find the job behind a line](blame.md) |
| `get_run_output` | `read` | Read a run's output as text, one page at a time. Pass `next_cursor` back as `after_cursor` to follow a run |
| `get_stats` | `read` | Get throughput, pull request merge rate, cycle time and spend for the last `days` |
| `list_automations` | `read` | List automations with their schedule, next due time and latest job |
| `create_job` | `run` | Start a job on a `repository` with a `prompt` or an `issue_number`. A repeated `key` returns the same job |
| `run_automation` | `run` | Start a job from an automation by `name`, and change any of its fields for this job |
| `cancel_job` | `run` | Cancel an active job. Its pull request stays open |
| `rerun_job` | `run` | Run a job that ended again, from its first step or from `from_step`. `allow_held_push` lets through the push that the [push guard](push-guard.md) held at that step |
| `fork_job` | `run` | Start a new job that tries the work of `job_id` another way, with another `prompt` or other `options`, such as another `harness`. It starts from the same commit, on its own branch. A repeated `key` returns the same job |
| `reply_job` | `run` | Add a note for a job's next run. A job with no active run runs again at once. An active run goes on, and the job runs again when it ends |
| `approve_gate` | `run` | Approve a job that waits at an approval gate, so that it resumes from the next step |
| `send_back_gate` | `run` | Send a job that waits at a gate back to an earlier step, with a `message` and `comments` on lines of its change. Take the lines and the `run_id` from `get_gate_change` |
| `deny_gate` | `run` | Deny a job that waits at an approval gate. This cancels the job |
| `merge_pull_request` | `run` | Merge a job's pull request that the merge gate held for a person, at the head it judged, with Jidoka's token. The `hold` of `get_job` says why it waits. The forge's rules still apply |

## How it works

Each tool runs a procedure of the [run API](run-api.md). The tool's name is the method's name in
snake case. Its arguments are the method's request, and its result is the method's response. The
field names are as the `.proto` files spell them, such as `next_cursor`.

A tool runs the same code as a call to `/api`, so it needs the same access and returns the same
errors. A failed call is a tool error that starts with the Connect code, such as
`not_found: job "j_x" not found` or `permission_denied: ...`. A job that a tool starts has the
source `mcp`.

A token that a team member made reads only what is of the repositories that their own forge
account can read.
