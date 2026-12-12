package insights

import (
	"context"
	"slices"
	"time"

	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
)

// Figures is what one job cost and how much help it needed.
type Figures struct {
	JobID          string   `json:"job_id"`
	FeedbackRounds int      `json:"feedback_rounds"`
	HumanCommits   *int     `json:"human_commits,omitempty"`
	Tokens         int64    `json:"tokens"`
	Cost           *float64 `json:"cost,omitempty"`
	// Elapsed is how long the job's runs ran, added up. Time queued, and
	// time between runs, is not in it. A run still going counts up to now.
	Elapsed time.Duration `json:"elapsed"`
	Merged  bool          `json:"merged"`
}

// Ledger is the average per merged PR, for jobs not started by a schedule.
type Ledger struct {
	MergedPRs      int      `json:"merged_prs"`
	FeedbackRounds float64  `json:"feedback_rounds"`
	HumanCommits   float64  `json:"human_commits"`
	Tokens         float64  `json:"tokens"`
	Cost           *float64 `json:"cost,omitempty"`
}

// figures is the figures of each of jobs, apart from Elapsed.
func (in *Insights) figures(ctx context.Context, jobs []jobstore.Facts) ([]Figures, error) {
	ids := make([]string, 0, len(jobs))
	for _, job := range jobs {
		ids = append(ids, job.ID)
	}
	rounds, err := in.jobs.FeedbackRounds(ctx, ids)
	if err != nil {
		return nil, err
	}
	totals, err := in.runs.TotalsByJob(ctx, ids)
	if err != nil {
		return nil, err
	}
	result := make([]Figures, 0, len(jobs))
	for _, job := range jobs {
		result = append(result, Figures{
			JobID:          job.ID,
			FeedbackRounds: rounds[job.ID],
			HumanCommits:   job.HumanCommits,
			Tokens:         totals[job.ID].Tokens,
			Cost:           totals[job.ID].Cost,
			Merged:         job.MergedAt != nil,
		})
	}
	return result, nil
}

// JobFigures returns the figures for one job, or jobstore.ErrNotFound when
// there is no such job.
func (in *Insights) JobFigures(ctx context.Context, jobID string) (Figures, error) {
	found, err := in.jobs.FactsOf(ctx, []string{jobID}, "")
	if err != nil {
		return Figures{}, err
	}
	if len(found) == 0 {
		return Figures{}, jobstore.ErrNotFound
	}
	figures, err := in.figures(ctx, found)
	if err != nil {
		return Figures{}, err
	}
	ran, err := in.runs.RanByJob(ctx, []string{jobID}, in.now())
	if err != nil {
		return Figures{}, err
	}
	for _, run := range ran[jobID] {
		figures[0].Elapsed += run.Ran
	}
	return figures[0], nil
}

// Ledger averages the figures of PRs merged since a time. An empty repo means
// every repository, and a zero time means all history.
func (in *Insights) Ledger(ctx context.Context, repo string, since time.Time) (Ledger, error) {
	merged, err := in.jobs.MergedSince(ctx, since, repo)
	if err != nil {
		return Ledger{}, err
	}
	merged = slices.DeleteFunc(merged, func(job jobstore.Facts) bool { return job.Automation })
	found, err := in.figures(ctx, merged)
	if err != nil {
		return Ledger{}, err
	}
	ledger := Ledger{MergedPRs: len(found)}
	if ledger.MergedPRs == 0 {
		return ledger, nil
	}
	count := float64(ledger.MergedPRs)
	var cost float64
	costed := false
	for _, figures := range found {
		ledger.FeedbackRounds += float64(figures.FeedbackRounds) / count
		ledger.Tokens += float64(figures.Tokens) / count
		if figures.HumanCommits != nil {
			ledger.HumanCommits += float64(*figures.HumanCommits) / count
		}
		if figures.Cost != nil {
			cost += *figures.Cost / count
			costed = true
		}
	}
	if costed {
		ledger.Cost = &cost
	}
	return ledger, nil
}
