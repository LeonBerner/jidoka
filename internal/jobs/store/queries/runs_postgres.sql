-- name: LockRun :one
-- Locks the row until the transaction ends, so two completions of one run, a
-- heartbeat and a completion, or a cancel and a claim queue up one behind the other.
SELECT status, cancel_requested_at FROM runs WHERE id = sqlc.arg(id) FOR UPDATE;

-- name: ListQueuedRuns :many
-- The harnesses are a JSON array of names.
SELECT id, job_id, kind, reviewer, harness, runner, status, tokens, cost, report, started_at, ended_at,
  CAST(CASE WHEN EXISTS(SELECT 1 FROM run_patches WHERE run_patches.run = runs.id) THEN 1 ELSE 0 END AS BIGINT) AS has_patch,
  CAST(CASE WHEN EXISTS(SELECT 1 FROM run_checkpoints WHERE run_checkpoints.run = runs.id) THEN 1 ELSE 0 END AS BIGINT) AS has_checkpoint,
  failed_step, resume_from_step, checkpoint_run_id, cancel_requested_at, factory_snapshot, head_sha, queued_at, queue_timeout_at, route, home_repo, home_sha
FROM runs
WHERE status = sqlc.arg(status) AND kind = 'agent' AND harness IN (SELECT jsonb_array_elements_text(CAST(CAST(sqlc.arg(harnesses) AS TEXT) AS JSONB)))
ORDER BY seq ASC, id ASC LIMIT CAST(sqlc.arg(page_limit) AS BIGINT) OFFSET CAST(sqlc.arg(page_offset) AS BIGINT);

-- name: ListJobsToPrune :many
-- The jobs after an ID that have a run that ended before a time and still holds events, a patch
-- or progress. A job with an active run, or in a JSON array of protected jobs, is left out.
SELECT DISTINCT r.job_id FROM runs r
WHERE r.job_id > sqlc.arg(after)
  AND r.status NOT IN (sqlc.arg(queued), sqlc.arg(running))
  AND r.ended_at IS NOT NULL
  AND r.ended_at < sqlc.arg(before)
  AND r.job_id NOT IN (SELECT jsonb_array_elements_text(CAST(CAST(sqlc.arg(protected_jobs) AS TEXT) AS JSONB)))
  AND NOT EXISTS (SELECT 1 FROM runs ar WHERE ar.job_id = r.job_id AND ar.status IN (sqlc.arg(queued), sqlc.arg(running)))
  AND (EXISTS (SELECT 1 FROM run_activity_events e WHERE e.run = r.id)
    OR EXISTS (SELECT 1 FROM run_patches p WHERE p.run = r.id)
    OR EXISTS (SELECT 1 FROM run_progress g WHERE g.run = r.id))
ORDER BY r.job_id LIMIT CAST(sqlc.arg(page) AS BIGINT);

-- name: ListExpiredCheckpoints :many
-- The checkpoints after a run's ID whose run ended before a time, with their jobs. It leaves out
-- the same jobs as ListJobsToPrune.
SELECT r.id, r.job_id FROM runs r
JOIN run_checkpoints c ON c.run = r.id
WHERE r.id > sqlc.arg(after)
  AND r.status NOT IN (sqlc.arg(queued), sqlc.arg(running))
  AND r.ended_at IS NOT NULL
  AND r.ended_at < sqlc.arg(before)
  AND r.job_id NOT IN (SELECT jsonb_array_elements_text(CAST(CAST(sqlc.arg(protected_jobs) AS TEXT) AS JSONB)))
  AND NOT EXISTS (SELECT 1 FROM runs ar WHERE ar.job_id = r.job_id AND ar.status IN (sqlc.arg(queued), sqlc.arg(running)))
ORDER BY r.id LIMIT CAST(sqlc.arg(page) AS BIGINT);

-- name: PruneEvents :execrows
-- Deletes the activity events of the runs of a JSON array of jobs that ended before a time,
-- unless the job has an active run. The next two statements prune the same way.
DELETE FROM run_activity_events WHERE run IN (
  SELECT r.id FROM runs r
  WHERE r.status NOT IN (sqlc.arg(queued), sqlc.arg(running))
    AND r.ended_at IS NOT NULL
    AND r.ended_at < sqlc.arg(before)
    AND r.job_id IN (SELECT jsonb_array_elements_text(CAST(CAST(sqlc.arg(jobs) AS TEXT) AS JSONB)))
    AND NOT EXISTS (SELECT 1 FROM runs ar WHERE ar.job_id = r.job_id AND ar.status IN (sqlc.arg(queued), sqlc.arg(running))));

