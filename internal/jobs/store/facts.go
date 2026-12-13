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

// The reads in this file serve the insights module, which counts what jobs
// went through across every repository. Each answers about the tables of this
// store alone and leaves the runs to the store that owns them. A read that
// takes a time returns what happened at or after it, so a dashboard request
// reads the days it shows. Repos and a ledger with no start read all of
// history, as they always did.

// Facts is what the insights module counts about a job: where it came from,
// how far it got and how much help it needed. It leaves out the job's text.
type Facts struct {
	ID string
	// Origin is where the job came from, such as web or linear.
	Origin string
	Repo   string
	// Pipeline is the name of the job's pipeline.
	Pipeline string
	State    jobs.State
	// Automation says a schedule started the job.
	Automation bool
	CreatedAt  time.Time
	UpdatedAt  time.Time
	// PROpenedAt, FirstReviewAt and MergedAt are nil until they happen.
	PROpenedAt    *time.Time
	FirstReviewAt *time.Time
	MergedAt      *time.Time
	// MergedBy says who merged the pull request. It is empty for a merge Jidoka
	// did not see made by itself or from its web app, such as one on the forge.
	MergedBy jobs.MergedBy
	PRState  jobs.PRState
	// HumanReviews counts the reviews people left on the pull request.
	HumanReviews int
	// HumanCommits counts the commits people added to the job's branch. It is
	// nil when nobody counted.
	HumanCommits   *int
	StewardRetries int
	MergeGate      jobs.MergeGate
}

// factsRow is a row of any statement that reads Facts, which all return the
// same columns.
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

// Repos lists every repository a job was made for, sorted.
func (s *Store) Repos(ctx context.Context) ([]string, error) {
	return s.pool.ListRepos(ctx)
}

// MovedSince returns the facts of the jobs that were created, changed, opened a
// pull request or merged at or after since, in the order they were made. An
// empty repo means every repository.
func (s *Store) MovedSince(ctx context.Context, since time.Time, repo string) ([]Facts, error) {
	rows, err := s.pool.ListJobsMovedSince(ctx, sqlitedb.ListJobsMovedSinceParams{Since: database.Stamp(since), Repo: repo})
	if err != nil {
		return nil, err
	}
	found := make([]Facts, 0, len(rows))
	for _, row := range rows {
		found = append(found, newFacts(row))
	}
	return found, nil
}

// MergedSince returns the facts of the jobs whose pull request merged at or
// after since, in the order they were made. An empty repo means every
// repository, and a zero since means all of history.
func (s *Store) MergedSince(ctx context.Context, since time.Time, repo string) ([]Facts, error) {
	rows, err := s.pool.ListMergedJobs(ctx, sqlitedb.ListMergedJobsParams{Since: database.Stamp(since), Repo: repo})
	if err != nil {
		return nil, err
	}
	found := make([]Facts, 0, len(rows))
	for _, row := range rows {
		found = append(found, newFacts(factsRow(row)))
	}
	return found, nil
}

// FactsOf returns the facts of each of ids that exists, in the order the jobs
// were made. An empty repo means every repository.
func (s *Store) FactsOf(ctx context.Context, ids []string, repo string) ([]Facts, error) {
	rows, err := s.pool.ListJobFactsByID(ctx, sqlitedb.ListJobFactsByIDParams{Ids: names(ids), Repo: repo})
	if err != nil {
		return nil, err
	}
	found := make([]Facts, 0, len(rows))
	for _, row := range rows {
		found = append(found, newFacts(factsRow(row)))
	}
	return found, nil
}

// HumanTouch is one time a person stepped in on a job.
type HumanTouch struct {
	JobID string
	Kind  jobs.Touch
	At    time.Time
}

// TouchesOf returns the times people stepped in on each of ids.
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

// FeedbackRounds counts, for each of ids, the runs that took in a comment or a
// review. A job with none is left out.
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

// FirstTurn is what a job's log says of its first turn: from its creation until
// it first leaves working and waiting, as when it is done, has a pull request
// ready, fails or is cancelled. A later turn, such as PR Steward fixing a check
// or a person replying, is not in it.
type FirstTurn struct {
	// Runs are the runs that started in it, oldest first.
	Runs []string
	// MergeGate is the merge gate's judgment as the turn's last run ended. It
	// is empty when none judged the job in its first turn.
	MergeGate jobs.MergeGate
}

// FirstTurns reads the first turn of each of ids from its log. A job with no
// log is left out.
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
