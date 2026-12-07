package insights

import (
	"context"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/jobs"
)

// EvalJob is what one job did, as an eval compares it.
type EvalJob struct {
	JobID string `json:"job_id"`
	// State is where the job is now. It is empty when the job was deleted.
	State  jobs.State `json:"state,omitempty"`
	Tokens int64      `json:"tokens"`
	// Cost is nil when no run reported one.
	Cost *float64 `json:"cost,omitempty"`
	// Change is what its branch held beyond the commit it started from, as its
	// newest run that measured it found. It is nil when no run measured one.
	Change *runnerv1.Change `json:"change,omitempty"`
}

// EvalRow is a past job beside the eval job that replayed it.
type EvalRow struct {
	Original EvalJob `json:"original"`
	Eval     EvalJob `json:"eval"`
}

// EvalReport compares each job an eval replayed with its replay, oldest
// replay first. Hash names the eval: its candidate factory's snapshot.
type EvalReport struct {
	Hash string    `json:"hash"`
	Rows []EvalRow `json:"rows"`
}

// Eval reports on the eval whose candidate snapshot is hash. An eval with no
// jobs has no rows.
func (in *Insights) Eval(ctx context.Context, hash string) (EvalReport, error) {
	replays, err := in.jobs.EvalJobs(ctx, hash)
	if err != nil {
		return EvalReport{}, err
	}
	ids := make([]string, 0, 2*len(replays))
	for _, replay := range replays {
		ids = append(ids, replay.ReplayOf, replay.ID)
	}
	facts, err := in.jobs.FactsOf(ctx, ids, "")
	if err != nil {
		return EvalReport{}, err
	}
	states := make(map[string]jobs.State, len(facts))
	for _, fact := range facts {
		states[fact.ID] = fact.State
	}
	totals, err := in.runs.TotalsByJob(ctx, ids)
	if err != nil {
		return EvalReport{}, err
	}
	changes, err := in.runs.ChangesByJob(ctx, ids)
	if err != nil {
		return EvalReport{}, err
	}
	side := func(id string) EvalJob {
		job := EvalJob{JobID: id, State: states[id], Tokens: totals[id].Tokens, Cost: totals[id].Cost}
		if change, ok := changes[id]; ok {
			job.Change = &change.Latest
		}
		return job
	}
	report := EvalReport{Hash: hash, Rows: make([]EvalRow, 0, len(replays))}
	for _, replay := range replays {
		report.Rows = append(report.Rows, EvalRow{Original: side(replay.ReplayOf), Eval: side(replay.ID)})
	}
	return report, nil
}
