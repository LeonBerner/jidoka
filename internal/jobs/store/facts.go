package jobstore

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	eventsv1 "github.com/LeonBerner/jidoka/api/events/v1"
	"github.com/LeonBerner/jidoka/internal/database"
	"github.com/LeonBerner/jidoka/internal/jobs"
	"github.com/LeonBerner/jidoka/internal/jobs/store/internal/sqlitedb"
)

// A read that takes repos leaves out every job of another repository.

// Facts leaves out the job's text.
type Facts struct {
	ID             string
	Origin         string
	Repo           string
	Pipeline       string
	State          jobs.State
	Automation     bool
	CreatedAt      time.Time
	UpdatedAt      time.Time
	PROpenedAt     *time.Time
	FirstReviewAt  *time.Time
	MergedAt       *time.Time
	MergedBy       jobs.MergedBy
	PRState        jobs.PRState
	HumanReviews   int
	HumanCommits   *int
	StewardRetries int
	MergeGate      jobs.MergeGate
	Agreement      jobs.Agreement
}

// Every statement that reads Facts returns the same columns.
type factsRow = sqlitedb.ListJobsMovedSinceRow

func newFacts(row factsRow) Facts {
	facts := Facts{
		ID:             row.ID,
		Origin:         row.Origin,
		Repo:           row.Repo,
		Pipeline:       row.Agent,
		State:          jobs.State(row.State),
		Automation:     strings.HasPrefix(row.Source, sourceSchedulePrefix),
		PROpenedAt:     database.ParseTime(row.PrOpenedAt),
		FirstReviewAt:  database.ParseTime(row.FirstReviewAt),
		MergedAt:       database.ParseTime(row.MergedAt),
		MergedBy:       jobs.MergedBy(row.MergedBy),
		PRState:        jobs.PRState(row.PrState.String),
		HumanReviews:   int(row.HumanReviews.Int64),
		StewardRetries: int(row.StewardRetries),
		MergeGate:      jobs.MergeGate{Decision: row.MergeGateDecision, Risk: row.MergeGateRisk, Reason: row.MergeGateReason},
		Agreement:      jobs.Agreement{Agreed: int(row.GateAgreed), TooLoose: int(row.GateTooLoose), TooStrict: int(row.GateTooStrict)},
	}
	if created := database.ParseTime(some(row.CreatedAt)); created != nil {
		facts.CreatedAt = *created
	}
	if updated := database.ParseTime(some(row.UpdatedAt)); updated != nil {
		facts.UpdatedAt = *updated
	}
	if row.HumanCommits.Valid {
		count := int(row.HumanCommits.Int64)
		facts.HumanCommits = &count
	}
	return facts
}

func (s *Store) Repos(ctx context.Context) ([]string, error) {
	return s.pool.ListRepos(ctx)
}

func (s *Store) MovedSince(ctx context.Context, since time.Time, repos jobs.Repos) ([]Facts, error) {
	rows, err := s.pool.ListJobsMovedSince(ctx, sqlitedb.ListJobsMovedSinceParams{Since: database.Stamp(since), EveryRepo: flag(repos.Every()), Repos: names(repos.Names())})
	if err != nil {
		return nil, err
	}
	found := make([]Facts, 0, len(rows))
	for _, row := range rows {
		found = append(found, newFacts(row))
	}
	return found, nil
}

func (s *Store) MergedSince(ctx context.Context, since time.Time, repos jobs.Repos) ([]Facts, error) {
	rows, err := s.pool.ListMergedJobs(ctx, sqlitedb.ListMergedJobsParams{Since: database.Stamp(since), EveryRepo: flag(repos.Every()), Repos: names(repos.Names())})
	if err != nil {
		return nil, err
	}
	found := make([]Facts, 0, len(rows))
	for _, row := range rows {
		found = append(found, newFacts(factsRow(row)))
	}
	return found, nil
}

func (s *Store) FactsOf(ctx context.Context, ids []string, repos jobs.Repos) ([]Facts, error) {
	rows, err := s.pool.ListJobFactsByID(ctx, sqlitedb.ListJobFactsByIDParams{Ids: names(ids), EveryRepo: flag(repos.Every()), Repos: names(repos.Names())})
	if err != nil {
		return nil, err
	}
	found := make([]Facts, 0, len(rows))
	for _, row := range rows {
		found = append(found, newFacts(factsRow(row)))
	}
	return found, nil
}

type HumanTouch struct {
	JobID string
	Kind  jobs.Touch
	At    time.Time
}

func (s *Store) TouchesOf(ctx context.Context, ids []string) ([]HumanTouch, error) {
	rows, err := s.pool.ListTouches(ctx, names(ids))
	if err != nil {
		return nil, err
	}
	found := make([]HumanTouch, 0, len(rows))
	for _, row := range rows {
		at := database.ParseTime(some(row.At))
		if at == nil {
			continue
		}
		found = append(found, HumanTouch{JobID: row.JobID, Kind: jobs.Touch(row.Kind), At: *at})
	}
	return found, nil
}

func (s *Store) FeedbackRounds(ctx context.Context, ids []string) (map[string]int, error) {
	rows, err := s.pool.ListFeedbackRounds(ctx, names(ids))
	if err != nil {
		return nil, err
	}
	rounds := make(map[string]int, len(rows))
	for _, row := range rows {
		rounds[row.JobID] = int(row.Rounds)
	}
	return rounds, nil
}

// A job's FirstTurn lasts from its creation until it first leaves working and
// waiting.
type FirstTurn struct {
	Runs      []string
	MergeGate jobs.MergeGate
}

func (s *Store) FirstTurns(ctx context.Context, ids []string) (map[string]FirstTurn, error) {
	rows, err := s.pool.ListJobMoves(ctx, names(ids))
	if err != nil {
		return nil, err
	}
	turns := map[string]FirstTurn{}
	over := map[string]bool{}
	for _, row := range rows {
		if over[row.JobID] {
			continue
		}
		var body struct {
			eventsv1.Move
			Run       string              `json:"run"`
			MergeGate *eventsv1.MergeGate `json:"merge_gate"`
		}
		if err := json.Unmarshal([]byte(row.Body), &body); err != nil {
			return nil, fmt.Errorf("an event of job %s: %w", row.JobID, err)
		}
		turn := turns[row.JobID]
		switch eventsv1.Type(row.Type) {
		case eventsv1.RunStarted:
			turn.Runs = append(turn.Runs, body.Run)
		case eventsv1.RunEnded:
			turn.MergeGate = jobs.MergeGate{}
			if gate := body.MergeGate; gate != nil {
				turn.MergeGate = jobs.MergeGate{Decision: gate.Decision, Risk: gate.Risk, Reason: gate.Reason}
			}
		}
		turns[row.JobID] = turn
		over[row.JobID] = !jobs.State(body.To).InTurn()
	}
	return turns, nil
}
