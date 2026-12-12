-- +goose Up
-- needs_you is no longer a job state, so the one-active-job-per-issue index no longer lists it.
DROP INDEX one_active_job_per_issue;
CREATE UNIQUE INDEX one_active_job_per_issue ON jobs(repo, issue_number)
  WHERE issue_number IS NOT NULL AND state IN ('working','waiting','pr_ready');
