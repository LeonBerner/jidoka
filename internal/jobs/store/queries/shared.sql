-- name: InsertJob :exec
INSERT INTO jobs(id, source, origin, source_url, repo, base_branch, issue_number, title, state, agent, harness, model, effort, advisor, runs_on, vars, parent_job_id, merge_sha, trace_id, factory_snapshot, base_sha, replay_of, trial, fork_of, created_by, acts_for, later_jobs, budget, created_at, updated_at)
VALUES(sqlc.arg(id), sqlc.arg(source), sqlc.arg(origin), sqlc.arg(source_url), sqlc.arg(repo), sqlc.arg(base_branch), sqlc.arg(issue_number), sqlc.arg(title), sqlc.arg(state), sqlc.arg(agent), sqlc.arg(harness), sqlc.arg(model), sqlc.arg(effort), sqlc.arg(advisor), sqlc.arg(runs_on), sqlc.arg(vars), sqlc.arg(parent_job_id), sqlc.arg(merge_sha), sqlc.arg(trace_id), sqlc.arg(factory_snapshot), sqlc.arg(base_sha), sqlc.arg(replay_of), sqlc.arg(trial), sqlc.arg(fork_of), sqlc.arg(created_by), sqlc.arg(acts_for), sqlc.arg(later_jobs), sqlc.arg(budget), sqlc.arg(created_at), sqlc.arg(created_at));

-- name: SaveJob :exec
-- Writes the lifecycle of a job, which is every column jobs.Decide decides.
UPDATE jobs SET state = sqlc.arg(state), pr_number = sqlc.arg(pr_number), previous_pr_number = sqlc.arg(previous_pr_number),
  pr_state = sqlc.arg(pr_state), pr_state_at = sqlc.arg(pr_state_at), pr_opened_at = sqlc.arg(pr_opened_at), merged_at = sqlc.arg(merged_at), merged_by = sqlc.arg(merged_by), merged_by_user = sqlc.arg(merged_by_user),
  human_reviews = sqlc.arg(human_reviews), first_review_at = sqlc.arg(first_review_at), shipping = sqlc.arg(shipping),
  merge_gate_decision = sqlc.arg(merge_gate_decision), merge_gate_risk = sqlc.arg(merge_gate_risk), merge_gate_reason = sqlc.arg(merge_gate_reason),
  merge_gate_at = sqlc.arg(merge_gate_at), gate_agreed = sqlc.arg(gate_agreed), gate_too_loose = sqlc.arg(gate_too_loose), gate_too_strict = sqlc.arg(gate_too_strict),
  steward_retries = sqlc.arg(steward_retries), review_retries = sqlc.arg(review_retries), pr_read_through = sqlc.arg(pr_read_through), runner_lost_retries = sqlc.arg(runner_lost_retries), run_failed_retries = sqlc.arg(run_failed_retries),
  usage_limit_retries = sqlc.arg(usage_limit_retries), retry_at = sqlc.arg(retry_at), usage_limit = sqlc.arg(usage_limit), gate_step = sqlc.arg(gate_step), gate_message = sqlc.arg(gate_message), gate_details = sqlc.arg(gate_details),
  gate_waiting_since = sqlc.arg(gate_waiting_since), gate_timeout_at = sqlc.arg(gate_timeout_at), gate_decided_by = sqlc.arg(gate_decided_by),
  gate_decided_at = sqlc.arg(gate_decided_at), gate_decision = sqlc.arg(gate_decision), gate_reason = sqlc.arg(gate_reason), gate_head = sqlc.arg(gate_head),
  remaining_timeout_ms = sqlc.arg(remaining_timeout_ms), resume_from_step = sqlc.arg(resume_from_step), resume_checkpoint_run = sqlc.arg(resume_checkpoint_run), merge_gate_head = sqlc.arg(merge_gate_head),
  push_held = sqlc.arg(push_held), push_allowed_by = sqlc.arg(push_allowed_by), fixing_check = sqlc.arg(fixing_check), awaits_merge = sqlc.arg(awaits_merge), sent_merge = sqlc.arg(sent_merge),
  spent_tokens = sqlc.arg(spent_tokens), spent_usd = sqlc.arg(spent_usd), budget = sqlc.arg(budget), over_budget = sqlc.arg(over_budget),
  holds_place = sqlc.arg(holds_place), replied = sqlc.arg(replied), acts_for = sqlc.arg(acts_for), updated_at = sqlc.arg(updated_at)
