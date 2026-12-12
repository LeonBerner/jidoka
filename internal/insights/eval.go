package insights

import (
	"context"
	"slices"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/jobs"
	"github.com/LeonBerner/jidoka/internal/ship"
)

// listedEvals is how many evals Evals lists.
const listedEvals = 20

// EvalJob is what one job did, as an eval compares it. Its tokens, cost, run
// time and merge gate count only its first turn (jobstore.FirstTurn): an eval
// job never gets PR Steward or a reply, so a job that ran again after its first
// turn is compared by what that turn did.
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
}

// EvalRow is a past job beside the eval job that replayed it.
type EvalRow struct {
	Original EvalJob `json:"original"`
	Eval     EvalJob `json:"eval"`
}

// EvalTotals adds up one side of an eval.
type EvalTotals struct {
	// Succeeded counts the jobs that are done or have a pull request ready.
	Succeeded int `json:"succeeded"`
	// MergeGateAllows counts the jobs the merge gate would let Jidoka merge.
	MergeGateAllows int `json:"merge_gate_allows"`
	// MedianRunTime is nil when no job ran.
	MedianRunTime *time.Duration `json:"median_run_time,omitempty"`
	// SpendPerJob is the mean cost of the jobs that reported one. It is nil
	// when none did.
	SpendPerJob *float64 `json:"spend_per_job,omitempty"`
}

// EvalReport is an eval: who started it and when, how far it got, each side's
// totals, and each job it replayed beside its replay, oldest replay first. Hash
// names it: its candidate factory's snapshot.
type EvalReport struct {
	Hash string `json:"hash"`
	// StartedAt is when its first eval job was made, and StartedBy who made it.
	StartedAt time.Time `json:"started_at"`
	StartedBy string    `json:"started_by"`
	// Ended counts the eval jobs that are no longer working or waiting. The
	// eval runs while it is less than the rows.
	Ended int `json:"ended"`
	// Live adds up the jobs replayed, and Candidate their eval jobs, over the
	// pairs whose eval job ended, so both sides count the same jobs.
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
		report.Rows = append(report.Rows, EvalRow{Original: did[replay.ReplayOf], Eval: did[replay.ID]})
	}
	for i := range reports {
		reports[i].addUp()
	}
	return reports, nil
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

// addUp counts the eval jobs that ended, and adds up each side of their pairs.
func (r *EvalReport) addUp() {
	var live, candidate []EvalJob
	for _, row := range r.Rows {
		if !row.Eval.State.InTurn() {
			live, candidate = append(live, row.Original), append(candidate, row.Eval)
		}
	}
	r.Ended = len(candidate)
	r.Live, r.Candidate = evalTotals(live), evalTotals(candidate)
}

func evalTotals(side []EvalJob) EvalTotals {
	var totals EvalTotals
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
