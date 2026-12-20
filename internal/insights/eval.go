package insights

import (
	"cmp"
	"context"
	"slices"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/ship"
)

const listedEvals = 20

type Holdout string

const (
	HoldoutNone   Holdout = ""
	HoldoutPassed Holdout = "passed"
	HoldoutFailed Holdout = "failed"
)

// EvalJob counts only the job's first turn (jobstore.FirstTurn), because an
// eval job never gets PR Steward or a reply.
type EvalJob struct {
	JobID           string           `json:"job_id"`
	State           jobs.State       `json:"state,omitempty"`
	Tokens          int64            `json:"tokens"`
	Cost            *float64         `json:"cost,omitempty"`
	RunTime         *time.Duration   `json:"run_time,omitempty"`
	MergeGateAllows bool             `json:"merge_gate_allows"`
	Change          *runnerv1.Change `json:"change,omitempty"`
	Holdout         Holdout          `json:"holdout,omitempty"`
}

// Trial counts from 1.
type EvalRow struct {
	Original EvalJob `json:"original"`
	Eval     EvalJob `json:"eval"`
	Trial    int     `json:"trial"`
}

type EvalTotals struct {
	Jobs            int            `json:"jobs"`
	Succeeded       int            `json:"succeeded"`
	MergeGateAllows int            `json:"merge_gate_allows"`
	MedianRunTime   *time.Duration `json:"median_run_time,omitempty"`
	SpendPerJob     *float64       `json:"spend_per_job,omitempty"`
	HoldoutPassed   int            `json:"holdout_passed"`
	HoldoutCounted  int            `json:"holdout_counted"`
}

type EvalReport struct {
	Hash      string     `json:"hash"`
	StartedAt time.Time  `json:"started_at"`
	StartedBy string     `json:"started_by"`
	Ended     int        `json:"ended"`
	Live      EvalTotals `json:"live"`
	Candidate EvalTotals `json:"candidate"`
	Rows      []EvalRow  `json:"rows"`
}

func (in *Insights) Eval(ctx context.Context, hash string, readable jobs.Repos) (EvalReport, error) {
	reports, err := in.evals(ctx, []string{hash}, readable)
	if err != nil {
		return EvalReport{}, err
	}
	return reports[0], nil
}

func (in *Insights) Evals(ctx context.Context, readable jobs.Repos) ([]EvalReport, error) {
	hashes, err := in.jobs.Evals(ctx, listedEvals)
	if err != nil {
		return nil, err
	}
	reports, err := in.evals(ctx, hashes, readable)
	return slices.DeleteFunc(reports, func(report EvalReport) bool { return len(report.Rows) == 0 }), err
}

func (in *Insights) evals(ctx context.Context, hashes []string, readable jobs.Repos) ([]EvalReport, error) {
	replays, err := in.jobs.EvalJobs(ctx, hashes...)
	if err != nil {
		return nil, err
	}
	replays = slices.DeleteFunc(replays, func(replay jobstore.Job) bool { return !readable.Has(replay.Repo) })
	ids := make([]string, 0, 2*len(replays))
	for _, replay := range replays {
		ids = append(ids, replay.ReplayOf, replay.ID)
	}
	did, err := in.evalJobs(ctx, ids)
	if err != nil {
		return nil, err
	}
	reports := make([]EvalReport, len(hashes))
	for i, hash := range hashes {
		reports[i].Hash = hash
	}
	for _, replay := range replays {
		report := &reports[slices.Index(hashes, replay.FactorySnapshot)]
		if len(report.Rows) == 0 {
			report.StartedAt, report.StartedBy = replay.CreatedAt, replay.CreatedBy
		}
		report.Rows = append(report.Rows, EvalRow{Original: did[replay.ReplayOf], Eval: did[replay.ID], Trial: replay.Trial})
	}
	for i := range reports {
		reports[i].groupByJob()
		reports[i].addUp()
	}
	return reports, nil
}

func (r *EvalReport) groupByJob() {
	first := map[string]int{}
	for i, row := range r.Rows {
		if _, seen := first[row.Original.JobID]; !seen {
			first[row.Original.JobID] = i
		}
	}
	slices.SortStableFunc(r.Rows, func(a, b EvalRow) int {
		return cmp.Or(cmp.Compare(first[a.Original.JobID], first[b.Original.JobID]), cmp.Compare(a.Trial, b.Trial))
	})
}

