package runstore

import (
	"context"
	"encoding/json"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/database"
	"github.com/LeonBerner/jidoka/internal/runs"
	"github.com/LeonBerner/jidoka/internal/runs/store/internal/sqlitedb"
)

// The reads in this file serve the insights module, which counts what runs
// used and how they ended across every job. Each answers about the run tables
// alone and leaves the jobs to the module that owns them.

// EndedRun is a run that ended, with what it used and the stages in it that
// ran an agent.
type EndedRun struct {
	ID      string
	JobID   string
	Status  runs.State
	EndedAt time.Time
	// QueuedAt and StartedAt are nil when the run never got that far.
	QueuedAt, StartedAt *time.Time
	// Tokens and Cost are what the run reported, or the sums of its stages'
	// when it reported none. Cost is nil when nothing reported one.
	Tokens int64
	Cost   *float64
	// CostUnknown says a stage ran on a harness that reports no cost.
	CostUnknown bool
	// ContextTokens is the estimate of what Jidoka put into the context of
	// the run's agents, added up. It is zero when no agent measured one.
	ContextTokens int64
	// AgentStages are the stages that ran an agent and were not skipped, in order.
	AgentStages []AgentStage
}

// AgentStage is a stage of an ended run that ran an agent.
type AgentStage struct {
	Name           string
	State          runs.State
	Tokens         *int64
	Cost           *float64
	CostUnknown    bool
	DurationMillis int64
	// Agents are the agents the stage ran. It is empty when the stored list
	// cannot be read, so a stage with an unreadable list names no agent.
	Agents []runnerv1.Agent
}

// Ended returns the runs that ended at or after since, oldest first. A run
// that has not ended is not in it.
func (s *Store) Ended(ctx context.Context, since time.Time) ([]EndedRun, error) {
	rows, err := s.pool.ListEndedRuns(ctx, stamp(since))
	if err != nil {
		return nil, err
	}
	stages, err := s.pool.ListEndedAgentStages(ctx, sqlitedb.ListEndedAgentStagesParams{Since: stamp(since), Skipped: runnerv1.StageSkipped})
	if err != nil {
		return nil, err
	}
	byRun := map[string][]AgentStage{}
	contextTokens := map[string]int64{}
	for _, row := range stages {
		stage := AgentStage{
			Name:           row.Name,
			State:          runs.State(row.State),
			CostUnknown:    row.CostUnknown != 0,
			DurationMillis: row.DurationMillis,
		}
		if err := json.Unmarshal([]byte(row.Agents), &stage.Agents); err != nil {
			stage.Agents = nil
		}
		if row.Tokens.Valid {
			stage.Tokens = &row.Tokens.Int64
		}
		if row.Cost.Valid {
			stage.Cost = &row.Cost.Float64
		}
		byRun[row.Run] = append(byRun[row.Run], stage)
		contextTokens[row.Run] += runnerv1.ContextTokens(stage.Agents)
	}
	ended := make([]EndedRun, 0, len(rows))
	for _, row := range rows {
		endedAt := database.ParseTime(row.EndedAt)
		if endedAt == nil {
			continue
		}
		run := EndedRun{
			ID:            row.ID,
			JobID:         row.JobID,
			Status:        runs.State(row.Status),
			EndedAt:       *endedAt,
			QueuedAt:      database.ParseTime(row.QueuedAt),
			StartedAt:     database.ParseTime(row.StartedAt),
			Tokens:        row.Tokens,
			CostUnknown:   row.CostUnknown,
			ContextTokens: contextTokens[row.ID],
			AgentStages:   byRun[row.ID],
		}
		if row.Cost.Valid {
			run.Cost = &row.Cost.Float64
		}
		ended = append(ended, run)
	}
	return ended, nil
}

// Totals is what the runs of one job used, added up.
type Totals struct {
	Tokens int64
	// Cost is nil when no run reported one.
	Cost *float64
}

// TotalsByJob adds up the tokens and cost of every run of each of jobIDs, as
// the runs reported them. A job with no run is left out.
func (s *Store) TotalsByJob(ctx context.Context, jobIDs []string) (map[string]Totals, error) {
	wanted, err := names(jobIDs)
	if err != nil {
		return nil, err
	}
	rows, err := s.pool.ListJobTotals(ctx, wanted)
	if err != nil {
		return nil, err
	}
	totals := make(map[string]Totals, len(rows))
	for _, row := range rows {
		total := Totals{Tokens: row.Tokens}
		if row.Costed > 0 {
			total.Cost = &row.Cost
		}
		totals[row.JobID] = total
	}
	return totals, nil
}

// JobChange is what the runs of one job measured of its branch.
type JobChange struct {
	// FirstBaseSHA is the base the job's oldest measured run found: the merge
	// base of its branch and the base branch, or the job's own base commit,
	// which is where the job's work began.
	FirstBaseSHA string
	// Latest is what its newest measured run found the branch held.
	Latest runnerv1.Change
}

// ChangesByJob returns what the runs of each of jobIDs measured. A job none of
// whose runs measured a change is left out.
func (s *Store) ChangesByJob(ctx context.Context, jobIDs []string) (map[string]JobChange, error) {
	wanted, err := names(jobIDs)
	if err != nil {
		return nil, err
	}
	rows, err := s.pool.ListJobChanges(ctx, wanted)
	if err != nil {
		return nil, err
	}
	changes := make(map[string]JobChange, len(rows))
	for _, row := range rows {
		change, seen := changes[row.JobID]
		if !seen {
			change.FirstBaseSHA = row.BaseSha
		}
		change.Latest = runnerv1.Change{BaseSHA: row.BaseSha, Files: int(row.FilesChanged), Additions: int(row.Additions), Deletions: int(row.Deletions)}
		changes[row.JobID] = change
	}
	return changes, nil
}

// StartedRun is a run of a job that started: how long it ran, and what it
// reported it used.
type StartedRun struct {
	ID string
	// Ran is how long it ran: from its start to its end, or to now while it
	// runs. Time spent queued is not in it.
	Ran    time.Duration
	Tokens int64
	// Cost is nil when the run reported none.
	Cost *float64
	// Holdout is the held-out tests the run ran, which only an eval job's
	// merge gate run keeps, or nil. A stored one that cannot be read is nil.
	Holdout *runnerv1.Holdout
}

// RanByJob lists the started runs of each of jobIDs, each job's oldest first. A
// job with no started run is left out.
func (s *Store) RanByJob(ctx context.Context, jobIDs []string, now time.Time) (map[string][]StartedRun, error) {
	wanted, err := names(jobIDs)
	if err != nil {
		return nil, err
	}
	rows, err := s.pool.ListStartedRuns(ctx, wanted)
	if err != nil {
		return nil, err
	}
	ran := map[string][]StartedRun{}
	for _, row := range rows {
		started := database.ParseTime(row.StartedAt)
		if started == nil {
			continue
		}
		end := now
		if ended := database.ParseTime(row.EndedAt); ended != nil {
			end = *ended
		}
		run := StartedRun{ID: row.ID, Ran: max(end.Sub(*started), 0), Tokens: row.Tokens.Int64}
		if row.Cost.Valid {
			run.Cost = &row.Cost.Float64
		}
		if row.Holdout.Valid {
			var holdout runnerv1.Holdout
			if json.Unmarshal([]byte(row.Holdout.String), &holdout) == nil {
				run.Holdout = &holdout
			}
		}
		ran[row.JobID] = append(ran[row.JobID], run)
	}
	return ran, nil
}
