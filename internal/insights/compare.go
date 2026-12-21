package insights

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/LeonBerner/jidoka/internal/jobs"
)

var ErrNoEval = errors.New("there is no eval")

type EvalTrial struct {
	Trial           int `json:"trial"`
	Jobs            int `json:"jobs"`
	Ended           int `json:"ended"`
	Succeeded       int `json:"succeeded"`
	MergeGateAllows int `json:"merge_gate_allows"`
	HoldoutPassed   int `json:"holdout_passed"`
	HoldoutCounted  int `json:"holdout_counted"`
}

type EvalSummary struct {
	Hash   string      `json:"hash"`
	Trials []EvalTrial `json:"trials"`
	// SpendPerJob is a mean over the eval jobs that reported a cost.
	// CostPerAllowedJob divides the total cost by the jobs that the merge gate
	// would allow.
	SpendPerJob       *float64       `json:"spend_per_job,omitempty"`
	CostPerAllowedJob *float64       `json:"cost_per_allowed_job,omitempty"`
	MedianRunTime     *time.Duration `json:"median_run_time,omitempty"`
	HoldoutJobs       []string       `json:"holdout_jobs,omitempty"`
}

type Judged string

const (
	JudgedByMergeGate Judged = "merge_gate"
	JudgedByHoldout   Judged = "holdout"
)

type EvalVerdict struct {
	A      string `json:"a"`
	B      string `json:"b"`
	By     Judged `json:"by"`
	Better string `json:"better,omitempty"`
}

type EvalsCompared struct {
	JobIDs   []string      `json:"job_ids"`
	Evals    []EvalSummary `json:"evals"`
	Verdicts []EvalVerdict `json:"verdicts"`
}

func (in *Insights) CompareEvals(ctx context.Context, hashes []string, readable jobs.Repos) (EvalsCompared, error) {
	reports, err := in.evals(ctx, hashes, readable)
	if err != nil {
		return EvalsCompared{}, err
	}
	for _, report := range reports {
		if len(report.Rows) == 0 {
			return EvalsCompared{}, fmt.Errorf("%w %q", ErrNoEval, report.Hash)
		}
	}
	var compared EvalsCompared
	for _, row := range reports[0].Rows {
		id := row.Original.JobID
		if !slices.Contains(compared.JobIDs, id) && replayedByAll(reports, id) {
			compared.JobIDs = append(compared.JobIDs, id)
		}
	}
	for _, report := range reports {
		compared.Evals = append(compared.Evals, summarize(report, compared.JobIDs))
	}
	for i, a := range compared.Evals {
		for _, b := range compared.Evals[i+1:] {
			compared.Verdicts = append(compared.Verdicts, judge(a, b))
		}
	}
	return compared, nil
}

func replayedByAll(reports []EvalReport, id string) bool {
	for _, report := range reports {
		if !slices.ContainsFunc(report.Rows, func(row EvalRow) bool { return row.Original.JobID == id }) {
			return false
		}
	}
	return true
}

func summarize(report EvalReport, ids []string) EvalSummary {
	summary := EvalSummary{Hash: report.Hash}
	byTrial := map[int][]EvalJob{}
	rowsOf := map[int][]EvalRow{}
	jobs := map[int]int{}
	var rows []EvalRow
	var ended []EvalJob
	for _, row := range report.Rows {
		if !slices.Contains(ids, row.Original.JobID) {
			continue
		}
		rows = append(rows, row)
		rowsOf[row.Trial] = append(rowsOf[row.Trial], row)
		jobs[row.Trial]++
		if !row.Eval.State.InTurn() {
			byTrial[row.Trial] = append(byTrial[row.Trial], row.Eval)
			ended = append(ended, row.Eval)
		}
	}
	heldOut := heldOutJobs(rows)
	summary.HoldoutJobs = slices.Sorted(maps.Keys(heldOut))
	for _, trial := range slices.Sorted(maps.Keys(jobs)) {
		totals := evalTotals(byTrial[trial])
		passed, counted := countHoldout(rowsOf[trial], heldOut)
		summary.Trials = append(summary.Trials, EvalTrial{
			Trial: trial, Jobs: jobs[trial], Ended: totals.Jobs, Succeeded: totals.Succeeded, MergeGateAllows: totals.MergeGateAllows,
			HoldoutPassed: passed, HoldoutCounted: counted,
		})
	}
	totals := evalTotals(ended)
	summary.SpendPerJob, summary.MedianRunTime = totals.SpendPerJob, totals.MedianRunTime
	var spent float64
	costed := false
	for _, job := range ended {
		if job.Cost != nil {
			spent += *job.Cost
			costed = true
		}
	}
	if costed && totals.MergeGateAllows > 0 {
		perAllowed := spent / float64(totals.MergeGateAllows)
		summary.CostPerAllowedJob = &perAllowed
	}
	return summary
}

// judge calls a tie unless one eval's lowest per-trial rate is above the
// other's highest. The trials of one eval spread that far by chance.
func judge(a, b EvalSummary) EvalVerdict {
	verdict := EvalVerdict{A: a.Hash, B: b.Hash, By: JudgedByMergeGate}
	rate := func(trial EvalTrial) evalRate { return evalRate{Count: trial.MergeGateAllows, Of: trial.Ended} }
	if len(a.HoldoutJobs) > 0 && slices.Equal(a.HoldoutJobs, b.HoldoutJobs) {
		verdict.By = JudgedByHoldout
		rate = func(trial EvalTrial) evalRate { return evalRate{Count: trial.HoldoutPassed, Of: trial.HoldoutCounted} }
	}
	aLow, aHigh, aOK := rateRange(a.Trials, rate)
	bLow, bHigh, bOK := rateRange(b.Trials, rate)
	switch {
	case !aOK || !bOK:
	case bHigh.below(aLow):
		verdict.Better = a.Hash
	case aHigh.below(bLow):
		verdict.Better = b.Hash
	}
	return verdict
}

type evalRate struct{ Count, Of int }

func (r evalRate) below(other evalRate) bool {
	return r.Count*other.Of < other.Count*r.Of
}

func rateRange(trials []EvalTrial, rate func(EvalTrial) evalRate) (low, high evalRate, ok bool) {
	for _, trial := range trials {
		current := rate(trial)
		if current.Of == 0 {
			continue
		}
		if !ok || current.below(low) {
			low = current
		}
		if !ok || high.below(current) {
			high = current
		}
		ok = true
	}
	return low, high, ok
}
