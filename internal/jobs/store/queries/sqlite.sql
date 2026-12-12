-- name: LockJob :one
-- SQLite locks the whole database for a writing transaction, so it has no row locks.
SELECT * FROM jobs WHERE id = sqlc.arg(id);

-- name: ListJobsByID :many
-- Reads the jobs of a JSON array of IDs, in no order.
SELECT * FROM jobs WHERE id IN (SELECT value FROM json_each(CAST(sqlc.arg(ids) AS TEXT)));

-- name: LockJobToClaim :one
-- Reads the first job of a JSON array of IDs, in the array's order. SQLite has one writer at a
-- time, so a claim never meets another's lock on a row.
SELECT jobs.* FROM jobs
JOIN json_each(CAST(sqlc.arg(ids) AS TEXT)) AS candidate ON candidate.value = jobs.id
ORDER BY candidate.key
LIMIT 1;

-- name: LockPlaces :exec
-- Takes the lock on a project's places. SQLite has one writer at a time, so a claim already holds
-- it, and two claims never count a project's places at once.
SELECT LOWER(sqlc.arg(repo));

-- name: LockJobsForPrune :many
-- Reads whether each of a JSON array of jobs is protected (the rule of ListProtectedJobs) and
-- which checkpoint it resumes from. SQLite locks the whole database for a writing transaction,
-- so it has no row locks.
SELECT id, CAST(CASE WHEN state IN (sqlc.arg(working), sqlc.arg(waiting), sqlc.arg(pr_ready)) OR gate_waiting_since IS NOT NULL OR COALESCE(gate_step, '') <> '' THEN 1 ELSE 0 END AS BIGINT) AS protected, resume_checkpoint_run
FROM jobs WHERE id IN (SELECT value FROM json_each(CAST(sqlc.arg(ids) AS TEXT))) ORDER BY id;

-- name: ClearSnapshots :execrows
-- Empties the snapshot of every event written before a time, except the newest event of its
-- job, unless the job is one of a JSON array of protected jobs. A job's projection is the
-- snapshot of its newest event, so no other snapshot is read again.
UPDATE job_events SET job = ''
WHERE job_events.job <> '' AND job_events.at < sqlc.arg(before)
  AND job_events.job_id NOT IN (SELECT value FROM json_each(CAST(sqlc.arg(protected_jobs) AS TEXT)))
  AND job_events.seq < (SELECT MAX(newest.seq) FROM job_events newest WHERE newest.job_id = job_events.job_id);

-- name: CountJobs :one
-- The jobs a filter matches. The states are a JSON array of names, which may include running
-- and queued, the working jobs that do and do not have a run running. An empty array matches
-- every state. The running jobs are a JSON array of IDs. An empty repo or origin matches all.
-- The next four statements filter the same way.
SELECT CAST(COUNT(*) AS BIGINT) FROM jobs
WHERE (json_array_length(CAST(sqlc.arg(states) AS TEXT)) = 0
    OR state IN (SELECT value FROM json_each(CAST(sqlc.arg(states) AS TEXT)))
    OR (state = 'working' AND 'running' IN (SELECT value FROM json_each(CAST(sqlc.arg(states) AS TEXT))) AND id IN (SELECT value FROM json_each(CAST(sqlc.arg(running) AS TEXT))))
    OR (state = 'working' AND 'queued' IN (SELECT value FROM json_each(CAST(sqlc.arg(states) AS TEXT))) AND id NOT IN (SELECT value FROM json_each(CAST(sqlc.arg(running) AS TEXT)))))
  AND (CAST(sqlc.arg(repo) AS TEXT) = '' OR repo = sqlc.arg(repo))
  AND (CAST(sqlc.arg(origin) AS TEXT) = '' OR origin = sqlc.arg(origin));

-- name: ListJobsNewestCreated :many
SELECT * FROM jobs
WHERE (json_array_length(CAST(sqlc.arg(states) AS TEXT)) = 0
    OR state IN (SELECT value FROM json_each(CAST(sqlc.arg(states) AS TEXT)))
    OR (state = 'working' AND 'running' IN (SELECT value FROM json_each(CAST(sqlc.arg(states) AS TEXT))) AND id IN (SELECT value FROM json_each(CAST(sqlc.arg(running) AS TEXT))))
    OR (state = 'working' AND 'queued' IN (SELECT value FROM json_each(CAST(sqlc.arg(states) AS TEXT))) AND id NOT IN (SELECT value FROM json_each(CAST(sqlc.arg(running) AS TEXT)))))
  AND (CAST(sqlc.arg(repo) AS TEXT) = '' OR repo = sqlc.arg(repo))
  AND (CAST(sqlc.arg(origin) AS TEXT) = '' OR origin = sqlc.arg(origin))