WHERE id = sqlc.arg(id);

-- name: GetJob :one
SELECT * FROM jobs WHERE id = sqlc.arg(id);

-- name: CountPlaces :one
SELECT COUNT(*) FROM jobs WHERE holds_place = 1 AND LOWER(repo) = LOWER(sqlc.arg(repo));

-- name: ListChildJobs :many
SELECT * FROM jobs WHERE parent_job_id = sqlc.arg(parent_job_id) ORDER BY seq ASC, id ASC;

-- name: ListForks :many
SELECT * FROM jobs WHERE fork_of = sqlc.arg(fork_of) AND fork_of <> '' ORDER BY seq ASC, id ASC;

-- name: FindActiveIssueJob :one
SELECT * FROM jobs
WHERE repo = sqlc.arg(repo) AND issue_number = CAST(sqlc.arg(issue_number) AS BIGINT) AND state IN ('working', 'waiting', 'pr_ready');

-- name: FindActiveScheduleJob :one
SELECT * FROM jobs WHERE source = sqlc.arg(source) AND state IN (sqlc.arg(working), sqlc.arg(waiting)) LIMIT 1;

-- name: CountOtherScheduleJobs :one
SELECT CAST(COUNT(*) AS BIGINT) FROM jobs
WHERE source = sqlc.arg(source) AND state IN (sqlc.arg(working), sqlc.arg(waiting)) AND id <> sqlc.arg(id);

-- name: GetLatestSourceJob :one
SELECT * FROM jobs WHERE source = sqlc.arg(source) ORDER BY seq DESC, id DESC LIMIT 1;

-- name: GetActiveNumberJob :one
SELECT * FROM jobs
WHERE repo = sqlc.arg(repo) AND (issue_number = CAST(sqlc.arg(number) AS BIGINT) OR pr_number = CAST(sqlc.arg(number) AS BIGINT))
  AND state IN (sqlc.arg(working), sqlc.arg(waiting), sqlc.arg(pr_ready))
ORDER BY created_at DESC LIMIT 1;

-- name: ListJobsInState :many
SELECT * FROM jobs WHERE state = sqlc.arg(state) ORDER BY created_at;

-- name: ListOpenPRJobs :many
-- The jobs whose pull request was open when it was last looked at.
SELECT * FROM jobs
WHERE state IN (sqlc.arg(pr_ready), sqlc.arg(failed), sqlc.arg(cancelled)) AND COALESCE(pr_number, 0) > 0 AND (COALESCE(pr_state, '') = '' OR pr_state = CAST(sqlc.arg(pr_open) AS TEXT))
ORDER BY created_at;

-- name: ListProtectedJobs :many
-- The jobs whose runs keep all their blobs: working, waiting or in review, or waiting at a gate.
SELECT id FROM jobs
WHERE state IN (sqlc.arg(working), sqlc.arg(waiting), sqlc.arg(pr_ready)) OR gate_waiting_since IS NOT NULL OR COALESCE(gate_step, '') <> '';

-- name: DeleteJob :exec
DELETE FROM jobs WHERE id = sqlc.arg(id);

-- name: InsertEntry :exec
INSERT INTO job_entries(job_id, kind, author, body, source_key, created_at)
VALUES(sqlc.arg(job_id), sqlc.arg(kind), sqlc.arg(author), sqlc.arg(body), sqlc.arg(source_key), sqlc.arg(created_at));

-- name: ListJobEntries :many
SELECT id, job_id, kind, author, body, source_key, created_at, consumed_by_run FROM job_entries WHERE job_id = sqlc.arg(job_id) ORDER BY id;

-- name: GetKeyedEntryJob :one
SELECT job_id FROM job_entries WHERE source_key = CAST(sqlc.arg(source_key) AS TEXT);

-- name: GetLatestEntryBody :one
SELECT body FROM job_entries WHERE job_id = sqlc.arg(job_id) AND kind = sqlc.arg(kind) ORDER BY id DESC LIMIT 1;

