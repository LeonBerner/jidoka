package jobstore

import (
	"context"

	"github.com/LeonBerner/jidoka/internal/jobs"
	"github.com/LeonBerner/jidoka/internal/jobs/store/internal/sqlitedb"
)

// TrackerJob is a job from a tracker that is still going.
type TrackerJob struct {
	JobID     string
	SourceKey string
	// Started says the tracker was told that the job started, and moved its issue to In
	// Progress. Until then the issue is not in the state the tracker is read for.
	Started bool
}

// TrackerJobs lists a source's jobs that are working or waiting at a gate.
func (s *Store) TrackerJobs(ctx context.Context, source string) ([]TrackerJob, error) {
	var found []TrackerJob
	err := s.inTxReadOnly(ctx, func(tx transaction) error {
		params := sqlitedb.ListTrackerJobsParams{Request: EntryRequest, Source: source, Working: string(jobs.Working), Waiting: string(jobs.Waiting)}
		rows, err := tx.ListTrackerJobs(ctx, params)
		if err != nil {
			return err
		}
		sent, err := tx.ListSourceOutbox(ctx, sqlitedb.ListSourceOutboxParams{Source: source, Kind: DeliverTracker, Working: params.Working, Waiting: params.Waiting})
		if err != nil {
			return err
		}
		// A job's newest start decides: a rerun starts again, and its issue is back in a
		// state the tracker is not read for until that start is delivered. A row that was
		// dropped has an error and moved nothing.
		started := map[string]bool{}
		for _, row := range toDeliveries(sent) {
			var message TrackerMessage
			if err := row.Decode(&message); err != nil {
				return err
			}
			if message.Milestone == jobs.MilestoneStarted {
				started[row.JobID] = row.DeliveredAt != nil && row.LastError == ""
			}
		}
		found = make([]TrackerJob, 0, len(rows))
		for _, row := range rows {
			found = append(found, TrackerJob{JobID: row.ID, SourceKey: row.SourceKey.String, Started: started[row.ID]})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return found, nil
}