func (in *Insights) evalJobs(ctx context.Context, ids []string) (map[string]EvalJob, error) {
	facts, err := in.jobs.FactsOf(ctx, ids, jobs.EveryRepo())
	if err != nil {
		return nil, err
	}
	states := make(map[string]jobs.State, len(facts))
	for _, fact := range facts {
		states[fact.ID] = fact.State
	}
	turns, err := in.jobs.FirstTurns(ctx, ids)
	if err != nil {
		return nil, err
	}
	ran, err := in.runs.RanByJob(ctx, ids, in.now())
	if err != nil {
		return nil, err
	}
	changes, err := in.runs.ChangesByJob(ctx, ids)
	if err != nil {
		return nil, err
	}
	did := make(map[string]EvalJob, len(ids))
	for _, id := range ids {
		turn := turns[id]
		job := EvalJob{JobID: id, State: states[id], MergeGateAllows: ship.Gate{Decision: turn.MergeGate.Decision, Risk: turn.MergeGate.Risk}.Allows()}
		var runTime time.Duration
		var cost float64
		started, costed := false, false
		for _, run := range ran[id] {
			if !slices.Contains(turn.Runs, run.ID) {
				continue
			}
			started = true
			runTime += run.Ran
			job.Tokens += run.Tokens
			if run.Holdout != nil && run.Holdout.Ran() {
				job.Holdout = HoldoutFailed
				if run.Holdout.Passed {
					job.Holdout = HoldoutPassed
				}
			}
			if run.Cost != nil {
				cost += *run.Cost
				costed = true
			}
		}
		if started {
			job.RunTime = &runTime
		}
		if costed {
			job.Cost = &cost
		}
		if change, ok := changes[id]; ok {
			job.Change = &change.Latest
		}
		did[id] = job
	}
	return did, nil
}

func (r *EvalReport) addUp() {
	var live, candidate []EvalJob
	counted := map[string]bool{}
	for _, row := range r.Rows {
		if row.Eval.State.InTurn() {
			continue
		}
		candidate = append(candidate, row.Eval)
		if !counted[row.Original.JobID] {
			counted[row.Original.JobID] = true
			live = append(live, row.Original)
		}
	}
	r.Ended = len(candidate)
	r.Live, r.Candidate = evalTotals(live), evalTotals(candidate)
	r.Candidate.HoldoutPassed, r.Candidate.HoldoutCounted = countHoldout(r.Rows, heldOutJobs(r.Rows))
}

func heldOutJobs(rows []EvalRow) map[string]bool {
	jobs := map[string]bool{}
	for _, row := range rows {
		if row.Eval.Holdout != HoldoutNone {
			jobs[row.Original.JobID] = true
		}
	}
	return jobs
}

// countHoldout counts an eval job that ended without running the held-out
// tests as one that did not pass them. So a candidate that does less work never
// looks better for it.
func countHoldout(rows []EvalRow, heldOut map[string]bool) (passed, counted int) {
	for _, row := range rows {
		if row.Eval.State.InTurn() || !heldOut[row.Original.JobID] {
			continue
		}
		counted++
		if row.Eval.Holdout == HoldoutPassed {
			passed++
		}
	}
	return passed, counted
}

func evalTotals(side []EvalJob) EvalTotals {
	totals := EvalTotals{Jobs: len(side)}
	var runTimes []int64
	var spent float64
	costed := 0
	for _, job := range side {
		if job.State == jobs.Done || job.State == jobs.PRReady {
			totals.Succeeded++
		}
		if job.MergeGateAllows {
			totals.MergeGateAllows++
		}
		if job.RunTime != nil {
			runTimes = append(runTimes, int64(*job.RunTime))
		}
		if job.Cost != nil {
			spent += *job.Cost
			costed++
		}
	}
	if median := spread(runTimes).Median; median != nil {
		runTime := time.Duration(*median)
		totals.MedianRunTime = &runTime
	}
	if costed > 0 {
		mean := spent / float64(costed)
		totals.SpendPerJob = &mean
	}
	return totals
}
