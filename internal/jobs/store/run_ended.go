package jobstore

import (
	"context"
	"encoding/json"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/database"
	"github.com/LeonBerner/jidoka/internal/jobs/record"
	"github.com/LeonBerner/jidoka/internal/jobs/store/internal/sqlitedb"
	"github.com/LeonBerner/jidoka/internal/runs"
)

func (s *Store) EndedRuns(ctx context.Context, since time.Time) ([]record.EndedRun, error) {
	rows, err := s.pool.ListEndedRuns(ctx, stamp(since))
	if err != nil {
		return nil, err
	}
	stages, err := s.pool.ListEndedAgentStages(ctx, sqlitedb.ListEndedAgentStagesParams{Since: stamp(since), Skipped: runnerv1.StageSkipped})
	if err != nil {
		return nil, err
	}
	byRun := map[string][]record.AgentStage{}
	contextTokens := map[string]int64{}
	for _, row := range stages {
		stage := record.AgentStage{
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
		contextTokens[row.Run] += ContextTokens(stage.Agents)
	}
	ended := make([]record.EndedRun, 0, len(rows))
	for _, row := range rows {
		endedAt := database.ParseTime(row.EndedAt)
		if endedAt == nil {
			continue
		}
		run := record.EndedRun{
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

func (s *Store) TotalsByJob(ctx context.Context, jobIDs []string) (map[string]record.Totals, error) {
	wanted := names(jobIDs)
	rows, err := s.pool.ListJobTotals(ctx, wanted)
	if err != nil {
		return nil, err
	}
	totals := make(map[string]record.Totals, len(rows))
	for _, row := range rows {
		total := record.Totals{Tokens: row.Tokens}
		if row.Costed > 0 {
			total.Cost = &row.Cost
		}
		totals[row.JobID] = total
	}
	return totals, nil
}

func (s *Store) ChangesByJob(ctx context.Context, jobIDs []string) (map[string]record.JobChange, error) {
	wanted := names(jobIDs)
	rows, err := s.pool.ListJobChanges(ctx, wanted)
	if err != nil {
		return nil, err
	}
	changes := make(map[string]record.JobChange, len(rows))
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

func (s *Store) RanByJob(ctx context.Context, jobIDs []string, now time.Time) (map[string][]record.StartedRun, error) {
	wanted := names(jobIDs)
	rows, err := s.pool.ListStartedRuns(ctx, wanted)
	if err != nil {
		return nil, err
	}
	ran := map[string][]record.StartedRun{}
	for _, row := range rows {
		started := database.ParseTime(row.StartedAt)
		if started == nil {
			continue
		}
		end := now
		if ended := database.ParseTime(row.EndedAt); ended != nil {
			end = *ended
		}
		run := record.StartedRun{ID: row.ID, Ran: max(end.Sub(*started), 0), Tokens: row.Tokens.Int64}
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

func (s *Store) SpendSince(ctx context.Context, since time.Time) (map[string]runs.Spend, error) {
	rows, err := s.pool.ListSpendSince(ctx, stamp(since))
	if err != nil {
		return nil, err
	}
	spent := make(map[string]runs.Spend, len(rows))
	for _, row := range rows {
		spent[row.JobID] = runs.Spend{Tokens: row.Tokens, USD: row.Cost}
	}
	return spent, nil
}

func ContextTokens(agents []runnerv1.Agent) int64 {
	var total int64
	for _, agent := range agents {
		total += agent.ContextTokens
	}
	return total
}
