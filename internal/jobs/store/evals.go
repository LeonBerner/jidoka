package jobstore

import (
	"context"

	"github.com/LeonBerner/jidoka/internal/jobs/store/internal/sqlitedb"
)

// The reads in this file serve evals, each of which is the eval jobs that keep
// one factory snapshot.

// Evals lists the factory snapshots of the newest evals, at most limit of
// them, newest first. An eval is as new as its first eval job.
func (s *Store) Evals(ctx context.Context, limit int) ([]string, error) {
	return s.pool.ListEvals(ctx, int64(limit))
}

// EvalJobs lists the eval jobs that keep any of the factory snapshots hashes,
// oldest first: the jobs of those evals.
func (s *Store) EvalJobs(ctx context.Context, hashes ...string) ([]Job, error) {
	return toJobs(s.pool.ListEvalJobs(ctx, names(hashes)))
}

// FinishedJobsOf lists the IDs of up to limit jobs of pipelines that finished
// their work, done, pr_ready or failed, newest first, after the newest skip of
// them. It leaves out eval jobs, so these are the jobs an eval may replay.
func (s *Store) FinishedJobsOf(ctx context.Context, pipelines []string, skip, limit int) ([]string, error) {
	return s.pool.ListFinishedJobsOf(ctx, sqlitedb.ListFinishedJobsOfParams{Pipelines: names(pipelines), Skip: int64(skip), Page: int64(limit)})
}
