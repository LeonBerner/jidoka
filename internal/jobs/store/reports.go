package jobstore

import (
	"context"

	"github.com/LeonBerner/jidoka/internal/database"
	"github.com/LeonBerner/jidoka/internal/jobs"
	"github.com/LeonBerner/jidoka/internal/jobs/store/internal/sqlitedb"
)

// TrackerJob is a job from a tracker that is still going, or that has
// news the tracker has not been told.
type TrackerJob struct {
	JobID    string
	Repo     string
	State    jobs.State
	PRNumber int
	// PRState is open, merged or closed, or empty with no pull request.
	PRState jobs.PRState
	// GateMessage is the static prompt configured on the active gate step.
	// Gate details are never exposed to external trackers.
	GateMessage string
	SourceKey   string
	// Reported holds what the tracker has been told already.
	Reported map[jobs.Milestone]bool
}

// TrackerJobs lists a source's jobs that are working or waiting at a gate,
// or whose pull request, its merge or close, or a failure has not been reported
// to the source yet.
func (s *Store) TrackerJobs(ctx context.Context, source string) ([]TrackerJob, error) {
	var found []TrackerJob
	err := s.inTxReadOnly(ctx, func(tx transaction) error {
		rows, err := tx.ListTrackerJobs(ctx, sqlitedb.ListTrackerJobsParams{
			Request:          EntryRequest,
			Source:           source,
			Working:          string(jobs.Working),
			Waiting:          string(jobs.Waiting),
			PrReported:       string(jobs.MilestonePR),
			Failed:           string(jobs.Failed),
			FailedReported:   string(jobs.MilestoneFailed),
			PrMerged:         string(jobs.PRMerged),
			MergedReported:   string(jobs.MilestoneMerged),
			PrClosed:         string(jobs.PRClosed),
			ClosedReported:   string(jobs.MilestoneClosed),
			Done:             string(jobs.Done),
			FinishedReported: string(jobs.MilestoneFinished),
		})
		if err != nil {
			return err
		}
		found = make([]TrackerJob, 0, len(rows))
		ids := make([]string, 0, len(rows))
		indexByID := make(map[string]int, len(rows))
		for i, row := range rows {
			found = append(found, TrackerJob{
				JobID:       row.ID,
				Repo:        row.Repo,
				State:       jobs.State(row.State),
				PRNumber:    int(row.PrNumber),
				PRState:     jobs.PRState(row.PrState),
				GateMessage: row.GateMessage,
				SourceKey:   row.SourceKey.String,
				Reported:    map[jobs.Milestone]bool{},
			})
			ids = append(ids, row.ID)
			indexByID[row.ID] = i
		}
		if len(found) == 0 {
			return nil
		}
		reports, err := tx.ListTrackerReports(ctx, names(ids))
		if err != nil {
			return err
		}
		for _, report := range reports {
			if idx, ok := indexByID[report.JobID]; ok && report.Kind != "" {
				found[idx].Reported[jobs.Milestone(report.Kind)] = true
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return found, nil
}

// MarkReported records that the tracker was told kind about a job.
func (s *Store) MarkReported(ctx context.Context, jobID string, kind jobs.Milestone) error {
	return s.pool.InsertReport(ctx, sqlitedb.InsertReportParams{JobID: jobID, Kind: string(kind), ReportedAt: database.Stamp(s.now())})
}