ORDER BY created_at DESC, id DESC LIMIT CAST(sqlc.arg(page_limit) AS BIGINT) OFFSET CAST(sqlc.arg(page_offset) AS BIGINT);

-- name: ListJobsLastUpdated :many
SELECT * FROM jobs
WHERE (json_array_length(CAST(sqlc.arg(states) AS TEXT)) = 0
    OR state IN (SELECT value FROM json_each(CAST(sqlc.arg(states) AS TEXT)))
    OR (state = 'working' AND 'running' IN (SELECT value FROM json_each(CAST(sqlc.arg(states) AS TEXT))) AND id IN (SELECT value FROM json_each(CAST(sqlc.arg(running) AS TEXT))))
    OR (state = 'working' AND 'queued' IN (SELECT value FROM json_each(CAST(sqlc.arg(states) AS TEXT))) AND id NOT IN (SELECT value FROM json_each(CAST(sqlc.arg(running) AS TEXT)))))
  AND (CAST(sqlc.arg(repo) AS TEXT) = '' OR repo = sqlc.arg(repo))
  AND (CAST(sqlc.arg(origin) AS TEXT) = '' OR origin = sqlc.arg(origin))
ORDER BY updated_at DESC, id DESC LIMIT CAST(sqlc.arg(page_limit) AS BIGINT) OFFSET CAST(sqlc.arg(page_offset) AS BIGINT);

-- name: ListActiveJobs :many
-- The jobs of a filter that are working, waiting or in review, oldest first.
SELECT * FROM jobs
WHERE state IN ('working', 'waiting', 'pr_ready')
  AND (json_array_length(CAST(sqlc.arg(states) AS TEXT)) = 0
    OR state IN (SELECT value FROM json_each(CAST(sqlc.arg(states) AS TEXT)))
    OR (state = 'working' AND 'running' IN (SELECT value FROM json_each(CAST(sqlc.arg(states) AS TEXT))) AND id IN (SELECT value FROM json_each(CAST(sqlc.arg(running) AS TEXT))))
    OR (state = 'working' AND 'queued' IN (SELECT value FROM json_each(CAST(sqlc.arg(states) AS TEXT))) AND id NOT IN (SELECT value FROM json_each(CAST(sqlc.arg(running) AS TEXT)))))
  AND (CAST(sqlc.arg(repo) AS TEXT) = '' OR repo = sqlc.arg(repo))
  AND (CAST(sqlc.arg(origin) AS TEXT) = '' OR origin = sqlc.arg(origin))
ORDER BY created_at ASC, id ASC;

-- name: CountFinishedJobs :one
-- The jobs of a filter that are none of working, waiting or in review.
SELECT CAST(COUNT(*) AS BIGINT) FROM jobs
WHERE state NOT IN ('working', 'waiting', 'pr_ready')
  AND (json_array_length(CAST(sqlc.arg(states) AS TEXT)) = 0
    OR state IN (SELECT value FROM json_each(CAST(sqlc.arg(states) AS TEXT)))
    OR (state = 'working' AND 'running' IN (SELECT value FROM json_each(CAST(sqlc.arg(states) AS TEXT))) AND id IN (SELECT value FROM json_each(CAST(sqlc.arg(running) AS TEXT))))
    OR (state = 'working' AND 'queued' IN (SELECT value FROM json_each(CAST(sqlc.arg(states) AS TEXT))) AND id NOT IN (SELECT value FROM json_each(CAST(sqlc.arg(running) AS TEXT)))))
  AND (CAST(sqlc.arg(repo) AS TEXT) = '' OR repo = sqlc.arg(repo))
  AND (CAST(sqlc.arg(origin) AS TEXT) = '' OR origin = sqlc.arg(origin));

