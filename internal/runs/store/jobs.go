package runstore

import (
	"context"
	"database/sql"

	"github.com/LeonBerner/jidoka/internal/runs"
	"github.com/LeonBerner/jidoka/internal/runs/store/internal/sqlitedb"
)

// ActiveCount counts a job's queued and running runs, inside the caller's
// transaction tx. A job's active runs only grow while the caller holds the
// job's row, so the count stays true until the transaction ends.
func (s *Store) ActiveCount(ctx context.Context, tx *sql.Tx, jobID string) (int, error) {
	active, err := s.bind(tx).CountActiveRuns(ctx, sqlitedb.CountActiveRunsParams{JobID: jobID, Queued: string(runs.Queued), Running: string(runs.Running)})
	return int(active), err
}

func (s *Store) RunningJobIDs(ctx context.Context) (map[string]bool, error) {
	ids, err := s.pool.ListRunningJobs(ctx, string(runs.Running))
	return set(ids), err
}

func (s *Store) RunningJobIDsTx(ctx context.Context, tx *sql.Tx) (map[string]bool, error) {
	ids, err := s.bind(tx).ListRunningJobs(ctx, string(runs.Running))
	return set(ids), err
}

func set(ids []string) map[string]bool {
	found := make(map[string]bool, len(ids))
	for _, id := range ids {
		found[id] = true
	}
	return found
}

// The caller of DeleteForJob holds the job's row and has checked that no run
// of it is active.
func (s *Store) DeleteForJob(ctx context.Context, tx *sql.Tx, jobID string) error {
	queries := s.bind(tx)
	for _, remove := range []func(context.Context, string) error{
		queries.DeleteJobEvents,
		queries.DeleteJobProgress,
		queries.DeleteJobStages,
		queries.DeleteJobPatches,
		queries.DeleteJobCheckpoints,
		queries.DeleteJobRuns,
	} {
		if err := remove(ctx, jobID); err != nil {
			return err
		}
	}
	return nil
}