-- name: GetRequestKey :one
SELECT source_key FROM job_entries WHERE job_id = sqlc.arg(job_id) AND kind = sqlc.arg(kind) AND source_key IS NOT NULL ORDER BY id LIMIT 1;

-- name: MarkInputRead :exec
UPDATE job_entries SET consumed_by_run = sqlc.arg(run)
WHERE job_id = sqlc.arg(job_id) AND consumed_by_run IS NULL AND kind IN (sqlc.arg(request), sqlc.arg(comment), sqlc.arg(review), sqlc.arg(ci));

-- name: DeleteJobEntries :exec
DELETE FROM job_entries WHERE job_id = sqlc.arg(job_id);

-- name: AppendJobEvent :exec
-- Numbers the event after the job's last one. The caller holds the job, so no other
-- append to it runs at the same time, and the primary key fails any that does.
INSERT INTO job_events(job_id, seq, type, version, body, actor, at, job)
SELECT CAST(sqlc.arg(job_id) AS TEXT), COALESCE(MAX(seq), 0) + 1, CAST(sqlc.arg(type) AS TEXT), CAST(sqlc.arg(version) AS INTEGER),
  CAST(sqlc.arg(body) AS TEXT), CAST(sqlc.arg(actor) AS TEXT), CAST(sqlc.arg(at) AS TEXT), CAST(sqlc.arg(snapshot) AS TEXT)
FROM job_events WHERE job_id = sqlc.arg(job_id);

-- name: ImportJobEvent :exec
-- Writes an event of a log another database wrote, with the seq it has there. The caller
-- holds the job, and writes the whole log, so the seqs have no gap.
INSERT INTO job_events(job_id, seq, type, version, body, actor, at, job)
VALUES(sqlc.arg(job_id), sqlc.arg(seq), sqlc.arg(type), sqlc.arg(version), sqlc.arg(body), sqlc.arg(actor), sqlc.arg(at), sqlc.arg(job));

-- name: ListJobEvents :many
SELECT * FROM job_events WHERE job_id = sqlc.arg(job_id) ORDER BY seq;

-- name: ListJobEventsAfter :many
SELECT * FROM job_events WHERE job_id = sqlc.arg(job_id) AND seq > sqlc.arg(after) ORDER BY seq LIMIT CAST(sqlc.arg(page) AS BIGINT);

-- name: LastJobEventSeq :one
SELECT CAST(COALESCE(MAX(seq), 0) AS BIGINT) FROM job_events WHERE job_id = sqlc.arg(job_id);

-- name: DeleteJobEvents :exec
DELETE FROM job_events WHERE job_id = sqlc.arg(job_id);

-- name: InsertTouch :exec
INSERT INTO human_touches(job_id, kind, author, at) VALUES(sqlc.arg(job_id), sqlc.arg(kind), sqlc.arg(author), sqlc.arg(at));

-- name: DeleteTouches :exec
DELETE FROM human_touches WHERE job_id = sqlc.arg(job_id);

-- name: ListTrackerJobs :many
SELECT j.id, e.source_key
FROM jobs j JOIN job_entries e ON e.job_id = j.id AND e.kind = sqlc.arg(request) AND e.source_key IS NOT NULL
WHERE j.source = sqlc.arg(source) AND j.state IN (sqlc.arg(working), sqlc.arg(waiting))
ORDER BY j.created_at;

-- name: ListSourceOutbox :many
SELECT o.* FROM outbox o JOIN jobs j ON j.id = o.job_id
WHERE j.source = sqlc.arg(source) AND o.kind = sqlc.arg(kind) AND j.state IN (sqlc.arg(working), sqlc.arg(waiting))
ORDER BY o.id;

-- name: GetCursor :one
SELECT cursor FROM source_cursors WHERE source = sqlc.arg(source) AND repo = sqlc.arg(repo);

-- name: SetCursor :exec
INSERT INTO source_cursors(source, repo, cursor) VALUES(sqlc.arg(source), sqlc.arg(repo), sqlc.arg(cursor))
ON CONFLICT(source, repo) DO UPDATE SET cursor = excluded.cursor;

