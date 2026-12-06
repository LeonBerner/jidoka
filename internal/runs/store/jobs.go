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

// ActiveAgentJobs returns the jobs that have a queued or running agent run,
// inside the caller's transaction tx.
func (s *Store) ActiveAgentJobs(ctx context.Context, tx *sql.Tx) (map[string]bool, error) {
	ids, err := s.bind(tx).ListActiveAgentJobs(ctx, sqlitedb.ListActiveAgentJobsParams{Kind: KindAgent, Queued: string(runs.Queued), Running: string(runs.Running)})
	return set(ids), err
}

// QueuedAgentJobs returns the jobs that have a queued agent run, inside the
// caller's transaction tx. A job has at most one.
func (s *Store) QueuedAgentJobs(ctx context.Context, tx *sql.Tx) ([]string, error) {
	return s.bind(tx).ListQueuedAgentJobs(ctx, sqlitedb.ListQueuedAgentJobsParams{Kind: KindAgent, Status: string(runs.Queued)})
}

// RunningJobIDs returns the jobs that have a run running.
func (s *Store) RunningJobIDs(ctx context.Context) (map[string]bool, error) {
	ids, err := s.pool.ListRunningJobs(ctx, string(runs.Running))
	return set(ids), err
}

// RunningJobIDsTx is RunningJobIDs inside the caller's transaction tx.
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

// AgentRunsSince counts a job's agent runs from the run with ID since on, that
// run included.
func (s *Store) AgentRunsSince(ctx context.Context, jobID, since string) (int, error) {
	count, err := s.pool.CountAgentRunsSince(ctx, sqlitedb.CountAgentRunsSinceParams{JobID: jobID, Kind: KindAgent, Since: since})
	return int(count), err
}

// DeleteForJob removes every run of a job and everything they saved, inside
// the caller's transaction tx. The caller holds the job's row and has checked
// that no run of it is active.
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
