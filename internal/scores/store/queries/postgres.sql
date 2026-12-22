-- name: ListScores :many
-- The scores a filter matches, newest first. The repos are a JSON array, which counts unless
-- every_repo is 1. An empty pipeline, since or until matches all.
SELECT scorer_job_id, job_id, repo, pipeline, model, CAST(score AS BIGINT) AS score, summary, scored_at FROM scores
WHERE (CAST(sqlc.arg(every_repo) AS BIGINT) = 1 OR repo IN (SELECT jsonb_array_elements_text(CAST(CAST(sqlc.arg(repos) AS TEXT) AS JSONB))))
  AND (CAST(sqlc.arg(pipeline) AS TEXT) = '' OR pipeline = sqlc.arg(pipeline))
  AND (CAST(sqlc.arg(since) AS TEXT) = '' OR scored_at >= sqlc.arg(since))
  AND (CAST(sqlc.arg(until) AS TEXT) = '' OR scored_at < sqlc.arg(until))
ORDER BY scored_at DESC, scorer_job_id
LIMIT CAST(sqlc.arg(page_limit) AS BIGINT) OFFSET CAST(sqlc.arg(page_offset) AS BIGINT);