-- name: PrunePatches :execrows
DELETE FROM run_patches WHERE run IN (
  SELECT r.id FROM runs r
  WHERE r.status NOT IN (sqlc.arg(queued), sqlc.arg(running))
    AND r.ended_at IS NOT NULL
    AND r.ended_at < sqlc.arg(before)
    AND r.job_id IN (SELECT jsonb_array_elements_text(CAST(CAST(sqlc.arg(jobs) AS TEXT) AS JSONB)))
    AND NOT EXISTS (SELECT 1 FROM runs ar WHERE ar.job_id = r.job_id AND ar.status IN (sqlc.arg(queued), sqlc.arg(running))));

-- name: PruneProgress :execrows
DELETE FROM run_progress WHERE run IN (
  SELECT r.id FROM runs r
  WHERE r.status NOT IN (sqlc.arg(queued), sqlc.arg(running))
    AND r.ended_at IS NOT NULL
    AND r.ended_at < sqlc.arg(before)
    AND r.job_id IN (SELECT jsonb_array_elements_text(CAST(CAST(sqlc.arg(jobs) AS TEXT) AS JSONB)))
    AND NOT EXISTS (SELECT 1 FROM runs ar WHERE ar.job_id = r.job_id AND ar.status IN (sqlc.arg(queued), sqlc.arg(running))));

-- name: NextRunToCompact :one
-- The oldest run that ended before a time and whose output is not compacted yet, unless its job
-- is one of a JSON array of protected jobs or has an active run. The search goes on after the run
-- that it found before.
SELECT r.id, r.job_id, r.ended_at FROM runs r
WHERE r.output_compacted = 0
  AND r.ended_at >= sqlc.arg(after_ended)
  AND (r.ended_at > sqlc.arg(after_ended) OR r.id > sqlc.arg(after))
  AND r.status NOT IN (sqlc.arg(queued), sqlc.arg(running))
  AND r.ended_at IS NOT NULL
  AND r.ended_at < sqlc.arg(before)
  AND r.job_id NOT IN (SELECT jsonb_array_elements_text(CAST(CAST(sqlc.arg(protected_jobs) AS TEXT) AS JSONB)))
  AND NOT EXISTS (SELECT 1 FROM runs ar WHERE ar.job_id = r.job_id AND ar.status IN (sqlc.arg(queued), sqlc.arg(running)))
ORDER BY r.ended_at, r.id
LIMIT 1;

-- name: DeleteEvents :exec
-- The sequences are a JSON array.
DELETE FROM run_activity_events
WHERE run = sqlc.arg(run) AND sequence IN (SELECT CAST(jsonb_array_elements_text(CAST(CAST(sqlc.arg(sequences) AS TEXT) AS JSONB)) AS BIGINT));

-- name: DeleteCheckpoints :execrows
-- The run IDs are a JSON array.
DELETE FROM run_checkpoints WHERE run IN (SELECT jsonb_array_elements_text(CAST(CAST(sqlc.arg(run_ids) AS TEXT) AS JSONB)));

-- name: ListJobChanges :many
-- The job IDs are a JSON array. A run that measured no change is left out.
SELECT job_id, base_sha, CAST(files_changed AS BIGINT) AS files_changed, CAST(additions AS BIGINT) AS additions, CAST(deletions AS BIGINT) AS deletions
FROM runs WHERE job_id IN (SELECT jsonb_array_elements_text(CAST(CAST(sqlc.arg(job_ids) AS TEXT) AS JSONB))) AND files_changed IS NOT NULL
ORDER BY job_id, seq, id;

-- name: ListStartedRuns :many
-- The job IDs are a JSON array. A run that is still going has no end.
SELECT id, job_id, started_at, ended_at, tokens, cost, holdout
FROM runs WHERE job_id IN (SELECT jsonb_array_elements_text(CAST(CAST(sqlc.arg(job_ids) AS TEXT) AS JSONB))) AND started_at IS NOT NULL
ORDER BY job_id, seq, id;

-- name: ListJobTotals :many
-- The job IDs are a JSON array. The cost means nothing when no run reported one.
SELECT job_id, CAST(COALESCE(SUM(tokens), 0) AS BIGINT) AS tokens, CAST(COALESCE(SUM(cost), 0) AS DOUBLE PRECISION) AS cost, CAST(COUNT(cost) AS BIGINT) AS costed
FROM runs WHERE job_id IN (SELECT jsonb_array_elements_text(CAST(CAST(sqlc.arg(job_ids) AS TEXT) AS JSONB)))
GROUP BY job_id;
