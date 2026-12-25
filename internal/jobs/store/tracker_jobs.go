package jobstore

import (
	"context"

	"github.com/LeonBerner/jidoka/internal/jobs"
	"github.com/LeonBerner/jidoka/internal/jobs/record"
	"github.com/LeonBerner/jidoka/internal/jobs/store/internal/sqlitedb"
)

func (s *Store) TrackerJobs(ctx context.Context, source string) ([]record.TrackerJob, error) {
	var found []record.TrackerJob
	err := s.inTxReadOnly(ctx, func(tx transaction) error {
		params := sqlitedb.ListTrackerJobsParams{Request: record.EntryRequest, Source: source, Working: string(jobs.Working), Waiting: string(jobs.Waiting)}
		rows, err := tx.ListTrackerJobs(ctx, params)
		if err != nil {
			return err
		}
		sent, err := tx.ListSourceOutbox(ctx, sqlitedb.ListSourceOutboxParams{Source: source, Kind: record.DeliverTracker, Working: params.Working, Waiting: params.Waiting})
		if err != nil {
			return err
		}
		// A job's newest start decides. A rerun starts again, and its issue is back in a
		// state the tracker is not read for until that start is delivered. A row that was
		// dropped has an error and moved nothing.
		started := map[string]bool{}
		for _, row := range toDeliveries(sent) {
			var message record.TrackerMessage
			if err := row.Decode(&message); err != nil {
				return err
			}
			if message.Milestone == jobs.MilestoneStarted {
				started[row.JobID] = row.DeliveredAt != nil && row.LastError == ""
			}
		}
		found = make([]record.TrackerJob, 0, len(rows))
		for _, row := range rows {
			found = append(found, record.TrackerJob{JobID: row.ID, SourceKey: row.SourceKey.String, Started: started[row.ID]})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return found, nil
}
