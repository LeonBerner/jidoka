-- +goose Up

-- fork_of names the job that a forked job tries again another way. A forked job starts from
-- base_sha, the commit that the other job started from. It is empty for any other job.
ALTER TABLE jobs ADD COLUMN fork_of TEXT NOT NULL DEFAULT '';
CREATE INDEX idx_jobs_fork_of ON jobs(fork_of) WHERE fork_of <> '';
