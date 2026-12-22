-- name: PutScore :exec
-- A scorer job has one score, so a completion sent twice or a retried job replaces it.
INSERT INTO scores(scorer_job_id, job_id, repo, pipeline, model, score, summary, scored_at)
VALUES(sqlc.arg(scorer_job_id), sqlc.arg(job_id), sqlc.arg(repo), sqlc.arg(pipeline), sqlc.arg(model), CAST(sqlc.arg(score) AS BIGINT), sqlc.arg(summary), sqlc.arg(scored_at))
ON CONFLICT(scorer_job_id) DO UPDATE SET job_id = excluded.job_id, repo = excluded.repo, pipeline = excluded.pipeline, model = excluded.model,
  score = excluded.score, summary = excluded.summary, scored_at = excluded.scored_at;