-- name: ListFinishedJobs :many
-- The most recently updated jobs of a filter that are none of working, waiting or in review.
SELECT * FROM jobs
WHERE state NOT IN ('working', 'waiting', 'pr_ready')
  AND (json_array_length(CAST(sqlc.arg(states) AS TEXT)) = 0
    OR state IN (SELECT value FROM json_each(CAST(sqlc.arg(states) AS TEXT)))
    OR (state = 'working' AND 'running' IN (SELECT value FROM json_each(CAST(sqlc.arg(states) AS TEXT))) AND id IN (SELECT value FROM json_each(CAST(sqlc.arg(running) AS TEXT))))
    OR (state = 'working' AND 'queued' IN (SELECT value FROM json_each(CAST(sqlc.arg(states) AS TEXT))) AND id NOT IN (SELECT value FROM json_each(CAST(sqlc.arg(running) AS TEXT)))))
  AND (CAST(sqlc.arg(repo) AS TEXT) = '' OR repo = sqlc.arg(repo))
  AND (CAST(sqlc.arg(origin) AS TEXT) = '' OR origin = sqlc.arg(origin))
ORDER BY updated_at DESC, id DESC LIMIT CAST(sqlc.arg(page_limit) AS BIGINT);

-- name: CountJobsByState :many
-- How many jobs of a repo and origin are in each state, and how many of those have a run
-- running, given as a JSON array of job IDs. An empty repo or origin matches all.
SELECT state, CAST(COUNT(*) AS BIGINT) AS total,
  CAST(COUNT(CASE WHEN id IN (SELECT value FROM json_each(CAST(sqlc.arg(running) AS TEXT))) THEN 1 END) AS BIGINT) AS running
FROM jobs
WHERE (CAST(sqlc.arg(repo) AS TEXT) = '' OR repo = sqlc.arg(repo)) AND (CAST(sqlc.arg(origin) AS TEXT) = '' OR origin = sqlc.arg(origin))
GROUP BY state;

-- name: CountQueuedSpecs :many
-- How many of a JSON array of jobs there are for each pipeline, harness, model and runs_on.
SELECT agent, harness, model, runs_on, CAST(COUNT(*) AS BIGINT) AS waiting
FROM jobs WHERE id IN (SELECT value FROM json_each(CAST(sqlc.arg(ids) AS TEXT)))
GROUP BY agent, harness, model, runs_on ORDER BY agent, harness, model, runs_on;

-- name: ListJobFactsByID :many
-- The facts of each of a JSON array of jobs, in the order they were made. An empty repo matches all.
SELECT id, source, origin, repo, agent, state, created_at, updated_at, pr_opened_at, merged_at, first_review_at, pr_state, human_reviews, human_commits, steward_retries, merge_gate_decision, merge_gate_risk, merge_gate_reason
FROM jobs
WHERE id IN (SELECT value FROM json_each(CAST(sqlc.arg(ids) AS TEXT))) AND (CAST(sqlc.arg(repo) AS TEXT) = '' OR repo = sqlc.arg(repo))
ORDER BY seq;

-- name: ListTouches :many
-- The human touches of each of a JSON array of jobs.
SELECT job_id, kind, at FROM human_touches WHERE job_id IN (SELECT value FROM json_each(CAST(sqlc.arg(job_ids) AS TEXT)));

-- name: ListFeedbackRounds :many
-- How many runs took in a comment or a review, for each of a JSON array of jobs that has one.
SELECT job_id, CAST(COUNT(DISTINCT consumed_by_run) AS BIGINT) AS rounds
FROM job_entries
WHERE job_id IN (SELECT value FROM json_each(CAST(sqlc.arg(job_ids) AS TEXT))) AND kind IN ('comment', 'review') AND consumed_by_run IS NOT NULL
GROUP BY job_id;

-- name: ListEvalJobs :many
-- The eval jobs that keep any of a JSON array of factory snapshots, oldest first: the jobs of
-- those evals.
SELECT * FROM jobs WHERE factory_snapshot IN (SELECT value FROM json_each(CAST(sqlc.arg(factory_snapshots) AS TEXT))) AND factory_snapshot <> '' ORDER BY created_at, id;

-- name: ListFinishedJobsOf :many
-- One page of the jobs of a JSON array of pipelines that finished their work, done, pr_ready or
-- failed, newest first. Eval jobs are left out.
SELECT id FROM jobs
WHERE agent IN (SELECT value FROM json_each(CAST(sqlc.arg(pipelines) AS TEXT))) AND state IN ('done', 'pr_ready', 'failed') AND source <> 'eval'
ORDER BY seq DESC LIMIT CAST(sqlc.arg(page) AS BIGINT) OFFSET CAST(sqlc.arg(skip) AS BIGINT);

-- name: ListJobMoves :many
-- The type and body of every event of a JSON array of jobs, each job's oldest first.
SELECT job_id, type, body FROM job_events WHERE job_id IN (SELECT value FROM json_each(CAST(sqlc.arg(job_ids) AS TEXT))) ORDER BY job_id, seq;
