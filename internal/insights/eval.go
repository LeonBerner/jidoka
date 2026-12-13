package insights

import (
	"cmp"
	"context"
	"slices"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/jobs"
	"github.com/LeonBerner/jidoka/internal/ship"
)

// listedEvals is how many evals Evals lists.
const listedEvals = 20

// Holdout is what an eval job's held-out tests did: the tests the job it
// replays added, which its merge gate run ran on its work.
type Holdout string

const (
	// HoldoutNone means the job ran no held-out tests: the job it replays
	// added none, its merge gate run did not get to them, or it is not an
	// eval job.
	HoldoutNone   Holdout = ""
	HoldoutPassed Holdout = "passed"
	HoldoutFailed Holdout = "failed"
)

// EvalJob is what one job did, as an eval compares it. Its tokens, cost, run
// time, merge gate and held-out tests count only its first turn
// (jobstore.FirstTurn): an eval job never gets PR Steward or a reply, so a job
// that ran again after its first turn is compared by what that turn did.
type EvalJob struct {
	JobID string `json:"job_id"`
	// State is where the job is now. It is empty when the job was deleted.
	State  jobs.State `json:"state,omitempty"`
	Tokens int64      `json:"tokens"`
	// Cost is nil when no run reported one.
	Cost *float64 `json:"cost,omitempty"`
	// RunTime is how long its runs ran, up to now for one still running. It is
	// nil when none started.
	RunTime *time.Duration `json:"run_time,omitempty"`
	// MergeGateAllows says the merge gate would let Jidoka merge the job's pull
	// request on its own.
	MergeGateAllows bool `json:"merge_gate_allows"`
	// Change is what its branch held beyond the commit it started from, as its
	// newest run that measured it found. It is nil when no run measured one.
	Change *runnerv1.Change `json:"change,omitempty"`
	// Holdout is what its held-out tests did.
	Holdout Holdout `json:"holdout,omitempty"`
}

// EvalRow is a past job beside an eval job that replayed it, and Trial which
// of the job's replays in the eval it is, from 1.
type EvalRow struct {
	Original EvalJob `json:"original"`
	Eval     EvalJob `json:"eval"`
	Trial    int     `json:"trial"`
}

// EvalTotals adds up one side of an eval.
type EvalTotals struct {
	// Jobs counts the jobs it adds up.
	Jobs int `json:"jobs"`
	// Succeeded counts the jobs that are done or have a pull request ready.
	Succeeded int `json:"succeeded"`
	// MergeGateAllows counts the jobs the merge gate would let Jidoka merge.
	MergeGateAllows int `json:"merge_gate_allows"`
	// MedianRunTime is nil when no job ran.
	MedianRunTime *time.Duration `json:"median_run_time,omitempty"`
	// SpendPerJob is the mean cost of the jobs that reported one. It is nil
	// when none did.
	SpendPerJob *float64 `json:"spend_per_job,omitempty"`
	// HoldoutCounted counts the jobs that replay a job with held-out tests
	// (heldOutJobs), and HoldoutPassed those whose held-out tests passed.
	// Only the candidate's side has them.
	HoldoutPassed  int `json:"holdout_passed"`
	HoldoutCounted int `json:"holdout_counted"`
}

// EvalReport is an eval: who started it and when, how far it got, each side's
// totals, and each job it replayed beside each of its replays. The rows keep
// each job's replays together, in the order the jobs were first replayed, and
// by trial. Hash names it: its candidate factory's snapshot.
type EvalReport struct {
	Hash string `json:"hash"`
	// StartedAt is when its first eval job was made, and StartedBy who made it.
	StartedAt time.Time `json:"started_at"`
	StartedBy string    `json:"started_by"`
	// Ended counts the eval jobs that are no longer working or waiting. The
	// eval runs while it is less than the rows.
	Ended int `json:"ended"`
	// Candidate adds up the eval jobs that ended, and Live the jobs they
	// replayed, each once however many of its trials ended.
	Live      EvalTotals `json:"live"`
	Candidate EvalTotals `json:"candidate"`
	Rows      []EvalRow  `json:"rows"`
}

// Eval reports on the eval whose candidate snapshot is hash. An eval with no
// jobs has no rows.
func (in *Insights) Eval(ctx context.Context, hash string) (EvalReport, error) {
	reports, err := in.evals(ctx, []string{hash})
	if err != nil {
		return EvalReport{}, err
	}
	return reports[0], nil
}

// Evals reports on the newest evals, newest first.
func (in *Insights) Evals(ctx context.Context) ([]EvalReport, error) {
	hashes, err := in.jobs.Evals(ctx, listedEvals)
	if err != nil {
		return nil, err
	}
	return in.evals(ctx, hashes)
}

// evals reports on the eval of each of hashes, in their order, reading the
// jobs of all of them at once.
func (in *Insights) evals(ctx context.Context, hashes []string) ([]EvalReport, error) {
	replays, err := in.jobs.EvalJobs(ctx, hashes...)
	if err != nil {
		return nil, err
	}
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

// groupByJob keeps each job's rows together, by trial, where its oldest replay
// is: a trial added by starting the eval again joins its job.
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

// evalJobs says what each of ids did in its first turn. A deleted job has no
// state and did nothing.
func (in *Insights) evalJobs(ctx context.Context, ids []string) (map[string]EvalJob, error) {
	facts, err := in.jobs.FactsOf(ctx, ids, "")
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

// addUp counts the eval jobs that ended and adds them up, and adds up the jobs
// they replayed, each once.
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

// heldOutJobs are the jobs of rows that at least one of their eval jobs ran
// held-out tests for. Whether a job has held-out tests is the job's own: the
// test files its merged pull request changed.
func heldOutJobs(rows []EvalRow) map[string]bool {
	jobs := map[string]bool{}
	for _, row := range rows {
		if row.Eval.Holdout != HoldoutNone {
			jobs[row.Original.JobID] = true
		}
	}
	return jobs
}

// countHoldout counts the eval jobs of rows that ended and replay one of
// heldOut, and those of them whose held-out tests passed. An eval job that
// ended without running them, such as one that failed before its merge gate
// run, did not pass them, so a candidate that does less work on a job never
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