-- name: ListTrackerLabelNames :many
SELECT label_id, name, named_at FROM tracker_label_names WHERE scope = sqlc.arg(scope);

-- name: SetTrackerLabelName :exec
INSERT INTO tracker_label_names(scope, label_id, name, named_at) VALUES(sqlc.arg(scope), sqlc.arg(label_id), sqlc.arg(name), sqlc.arg(named_at))
ON CONFLICT(scope, label_id) DO UPDATE SET name = excluded.name, named_at = excluded.named_at;

-- name: ListRepos :many
SELECT DISTINCT repo FROM jobs WHERE repo <> '' ORDER BY repo;

-- name: RestoreJob :exec
-- Writes a job's whole row, which a rebuild takes from the job's last event: an insert when the job
-- has no row, and an update of every column but its seq otherwise.
INSERT INTO jobs(id, source, origin, source_url, repo, base_branch, issue_number, title, state, agent, harness, model, effort, advisor, runs_on, vars, pr_number, previous_pr_number, created_by, human_commits, merged_at, merged_by, merged_by_user, created_at, updated_at, pr_state, pr_state_at, shipping, pr_opened_at, first_review_at, human_reviews, merge_gate_decision, merge_gate_risk, merge_gate_reason, merge_gate_at, gate_agreed, gate_too_loose, gate_too_strict, steward_retries, review_retries, pr_read_through, runner_lost_retries, run_failed_retries, usage_limit_retries, retry_at, usage_limit, resume_from_step, resume_checkpoint_run, merge_gate_head, push_held, push_allowed_by, holds_place, replied, gate_step, gate_message, gate_details, gate_waiting_since, gate_timeout_at, gate_decided_by, gate_decided_at, gate_decision, gate_reason, remaining_timeout_ms, parent_job_id, merge_sha, trace_id, factory_snapshot, base_sha, replay_of, trial, fork_of, acts_for, gate_head, spent_tokens, spent_usd, budget, over_budget, later_jobs, fixing_check, awaits_merge, sent_merge)
VALUES(sqlc.arg(id), sqlc.arg(source), sqlc.arg(origin), sqlc.arg(source_url), sqlc.arg(repo), sqlc.arg(base_branch), sqlc.arg(issue_number), sqlc.arg(title), sqlc.arg(state), sqlc.arg(agent), sqlc.arg(harness), sqlc.arg(model), sqlc.arg(effort), sqlc.arg(advisor), sqlc.arg(runs_on), sqlc.arg(vars), sqlc.arg(pr_number), sqlc.arg(previous_pr_number), sqlc.arg(created_by), sqlc.arg(human_commits), sqlc.arg(merged_at), sqlc.arg(merged_by), sqlc.arg(merged_by_user), sqlc.arg(created_at), sqlc.arg(updated_at), sqlc.arg(pr_state), sqlc.arg(pr_state_at), sqlc.arg(shipping), sqlc.arg(pr_opened_at), sqlc.arg(first_review_at), sqlc.arg(human_reviews), sqlc.arg(merge_gate_decision), sqlc.arg(merge_gate_risk), sqlc.arg(merge_gate_reason), sqlc.arg(merge_gate_at), sqlc.arg(gate_agreed), sqlc.arg(gate_too_loose), sqlc.arg(gate_too_strict), sqlc.arg(steward_retries), sqlc.arg(review_retries), sqlc.arg(pr_read_through), sqlc.arg(runner_lost_retries), sqlc.arg(run_failed_retries), sqlc.arg(usage_limit_retries), sqlc.arg(retry_at), sqlc.arg(usage_limit), sqlc.arg(resume_from_step), sqlc.arg(resume_checkpoint_run), sqlc.arg(merge_gate_head), sqlc.arg(push_held), sqlc.arg(push_allowed_by), sqlc.arg(holds_place), sqlc.arg(replied), sqlc.arg(gate_step), sqlc.arg(gate_message), sqlc.arg(gate_details), sqlc.arg(gate_waiting_since), sqlc.arg(gate_timeout_at), sqlc.arg(gate_decided_by), sqlc.arg(gate_decided_at), sqlc.arg(gate_decision), sqlc.arg(gate_reason), sqlc.arg(remaining_timeout_ms), sqlc.arg(parent_job_id), sqlc.arg(merge_sha), sqlc.arg(trace_id), sqlc.arg(factory_snapshot), sqlc.arg(base_sha), sqlc.arg(replay_of), sqlc.arg(trial), sqlc.arg(fork_of), sqlc.arg(acts_for), sqlc.arg(gate_head), sqlc.arg(spent_tokens), sqlc.arg(spent_usd), sqlc.arg(budget), sqlc.arg(over_budget), sqlc.arg(later_jobs), sqlc.arg(fixing_check), sqlc.arg(awaits_merge), sqlc.arg(sent_merge))
ON CONFLICT(id) DO UPDATE SET source = excluded.source, origin = excluded.origin, source_url = excluded.source_url, repo = excluded.repo, base_branch = excluded.base_branch, issue_number = excluded.issue_number, title = excluded.title, state = excluded.state, agent = excluded.agent, harness = excluded.harness, model = excluded.model, effort = excluded.effort, advisor = excluded.advisor, runs_on = excluded.runs_on, vars = excluded.vars, pr_number = excluded.pr_number, previous_pr_number = excluded.previous_pr_number, created_by = excluded.created_by, human_commits = excluded.human_commits, merged_at = excluded.merged_at, merged_by = excluded.merged_by, merged_by_user = excluded.merged_by_user, created_at = excluded.created_at, updated_at = excluded.updated_at, pr_state = excluded.pr_state, pr_state_at = excluded.pr_state_at, shipping = excluded.shipping, pr_opened_at = excluded.pr_opened_at, first_review_at = excluded.first_review_at, human_reviews = excluded.human_reviews, merge_gate_decision = excluded.merge_gate_decision, merge_gate_risk = excluded.merge_gate_risk, merge_gate_reason = excluded.merge_gate_reason, merge_gate_at = excluded.merge_gate_at, gate_agreed = excluded.gate_agreed, gate_too_loose = excluded.gate_too_loose, gate_too_strict = excluded.gate_too_strict, steward_retries = excluded.steward_retries, review_retries = excluded.review_retries, pr_read_through = excluded.pr_read_through, runner_lost_retries = excluded.runner_lost_retries, run_failed_retries = excluded.run_failed_retries, usage_limit_retries = excluded.usage_limit_retries, retry_at = excluded.retry_at, usage_limit = excluded.usage_limit, resume_from_step = excluded.resume_from_step, resume_checkpoint_run = excluded.resume_checkpoint_run, merge_gate_head = excluded.merge_gate_head, push_held = excluded.push_held, push_allowed_by = excluded.push_allowed_by, holds_place = excluded.holds_place, replied = excluded.replied, gate_step = excluded.gate_step, gate_message = excluded.gate_message, gate_details = excluded.gate_details, gate_waiting_since = excluded.gate_waiting_since, gate_timeout_at = excluded.gate_timeout_at, gate_decided_by = excluded.gate_decided_by, gate_decided_at = excluded.gate_decided_at, gate_decision = excluded.gate_decision, gate_reason = excluded.gate_reason, remaining_timeout_ms = excluded.remaining_timeout_ms, parent_job_id = excluded.parent_job_id, merge_sha = excluded.merge_sha, trace_id = excluded.trace_id, factory_snapshot = excluded.factory_snapshot, base_sha = excluded.base_sha, replay_of = excluded.replay_of, trial = excluded.trial, fork_of = excluded.fork_of, acts_for = excluded.acts_for, gate_head = excluded.gate_head, spent_tokens = excluded.spent_tokens, spent_usd = excluded.spent_usd, budget = excluded.budget, over_budget = excluded.over_budget, later_jobs = excluded.later_jobs, fixing_check = excluded.fixing_check, awaits_merge = excluded.awaits_merge, sent_merge = excluded.sent_merge;

