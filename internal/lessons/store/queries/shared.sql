-- name: ListReadsSince :many
-- The merged jobs a pass has read that merged at or after since.
SELECT job_id, merged_at FROM lesson_reads WHERE merged_at >= sqlc.arg(since);

-- name: AddRead :exec
INSERT INTO lesson_reads(job_id, merged_at, read_at)
VALUES(sqlc.arg(job_id), sqlc.arg(merged_at), sqlc.arg(read_at))
ON CONFLICT(job_id, merged_at) DO NOTHING;

-- name: AddEvidence :exec
-- Keeps evidence read before as it is, lesson and all, so reading a job again changes nothing.
INSERT INTO lesson_evidence(id, lesson_id, job_id, repo, kind, author, url, pr_url, quote, at)
VALUES(sqlc.arg(id), '', sqlc.arg(job_id), sqlc.arg(repo), sqlc.arg(kind), sqlc.arg(author), sqlc.arg(url), sqlc.arg(pr_url), sqlc.arg(quote), sqlc.arg(at))
ON CONFLICT(id) DO NOTHING;

-- name: PutEvidence :exec
-- Puts evidence in a lesson.
INSERT INTO lesson_evidence(id, lesson_id, job_id, repo, kind, author, url, pr_url, quote, at)
VALUES(sqlc.arg(id), sqlc.arg(lesson_id), sqlc.arg(job_id), sqlc.arg(repo), sqlc.arg(kind), sqlc.arg(author), sqlc.arg(url), sqlc.arg(pr_url), sqlc.arg(quote), sqlc.arg(at))
ON CONFLICT(id) DO UPDATE SET lesson_id = excluded.lesson_id;

-- name: ListFreeEvidence :many
-- The evidence no lesson holds, from at or after since, oldest first.
SELECT id, lesson_id, job_id, repo, kind, author, url, pr_url, quote, at
FROM lesson_evidence WHERE lesson_id = '' AND at >= sqlc.arg(since)
ORDER BY at, id;

-- name: ListLessons :many
SELECT id, statement, change, state, scope, proposed_in, CAST(proposed_jobs AS BIGINT) AS proposed_jobs, last_evidence_at
FROM lessons WHERE state = sqlc.arg(state)
ORDER BY id;

-- name: ListLessonEvidence :many
-- The evidence of every lesson in a state, by lesson, oldest first.
SELECT id, lesson_id, job_id, repo, kind, author, url, pr_url, quote, at
FROM lesson_evidence WHERE lesson_id IN (SELECT lessons.id FROM lessons WHERE lessons.state = sqlc.arg(state))
ORDER BY lesson_id, at, id;

-- name: PutLesson :exec
INSERT INTO lessons(id, statement, change, state, scope, proposed_in, proposed_jobs, last_evidence_at, updated_at)
VALUES(sqlc.arg(id), sqlc.arg(statement), sqlc.arg(change), sqlc.arg(state), sqlc.arg(scope), sqlc.arg(proposed_in), CAST(sqlc.arg(proposed_jobs) AS BIGINT), sqlc.arg(last_evidence_at), sqlc.arg(updated_at))
ON CONFLICT(id) DO UPDATE SET statement = excluded.statement, change = excluded.change, state = excluded.state, scope = excluded.scope,
  proposed_in = excluded.proposed_in, proposed_jobs = excluded.proposed_jobs, last_evidence_at = excluded.last_evidence_at, updated_at = excluded.updated_at;

-- name: SettleLesson :exec
-- Moves a lesson on only from the state it was read in, so two settles never undo each other.
UPDATE lessons SET state = sqlc.arg(state), updated_at = sqlc.arg(updated_at)
WHERE id = sqlc.arg(id) AND state = sqlc.arg(from_state);
