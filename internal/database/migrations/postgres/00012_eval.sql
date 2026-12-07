-- +goose Up
-- What a run's branch held beyond the commit its job started from when the run ended, as the
-- runner measured it: that commit, and the files changed and the lines added and deleted. NULL
-- counts mean the runner measured nothing, such as for a run with no git repository, or one
-- that ended before these columns.
ALTER TABLE runs ADD COLUMN base_sha TEXT NOT NULL DEFAULT '';
ALTER TABLE runs ADD COLUMN files_changed BIGINT;
ALTER TABLE runs ADD COLUMN additions BIGINT;
ALTER TABLE runs ADD COLUMN deletions BIGINT;
-- What an eval job keeps for every one of its runs: the factory snapshot it replays with, and
-- the commit it starts from. Both are empty for any other job, which runs with the factory that
-- is current when a run is queued, from its base branch's tip. A job event's snapshot written
-- before these columns reads back as the same empty text, so no stored snapshot needs rewriting.
ALTER TABLE jobs ADD COLUMN factory_snapshot TEXT NOT NULL DEFAULT '';
ALTER TABLE jobs ADD COLUMN base_sha TEXT NOT NULL DEFAULT '';
-- The job an eval job replays. Empty for any other job.
ALTER TABLE jobs ADD COLUMN replay_of TEXT NOT NULL DEFAULT '';
CREATE INDEX jobs_factory_snapshot ON jobs(factory_snapshot) WHERE factory_snapshot <> '';