-- name: ListJobTouches :many
-- A job's human touches, in a fixed order so two readings of the same touches compare equal.
SELECT * FROM human_touches WHERE job_id = sqlc.arg(job_id) ORDER BY at, kind, author;

-- name: ListJobsWithEvents :many
SELECT DISTINCT job_id FROM job_events ORDER BY job_id;

-- name: InsertOutbox :exec
-- A row whose key is there already is the same effect written again, so it adds none.
INSERT INTO outbox(job_id, kind, key, payload, created_at, next_attempt_at)
VALUES(sqlc.arg(job_id), sqlc.arg(kind), sqlc.arg(key), sqlc.arg(payload), sqlc.arg(created_at), sqlc.arg(created_at))
ON CONFLICT(key) DO NOTHING;

-- name: ClaimOutbox :many
-- Takes the oldest due rows of a kind by moving their next attempt out to claimed_until. The
-- conditions of the subquery are repeated on the update, so two workers that read the same rows
-- never both take one: the second finds it no longer due. A kind that is sent in order leaves a
-- row alone while an earlier row of its job and kind is not delivered.
UPDATE outbox SET next_attempt_at = sqlc.arg(claimed_until)
WHERE id IN (
    SELECT o.id FROM outbox o
    WHERE o.kind = sqlc.arg(kind) AND o.delivered_at IS NULL AND o.next_attempt_at <= sqlc.arg(now)
      AND (CAST(sqlc.arg(in_order) AS BIGINT) = 0 OR NOT EXISTS (
        SELECT 1 FROM outbox earlier WHERE earlier.job_id = o.job_id AND earlier.kind = o.kind AND earlier.id < o.id AND earlier.delivered_at IS NULL))
    ORDER BY o.id LIMIT CAST(sqlc.arg(page) AS BIGINT))
  AND delivered_at IS NULL AND next_attempt_at <= sqlc.arg(now)
