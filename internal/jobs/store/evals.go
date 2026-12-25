package jobstore

import (
	"context"

	"github.com/LeonBerner/jidoka/internal/jobs/record"
	"github.com/LeonBerner/jidoka/internal/jobs/store/internal/sqlitedb"
)

// An eval is as new as its first eval job.
func (s *Store) Evals(ctx context.Context, limit int) ([]string, error) {
	return s.pool.ListEvals(ctx, int64(limit))
}

func (s *Store) EvalJobs(ctx context.Context, hashes ...string) ([]record.Job, error) {
	return toJobs(s.pool.ListEvalJobs(ctx, names(hashes)))
}

// FinishedJobsOf leaves out eval jobs, so these are the jobs an eval may replay.
func (s *Store) FinishedJobsOf(ctx context.Context, pipelines []string, skip, limit int) ([]string, error) {
	return s.pool.ListFinishedJobsOf(ctx, sqlitedb.ListFinishedJobsOfParams{Pipelines: names(pipelines), Skip: int64(skip), Page: int64(limit)})
}
