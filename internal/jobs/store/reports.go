package jobstore

import (
	"context"
	"strings"

	"github.com/LeonBerner/jidoka/internal/database"
	"github.com/LeonBerner/jidoka/internal/jobs"
)

// TrackerJob is a ticket from a tracker that is still going, or that has
// news the tracker has not been told.
type TrackerJob struct {
	TicketID string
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

// TrackerJobs lists a source's tickets that are working or waiting at a gate,
// or whose pull request, its merge or close, or a failure has not been reported
// to the source yet.
func (s *Store) TrackerJobs(ctx context.Context, source string) ([]TrackerJob, error) {
	unreported := `NOT EXISTS (SELECT 1 FROM tracker_reports r WHERE r.ticket_id=t.id AND r.kind=?)`
	var found []TrackerJob
	err := s.inTxReadOnly(ctx, func(tx transaction) error {
		rows, err := tx.QueryContext(ctx, `SELECT t.id,t.repo,t.state,COALESCE(t.pr_number,0),COALESCE(t.pr_state,''),COALESCE(t.gate_message,''),e.source_key
  FROM tickets t JOIN ticket_entries e ON e.ticket_id=t.id AND e.kind=? AND e.source_key IS NOT NULL
  WHERE t.source=? AND (t.state IN (?,?)
    OR (COALESCE(t.pr_number,0)>0 AND `+unreported+`)
    OR (t.state=? AND `+unreported+`)
    OR (t.pr_state=? AND `+unreported+`)
    OR (t.pr_state=? AND `+unreported+`)
    OR (t.state=? AND COALESCE(t.pr_number,0)=0 AND `+unreported+`))
  ORDER BY t.created_at`, EntryRequest, source, jobs.Working, jobs.Waiting, jobs.MilestonePR, jobs.Failed, jobs.MilestoneFailed, jobs.PRMerged, jobs.MilestoneMerged, jobs.PRClosed, jobs.MilestoneClosed, jobs.Done, jobs.MilestoneFinished)
		if err != nil {
			return err
		}
		found = []TrackerJob{}
		for rows.Next() {
			var job TrackerJob
			if err := rows.Scan(&job.TicketID, &job.Repo, &job.State, &job.PRNumber, &job.PRState, &job.GateMessage, &job.SourceKey); err != nil {
				rows.Close()
				return err
			}
			job.Reported = map[jobs.Milestone]bool{}
			found = append(found, job)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return err
		}
		rows.Close()
		if len(found) == 0 {
			return nil
		}
		placeholders := strings.TrimSuffix(strings.Repeat("?,", len(found)), ",")
		args := make([]any, len(found))
		indexByID := make(map[string]int, len(found))
		for i, job := range found {
			args[i] = job.TicketID
			indexByID[job.TicketID] = i
		}
		repRows, err := tx.QueryContext(ctx, `SELECT ticket_id,kind FROM tracker_reports WHERE ticket_id IN (`+placeholders+`)`, args...)
		if err != nil {
			return err
		}
		defer repRows.Close()
		for repRows.Next() {
			var ticketID string
			var kind jobs.Milestone
			if err := repRows.Scan(&ticketID, &kind); err != nil {
				return err
			}
			if idx, ok := indexByID[ticketID]; ok && kind != "" {
				found[idx].Reported[kind] = true
			}
		}
		return repRows.Err()
	})
	if err != nil {
		return nil, err
	}
	return found, nil
}

// MarkReported records that the tracker was told kind about a ticket.
func (s *Store) MarkReported(ctx context.Context, ticketID string, kind jobs.Milestone) error {
	_, err := s.q().ExecContext(ctx, `INSERT INTO tracker_reports(ticket_id,kind,reported_at) VALUES(?,?,?) ON CONFLICT(ticket_id,kind) DO NOTHING`, ticketID, kind, database.Stamp(s.now()))
	return err
}
