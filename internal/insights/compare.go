package insights

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"
)

// ErrNoEval means an eval named for a comparison has no eval jobs.
var ErrNoEval = errors.New("there is no eval")

// EvalTrial adds up one trial of an eval, over the jobs compared.
type EvalTrial struct {
	Trial int `json:"trial"`
	// Jobs counts the trial's eval jobs, and Ended those that are no longer
	// working or waiting, which Succeeded and MergeGateAllows count.
	Jobs            int `json:"jobs"`
	Ended           int `json:"ended"`
	Succeeded       int `json:"succeeded"`
	MergeGateAllows int `json:"merge_gate_allows"`
	// HoldoutCounted counts the eval jobs that ended and replay one of the
	// eval's HoldoutJobs, and HoldoutPassed those whose held-out tests passed.
	HoldoutPassed  int `json:"holdout_passed"`
	HoldoutCounted int `json:"holdout_counted"`
}

// EvalSummary is one eval in a comparison, over the jobs compared: each
// trial, so the noise between trials shows, and what its eval jobs that ended
// spent and ran.
type EvalSummary struct {
	Hash string `json:"hash"`
	// Trials holds each trial that has an eval job, by trial number.
	Trials []EvalTrial `json:"trials"`
	// SpendPerJob is the mean cost of the eval jobs that ended and reported
	// one, and CostPerAllowedJob what they cost in all for each the merge gate
	// would allow. Each is nil when there is nothing to divide.
	SpendPerJob       *float64 `json:"spend_per_job,omitempty"`
	CostPerAllowedJob *float64 `json:"cost_per_allowed_job,omitempty"`
	// MedianRunTime is nil when no eval job that ended ran.
	MedianRunTime *time.Duration `json:"median_run_time,omitempty"`
	// HoldoutJobs are the jobs compared that at least one of the eval's eval
	// jobs ran held-out tests for, in order.
	HoldoutJobs []string `json:"holdout_jobs,omitempty"`
}

// Judged names what a verdict judged two evals by.
type Judged string

const (
	// JudgedByMergeGate is how often the merge gate would allow their eval
	// jobs.
	JudgedByMergeGate Judged = "merge_gate"
	// JudgedByHoldout is how often their eval jobs passed the held-out tests.
	JudgedByHoldout Judged = "holdout"
)

// EvalVerdict judges two evals by their held-out tests or their merge gate, as
// By says. Better is A or B, or empty when they tie.
type EvalVerdict struct {
	A      string `json:"a"`
	B      string `json:"b"`
	By     Judged `json:"by"`
	Better string `json:"better,omitempty"`
}

// EvalsCompared sets evals side by side over the jobs every one of them
// replayed, and judges each pair: each eval against every one after it.
type EvalsCompared struct {
	JobIDs   []string      `json:"job_ids"`
	Evals    []EvalSummary `json:"evals"`
	Verdicts []EvalVerdict `json:"verdicts"`
}

// CompareEvals compares the evals whose candidate snapshots are hashes, in
// that order. It fails with ErrNoEval when one has no eval jobs.
func (in *Insights) CompareEvals(ctx context.Context, hashes []string) (EvalsCompared, error) {
	reports, err := in.evals(ctx, hashes)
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

// replayedByAll says every report has a row that replays the job id.
func replayedByAll(reports []EvalReport, id string) bool {
	for _, report := range reports {
		if !slices.ContainsFunc(report.Rows, func(row EvalRow) bool { return row.Original.JobID == id }) {
			return false
		}
	}
	return true
}

// summarize adds up the eval jobs of report that replay one of ids.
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

// judge says a is better than b only when a's lowest per-trial rate is above
// b's highest, and b better than a the other way round. Anything else, an eval
// with no trial to rate included, is a tie, because the trials of one eval
// spread that far by chance. The rate is the share of the eval jobs that
// passed their held-out tests when both evals ran held-out tests for the same
// jobs, and else the share the merge gate would allow. The rule is fixed here,
// so every comparison is judged the same way.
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

// evalRate is a share of a trial's eval jobs: Count of Of.
type evalRate struct{ Count, Of int }

// below compares two rates exactly, by cross-multiplying.
func (r evalRate) below(other evalRate) bool {
	return r.Count*other.Of < other.Count*r.Of
}

// rateRange is the lowest and highest rate of the trials that have eval jobs
// to rate. ok is false when none has.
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