RETURNING *;

-- name: MarkOutboxDelivered :exec
UPDATE outbox SET delivered_at = sqlc.arg(delivered_at), last_error = '' WHERE id = sqlc.arg(id) AND delivered_at IS NULL;

-- name: DropOutbox :exec
-- Matches only while the row is still under the worker's claim, as RetryOutbox does.
UPDATE outbox SET delivered_at = sqlc.arg(dropped_at), attempts = attempts + 1, last_error = sqlc.arg(last_error)
WHERE id = sqlc.arg(id) AND delivered_at IS NULL AND next_attempt_at = sqlc.arg(claimed_until);

-- name: RetryOutbox :exec
-- Records a failed attempt. It matches only while next_attempt_at is still the worker's claim, so
-- a worker whose claim ran out cannot cut short the claim of the worker that took the row next.
UPDATE outbox SET attempts = attempts + 1, last_error = sqlc.arg(last_error), next_attempt_at = sqlc.arg(next_attempt_at)
WHERE id = sqlc.arg(id) AND delivered_at IS NULL AND next_attempt_at = sqlc.arg(claimed_until);

-- name: GetOutboxBacklog :many
-- The rows of each kind not yet delivered, and the earliest time one of them became due by now,
-- empty when none is due. It reads only idx_outbox_due.
SELECT kind, CAST(COUNT(*) AS BIGINT) AS undelivered,
    CAST(COALESCE(MIN(CASE WHEN next_attempt_at <= sqlc.arg(now) THEN next_attempt_at END), '') AS TEXT) AS oldest_due
FROM outbox WHERE delivered_at IS NULL GROUP BY kind ORDER BY kind;

-- name: ListJobOutbox :many
SELECT * FROM outbox WHERE job_id = sqlc.arg(job_id) ORDER BY id;

-- name: DeleteJobOutbox :exec
DELETE FROM outbox WHERE job_id = sqlc.arg(job_id);

-- name: ListKeptSnapshots :many
-- The factory snapshots that jobs keep for every run, which eval jobs do.
SELECT DISTINCT factory_snapshot FROM jobs WHERE factory_snapshot <> '';

-- name: ListEvals :many
-- An eval is the eval jobs that keep one snapshot, and it is as new as the first of them.
SELECT factory_snapshot FROM jobs WHERE factory_snapshot <> ''
GROUP BY factory_snapshot ORDER BY MIN(created_at) DESC, factory_snapshot DESC LIMIT CAST(sqlc.arg(page) AS BIGINT);
