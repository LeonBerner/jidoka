# Run API

Any system can start and follow a job with a few HTTP calls: a tracker, a webhook, a cron job or `curl`.
Jidoka defines the API once, in [`api/jidoka/v1/`](../api/jidoka/v1), as protobuf services that it serves over
[Connect](https://connectrpc.com/docs/protocol/). Connect speaks plain HTTP and JSON, so you need no
client library. The `.proto` files are the full reference: every field says what it means and when it is empty.

Every call needs a token from `jidoka token create`. Send it as `Authorization: Bearer $JIDOKA_TOKEN`.

## Call a procedure

A procedure is at `$JIDOKA_URL/api/jidoka.v1.<Service>/<Method>`.

- A call that changes something is a `POST` with `Content-Type: application/json` and the request message as the body.
- A call that only reads is also a `GET`, with the message in the `message` query parameter.

The JSON is [protobuf JSON](https://protobuf.dev/programming-guides/json/): field names in `camelCase`, enums as their names
(`"JOB_STATE_WAITING"`), times as RFC 3339 text and durations as seconds, such as `"12.5s"`.
A call that fails answers with an HTTP status and `{"code": "...", "message": "..."}`. The codes you will meet:

| Code | HTTP status | Meaning |
| --- | --- | --- |
| `unauthenticated` | 401 | No valid token or session |
| `permission_denied` | 403 | The token's scope or role cannot do this. Starting, stopping and deciding jobs needs `run` scope. Deleting needs a full-scope token. `read` tokens and `viewer` users can only read. Or the forge account linked to the token's owner cannot write to the repository |
| `invalid_argument` | 400 | The request is not valid: a missing key, a repository that is not connected, an unknown pipeline, a missing or undeclared pipeline input |
| `not_found` | 404 | No job, run or automation has that ID or name, or it is of a repository that the forge account linked to the token's owner cannot read |
| `failed_precondition` | 400 | The job is not in a state that allows this, such as cancelling a job that ended |

## Start a job

`jidoka.v1.JobService/CreateJob` starts a job on a connected repository, either from a prompt or from an issue.

```sh
curl -sS -X POST "$JIDOKA_URL/api/jidoka.v1.JobService/CreateJob" \
  -H "Authorization: Bearer $JIDOKA_TOKEN" \
  -H "Content-Type: application/json" \
  -d '{
    "key": "linear:ENG-142",
    "repository": "owner/name",
    "pipeline": "deploy",
    "inputs": {"environment": "staging"},
    "prompt": "Deploy the latest release to staging."
  }'
```

<!-- jidoka.v1.JobService/CreateJob request -->
```json
{
  "key": "linear:ENG-142",
  "repository": "owner/name",
  "pipeline": "deploy",
  "inputs": {"environment": "staging"},
  "prompt": "Deploy the latest release to staging."
}
```

| Field | Meaning |
| --- | --- |
| `key` | Your ID for the request, at most 200 bytes. Retrying with the same key and the same kind of work (a `prompt` or an `issue_number`) returns the same job, so retries are safe |
| `repository` | A connected repository (in `github.repositories`, or added on Settings → Projects), as `owner/name` |
| `pipeline` | Optional. A pipeline in the factory. Without one, the job uses `default_pipeline`, which clones the repository, implements the change, opens one pull request, runs `merge-gate`, and merges when the project's `auto_merge` is on |
| `baseBranch` | Optional. The branch to fork `jidoka/<job-id>` from and to open the pull request against, such as `develop` or `release/1.2`. Without one, the repository's default branch. An invalid git branch name is `invalid_argument` |
| `inputs` | Optional. String values for the [pipeline's inputs](factory.md#pipeline-inputs). A missing required input, an undeclared name, or a value over 1024 bytes is `invalid_argument`. `repo` is not an input. Name the repository in `repository` |
| `harness`, `model` | Optional. Run the job's agents with this harness or model in place of the pipeline's |
| `effort`, `advisor` | Optional. Run them at this [effort, or with this advisor](factory.md#effort-and-advisor), in place of the pipeline's. One that an agent's harness does not take is `invalid_argument` |
| `runsOn` | Optional. Runner labels (such as `["macos", "arm64"]`) a runner must advertise to take the job's runs, on top of the pipeline's `runs_on` |
| `title` | Optional. The job's title. Without one, the first line of the prompt, or the issue's title |
| `prompt` or `issueNumber` | The work: what to do, or the issue of the repository to work on. Send exactly one. A job on an issue opens a pull request that ends with `Closes #<issue>`, so the forge links the issue and closes it when the pull request merges into the default branch |

The response is the job, and whether this call created it. A repeated key answers with the first job and `created` false.

<!-- jidoka.v1.JobService/CreateJob response -->
```json
{
  "job": {
    "id": "j_cc205867de0efc0e",
    "title": "Deploy the latest release to staging.",
    "state": "JOB_STATE_QUEUED",
    "repository": "owner/name",
    "pipeline": "deploy",
    "inputs": {"environment": "staging"},
    "source": "api",
    "createdBy": "ci",
    "createdAt": "2026-11-22T15:00:00Z",
    "updatedAt": "2026-11-22T15:00:00Z"
  },
  "created": true
}
```

## Follow jobs

`jidoka.v1.JobService/ListJobs` lists jobs, newest first. All its fields are optional filters: `repository`,
`source` (`"linear"`, `"api"`, `"schedule"`, ...), `states`, `sort` (`JOB_SORT_UPDATED` for the job that changed last),
`limit` (at most 200) and `offset`. `view` set to `JOB_LIST_VIEW_BOARD` answers with every job that has not
ended plus the most recent ended ones, as the web app's Jobs list does.

```sh
curl -sS -G "$JIDOKA_URL/api/jidoka.v1.JobService/ListJobs" \
  -H "Authorization: Bearer $JIDOKA_TOKEN" \
  --data-urlencode "connect=v1" --data-urlencode "encoding=json" \
  --data-urlencode 'message={"states": ["JOB_STATE_WAITING", "JOB_STATE_FAILED"], "limit": 20}'
```

<!-- jidoka.v1.JobService/ListJobs request -->
```json
{
  "states": ["JOB_STATE_WAITING", "JOB_STATE_FAILED"],
  "sort": "JOB_SORT_UPDATED",
  "limit": 20
}
```

<!-- jidoka.v1.JobService/ListJobs response -->
```json
{
  "jobs": [
    {
      "id": "j_cc205867de0efc0e",
      "title": "Deploy the latest release to staging.",
      "state": "JOB_STATE_WAITING",
      "repository": "owner/name",
      "pipeline": "deploy",
      "source": "trigger",
      "createdBy": "trigger",
      "createdAt": "2026-11-22T15:00:00Z",
      "updatedAt": "2026-11-22T15:02:00Z",
      "gate": {
        "step": "approve-production",
        "message": "Promote to production?",
        "waitingSince": "2026-11-22T15:02:00Z"
      },
      "parentId": "j_aa104756cd9deb0d"
    }
  ],
  "total": 1,
  "limit": 20,
  "counts": {"waiting": 1, "needsPerson": 1},
  "sources": ["api", "trigger"]
}
```

`jidoka.v1.JobService/GetJob` returns one job with everything about it. That is its history, its runs with the
result of each step, the jobs it started (`children`), the pipeline's steps and what keeps a queued run from starting.

```sh
curl -sS -G "$JIDOKA_URL/api/jidoka.v1.JobService/GetJob" \
  -H "Authorization: Bearer $JIDOKA_TOKEN" \
  --data-urlencode "connect=v1" --data-urlencode "encoding=json" \
  --data-urlencode 'message={"jobId": "j_cc205867de0efc0e"}'
```

<!-- jidoka.v1.JobService/GetJob request -->
```json
{"jobId": "j_cc205867de0efc0e"}
```

<!-- jidoka.v1.JobService/GetJob response -->
```json
{
  "job": {
    "id": "j_cc205867de0efc0e",
    "title": "Deploy the latest release to staging.",
    "state": "JOB_STATE_PR_READY",
    "repository": "owner/name",
    "pipeline": "deploy",
    "source": "api",
    "createdBy": "ci",
    "createdAt": "2026-11-22T15:00:00Z",
    "updatedAt": "2026-11-22T15:09:00Z",
    "pullRequest": {
      "number": 31,
      "state": "PULL_REQUEST_STATE_OPEN",
      "url": "https://github.com/owner/name/pull/31",
      "waitsForChecks": true
    },
    "mergeGate": {
      "decision": "MERGE_DECISION_APPROVE",
      "risk": "MERGE_RISK_LOW",
      "reason": "Only the staging manifest changed."
    }
  },
  "history": [
    {"id": "1", "kind": "HISTORY_KIND_REQUEST", "author": "ci", "body": "Deploy the latest release to staging.", "createdAt": "2026-11-22T15:00:00Z"}
  ],
  "runs": [
    {
      "id": "r_5d2b1e90",
      "state": "RUN_STATE_SUCCEEDED",
      "harness": "claude",
      "runner": "build-box",
      "tokens": 18204,
      "costUsd": 0.42,
      "report": {"outcome": "pr_ready", "summary": "Deployed 1.8.0 to staging."},
      "steps": [
        {"name": "checkout", "kind": "STEP_KIND_COMMAND", "state": "STEP_STATE_SUCCEEDED", "duration": "3.2s"},
        {"name": "implement", "kind": "STEP_KIND_COMMAND", "state": "STEP_STATE_SUCCEEDED", "duration": "212s", "agents": [{"name": "implementer", "harness": "claude"}]}
      ],
      "startedAt": "2026-11-22T15:00:30Z",
      "endedAt": "2026-11-22T15:08:50Z"
    }
  ],
  "figures": {"tokens": 18204, "costUsd": 0.42, "elapsed": "500s"},
  "steps": [
    {"name": "checkout"},
    {"name": "implement", "agents": [{"name": "implementer", "harness": "claude"}]}
  ]
}
```

Jidoka checks each open pull request on the job's branch every minute, so `pullRequest.state` changes
within about a minute of a merge or close. It stops checking once the pull request has merged or closed.

| `state` | Meaning |
| --- | --- |
| `JOB_STATE_QUEUED` | Waiting for a runner |
| `JOB_STATE_RUNNING` | A runner holds it |
| `JOB_STATE_WAITING` | Paused at a human [approval gate](factory.md#approval-gates). `gate` says what it asks. Approve it to resume from the next step, or deny or cancel it |
| `JOB_STATE_PR_READY` | It opened a pull request that has not merged. `pullRequest.waitsForChecks` says whether Jidoka merges it once its checks pass, or a person must |
| `JOB_STATE_DONE` | It finished. `pullRequest`, when set, says whether the pull request is open, merged or closed, and `pullRequest.mergedBy` who merged it: `jidoka`, or the GitHub login of the team member who merged it from Jidoka, or their email when they have no login. Jidoka keeps the member's ID and reads their login when asked, so a renamed account shows its new login. A merge on the forge, or from Jidoka with a token that acts for no team member, leaves it empty |
| `JOB_STATE_FAILED` | It could not finish |
| `JOB_STATE_CANCELLED` | Someone cancelled or denied it, or a gate timed out |

`source` says where a job came from:

- `web`: the web app.
- `api`: a call with a token, such as `curl`.
- `mcp`: a bot that calls the [MCP endpoint](mcp.md).
- `schedule`: an automation.
- `trigger`: a child job that a [`trigger:` step or `on_merge`](factory.md#triggers-and-on_merge) started.
- An issue tracker, such as `github` ([GitHub Issues](github-issues.md)) or `linear` ([Linear](linear.md)).

### Follow a run

`jidoka.v1.RunService/ListRunEvents` returns what a run printed and did, up to 128 events at a time. Pass the
`nextCursor` of one page as `afterCursor` of the next until a page comes back empty. Output is in `data`, as base64 text in JSON.

<!-- jidoka.v1.RunService/ListRunEvents request -->
```json
{"runId": "r_5d2b1e90", "afterCursor": 0}
```

<!-- jidoka.v1.RunService/ListRunEvents response -->
```json
{
  "events": [
    {"sequence": 1, "time": "2026-11-22T15:00:31Z", "type": "step.started", "message": "name=checkout"},
    {"sequence": 2, "time": "2026-11-22T15:00:32Z", "type": "process.output", "stream": "stdout", "data": "Q2xvbmluZyBpbnRvICd3b3JrJy4uLgo="}
  ],
  "nextCursor": 2
}
```

`jidoka.v1.RunService/GetRunOutput` returns the same output as text. It decodes the output, joins it, and splits it by the
step that printed it. `step` keeps one step's output. `maxBytes` caps a page (32768 by default, 131072 at most).
While `hasMore` is true, call it again with `nextCursor`. Take the run ID from the `runs` of `JobService/GetJob`.

<!-- jidoka.v1.RunService/GetRunOutput request -->
```json
{"runId": "r_5d2b1e90", "afterCursor": 0}
```

<!-- jidoka.v1.RunService/GetRunOutput response -->
```json
{
  "runState": "RUN_STATE_RUNNING",
  "output": "Cloning into 'work'...\n",
  "steps": [{"name": "checkout", "output": "Cloning into 'work'...\n"}],
  "nextCursor": 2,
  "hasMore": false,
  "truncated": false
}
```

A run that could not push its change saves it as a patch (`hasPatch` on the run).
`jidoka.v1.RunService/GetRunPatch` returns it, ready for `git am`.

<!-- jidoka.v1.RunService/GetRunPatch request -->
```json
{"runId": "r_5d2b1e90"}
```

<!-- jidoka.v1.RunService/GetRunPatch response -->
```json
{"patch": "RnJvbSA3ZjNhMQo=", "fileName": "j_cc205867de0efc0e.patch"}
```

```sh
curl -sS "$JIDOKA_URL/api/jidoka.v1.RunService/GetRunPatch" \
  -H "Authorization: Bearer $JIDOKA_TOKEN" -H "Content-Type: application/json" \
  -d '{"runId": "r_5d2b1e90"}' | jq -r .patch | base64 -d | git am
```

### Watch jobs live

Two procedures stream changes as they happen, so a client does not need to ask again and again. They are Connect
server streams: a `POST` with `Content-Type: application/connect+json`, and a body of one framed message. Each frame is one
flag byte, the message length as four big-endian bytes, then the JSON. The answer is a sequence of the same frames.
The last frame has flag `2`, and its JSON holds an `error` if the stream failed. A Connect client library frames and reads
them for you. A stream can end at any time, such as when a proxy closes it. Open it again to carry on.

`jidoka.v1.JobService/WatchJob` streams one job's event log and names each of its runs that changes. It sends every
event after `sinceSeq` in order, each once, then each new one as Jidoka records it. Leave `sinceSeq` out to start from
now, or send `0` for the whole log. A `sinceSeq` past the end of the log is `INVALID_ARGUMENT`. If someone deletes the
job while you watch, the stream ends with `NOT_FOUND`. The first message has no `event` and no `runId`. Its `seq` is
where the stream starts.
Keep the `seq` of the last message you read, and pass it as `sinceSeq` when you open the stream again, so you miss no
event and see none twice. A message with a `runId` says that run was queued, started, ended or printed more: read its
output with `ListRunEvents`. A stream that has sent nothing for 30 seconds sends a heartbeat, a message with
`heartbeat` set to `true`, so that a proxy does not close it as idle. A heartbeat names no change, and its `seq` is
the same as the last message's.

```sh
printf '\0\0\0\0\x1e{"jobId":"j_cc205867de0efc0e"}' | curl -sSN "$JIDOKA_URL/api/jidoka.v1.JobService/WatchJob" \
  -H "Authorization: Bearer $JIDOKA_TOKEN" -H "Content-Type: application/connect+json" --data-binary @-
```

<!-- jidoka.v1.JobService/WatchJob request -->
```json
{"jobId": "j_cc205867de0efc0e", "sinceSeq": "3"}
```

<!-- jidoka.v1.JobService/WatchJob response -->
```json
{
  "seq": "4",
  "event": {
    "seq": "4",
    "type": "gate.approved",
    "version": 1,
    "actor": "ada",
    "at": "2026-11-22T15:04:10Z",
    "body": "{\"from\":\"waiting\",\"to\":\"working\",\"step\":\"review\",\"next_step\":\"publish\"}"
  }
}
```

`jidoka.v1.JobService/WatchJobs` streams the ID of each job that changes: a new job, a new event, a run queued,
started or ended, or a deleted job. It does not stream a run's output. The first message is empty and says the stream
is watching: read the jobs you show after it, and you miss no change. Several changes to one job close together can come
as one message. A stream that has sent nothing for 30 seconds sends `{"heartbeat": true}`, which names no change.

<!-- jidoka.v1.JobService/WatchJobs request -->
```json
{}
```

<!-- jidoka.v1.JobService/WatchJobs response -->
```json
{"jobId": "j_cc205867de0efc0e"}
```

## Decide and stop jobs

Steps run headless without mid-step Q&A. A job pauses only at an explicit `gate:` step in its pipeline.

`jidoka.v1.JobService/ApproveGate` lets a job paused at a gate carry on from the step after it.
`jidoka.v1.JobService/DenyGate` ends it. Both take an optional `reason` (trimmed, at most 1024 bytes) that Jidoka shows
beside the decision. Both answer with the job. They fail with `failed_precondition` when the job is not
`JOB_STATE_WAITING`, or, for approval, when the gate's step has left the pipeline.

```sh
curl -sS -X POST "$JIDOKA_URL/api/jidoka.v1.JobService/ApproveGate" \
  -H "Authorization: Bearer $JIDOKA_TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"jobId": "j_cc205867de0efc0e", "reason": "Smoke tests look good."}'
```

<!-- jidoka.v1.JobService/ApproveGate request -->
```json
{"jobId": "j_cc205867de0efc0e", "reason": "Smoke tests look good."}
```

<!-- jidoka.v1.JobService/ApproveGate response -->
```json
{"job": {"id": "j_cc205867de0efc0e", "title": "Deploy the latest release to staging.", "state": "JOB_STATE_RUNNING", "repository": "owner/name", "pipeline": "deploy"}}
```

<!-- jidoka.v1.JobService/DenyGate request -->
```json
{"jobId": "j_cc205867de0efc0e", "reason": "Not before the freeze ends."}
```

<!-- jidoka.v1.JobService/DenyGate response -->
```json
{"job": {"id": "j_cc205867de0efc0e", "title": "Deploy the latest release to staging.", "state": "JOB_STATE_CANCELLED", "repository": "owner/name", "pipeline": "deploy"}}
```

`jidoka.v1.JobService/MergePullRequest` merges a job's pull request that waits for a person (`JOB_STATE_PR_READY`
without `pullRequest.waitsForChecks`), when the merge gate judged it. Jidoka merges with its own token, at the head
commit the merge gate judged, so the forge's rules apply to it as to any merge Jidoka makes. The job's history and a
comment on the pull request say who merged it, and so does `pullRequest.mergedBy`. The answer is the job still in
review. The job ends `JOB_STATE_DONE` once Jidoka sees the merge, as after a merge on the forge. `GetJob` says in `hold`
why the pull request waits. The call fails with `failed_precondition` when:

- the pull request does not wait for a person
- no merge gate judged it
- someone pushed commits after the merge gate judged it
- the forge refuses the merge. Its reason follows.

It fails with `unavailable` when Jidoka cannot reach the forge.

<!-- jidoka.v1.JobService/MergePullRequest request -->
```json
{"jobId": "j_cc205867de0efc0e"}
```

<!-- jidoka.v1.JobService/MergePullRequest response -->
```json
{"job": {"id": "j_cc205867de0efc0e", "title": "Drop the legacy region column.", "state": "JOB_STATE_PR_READY", "repository": "owner/name", "pipeline": "default", "pullRequest": {"number": 42, "state": "PULL_REQUEST_STATE_OPEN", "url": "https://github.com/owner/name/pull/42"}}}
```

`jidoka.v1.JobService/CancelJob` stops a job that has not ended, or that holds a pull request for review. The pull request stays open.
It fails with `failed_precondition` for a job that ended.

<!-- jidoka.v1.JobService/CancelJob request -->
```json
{"jobId": "j_cc205867de0efc0e"}
```

<!-- jidoka.v1.JobService/CancelJob response -->
```json
{"job": {"id": "j_cc205867de0efc0e", "title": "Deploy the latest release to staging.", "state": "JOB_STATE_CANCELLED", "repository": "owner/name", "pipeline": "deploy"}}
```

`jidoka.v1.JobService/RerunJob` runs a job that ended again, on the same branch. With `fromStep` it carries on from
that step of the latest run, in the workspace the run saved when it failed. The failed run has `hasCheckpoint`. The
step must come after `checkout` and not after the step that failed. A job whose push the
[push guard](factory.md#push-guard) held has a `heldPush` with the `step` and its `findings`. With that step as
`fromStep` and `allowHeldPush` set, the run pushes the change, and the job records who allowed it. Where the push guard
held no push, `allowHeldPush` fails with `invalid_argument`. The call fails with `failed_precondition` while the job is
`JOB_STATE_QUEUED`, `JOB_STATE_RUNNING` or `JOB_STATE_WAITING`.

<!-- jidoka.v1.JobService/RerunJob request -->
```json
{"jobId": "j_cc205867de0efc0e", "fromStep": "implement"}
```

<!-- jidoka.v1.JobService/RerunJob response -->
```json
{"job": {"id": "j_cc205867de0efc0e", "title": "Deploy the latest release to staging.", "state": "JOB_STATE_QUEUED", "repository": "owner/name", "pipeline": "deploy"}}
```

`jidoka.v1.JobService/ReplyJob` adds a note from the caller to a job's log, which the job's next run reads. It never
stops a run. A job with no run going runs again at once, on the same branch. A job that is `JOB_STATE_QUEUED`,
`JOB_STATE_RUNNING` or `JOB_STATE_WAITING` keeps the note for its next run, and when the run that is going ends, the job
runs again instead of ending. Several notes sent during one run lead to one more run. It fails with `invalid_argument`
for an empty message or one over 4096 bytes, and with `failed_precondition` for an eval job.

<!-- jidoka.v1.JobService/ReplyJob request -->
```json
{"jobId": "j_cc205867de0efc0e", "message": "Keep the old endpoint as an alias for one release."}
```

<!-- jidoka.v1.JobService/ReplyJob response -->
```json
{"job": {"id": "j_cc205867de0efc0e", "title": "Deploy the latest release to staging.", "state": "JOB_STATE_RUNNING", "repository": "owner/name", "pipeline": "deploy"}}
```

`jidoka.v1.JobService/DeleteJob` removes a job with its runs, logs and history for good. It needs a full-scope token.

<!-- jidoka.v1.JobService/DeleteJob request -->
```json
{"jobId": "j_cc205867de0efc0e"}
```

<!-- jidoka.v1.JobService/DeleteJob response -->
```json
{}
```

## Keep these examples true

`internal/controlplane/run_api_docs_test.go` reads this page. Every JSON block that follows a
`<!-- jidoka.v1.Service/Method request -->` or `response` comment must parse strictly into that method's message, with
no unknown field. Every method of `JobService` and `RunService` must have both. Renaming a field in the
`.proto` files fails that test until this page follows.
